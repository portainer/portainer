package docker

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/require"
)

type containerCreationFixtures struct {
	dockerSrv  *httptest.Server
	version    string
	ds         dataservices.DataStore
	stdUser    portainer.User
	adminUser  portainer.User
	endpointID portainer.EndpointID
}

// newContainerCreationFixtures builds a mock Docker API server (with a
// /containers/create route and any extraRoutes, e.g. a /volumes/{name}
// route used by the existing-volume-reference tier) plus a matching
// endpoint with bind mounts restricted for regular users.
func newContainerCreationFixtures(t *testing.T, extraRoutes RoutesDefinition) *containerCreationFixtures {
	t.Helper()

	routes := RoutesDefinition{
		{http.MethodPost, "/containers/create"}: map[string]any{"Id": "abc123", "Warnings": []any{}},
		{http.MethodGet, "/networks/bridge"}:    network.Inspect{ID: "bridgeid", Name: "bridge", Driver: "bridge"},
	}
	maps.Copy(routes, extraRoutes)

	srv, version := mockDockerAPIServer(t, routes)
	t.Cleanup(srv.Close)

	_, store := datastore.MustNewTestStore(t, true, false)

	f := &containerCreationFixtures{
		dockerSrv:  srv,
		version:    version,
		ds:         store,
		stdUser:    portainer.User{ID: 1, Username: "std", Role: portainer.StandardUserRole},
		adminUser:  portainer.User{ID: 2, Username: "admin", Role: portainer.AdministratorRole},
		endpointID: portainer.EndpointID(1),
	}

	err := store.UpdateTx(func(tx dataservices.DataStoreTx) error {
		err := tx.User().Create(&f.stdUser)
		require.NoError(t, err)

		err = tx.User().Create(&f.adminUser)
		require.NoError(t, err)

		err = tx.Endpoint().Create(&portainer.Endpoint{
			ID:   f.endpointID,
			Name: "test-env",
			URL:  srv.URL,
			SecuritySettings: portainer.EndpointSecuritySettings{
				AllowBindMountsForRegularUsers: false,
			},
		})
		require.NoError(t, err)

		return nil
	})
	require.NoError(t, err)

	return f
}

func (f *containerCreationFixtures) setSecuritySettings(t *testing.T, settings portainer.EndpointSecuritySettings) {
	t.Helper()

	err := f.ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		return tx.Endpoint().UpdateEndpoint(f.endpointID, &portainer.Endpoint{
			ID:               f.endpointID,
			Name:             "test-env",
			URL:              f.dockerSrv.URL,
			SecuritySettings: settings,
		})
	})
	require.NoError(t, err)
}

func (f *containerCreationFixtures) newTransport() *Transport {
	return &Transport{
		endpoint:      &portainer.Endpoint{ID: f.endpointID, URL: f.dockerSrv.URL},
		dataStore:     f.ds,
		HTTPTransport: &http.Transport{},
	}
}

func (f *containerCreationFixtures) newRequest(t *testing.T, body map[string]any, user portainer.User) *http.Request {
	t.Helper()

	bodyBytes, err := json.Marshal(body)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, f.dockerSrv.URL+"/v"+f.version+"/containers/create", bytes.NewReader(bodyBytes))
	token := portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}

	return req.WithContext(security.StoreTokenData(req, &token))
}

func TestDecorateContainerCreationOperation_BindMounts(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	regularUser := portainer.User{ID: 2, Username: "user", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		err := tx.User().Create(&admin)
		require.NoError(t, err)

		err = tx.User().Create(&regularUser)
		require.NoError(t, err)

		err = tx.Endpoint().Create(&portainer.Endpoint{
			ID:   1,
			Name: "test",
			SecuritySettings: portainer.EndpointSecuritySettings{
				AllowBindMountsForRegularUsers: false,
			},
		})
		require.NoError(t, err)

		return nil
	})
	require.NoError(t, err)

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodPost, "/containers/create"}: map[string]any{"Id": "abc123", "Warnings": []any{}},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	userToken := portainer.TokenData{ID: regularUser.ID, Username: regularUser.Username, Role: regularUser.Role}

	makeRequest := func(token portainer.TokenData, body any) *http.Request {
		bodyBytes, err := json.Marshal(body)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, srv.URL+"/v"+version+"/containers/create", bytes.NewReader(bodyBytes))
		req = req.WithContext(security.StoreTokenData(req, &token))

		return req
	}

	// Admin bypasses security checks
	req := makeRequest(adminToken, map[string]any{
		"HostConfig": map[string]any{
			"Mounts": []map[string]any{{"Type": "bind", "Source": "/", "Target": "/host"}},
		},
	})
	resp, err := transport.decorateContainerCreationOperation(req, containerObjectIdentifier, portainer.ContainerResourceControl)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.Equal(t, "abc123", resp.Header.Get("Location"))

	err = resp.Body.Close()
	require.NoError(t, err)

	// HostConfig.Binds with an absolute path is blocked for regular users
	req = makeRequest(userToken, map[string]any{
		"HostConfig": map[string]any{
			"Binds": []string{"/:/host:ro"},
		},
	})
	resp, err = transport.decorateContainerCreationOperation(req, containerObjectIdentifier, portainer.ContainerResourceControl)
	require.ErrorIs(t, err, ErrBindMountsForbidden)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	err = resp.Body.Close()
	require.NoError(t, err)

	// HostConfig.Mounts with type bind is blocked for regular users
	req = makeRequest(userToken, map[string]any{
		"HostConfig": map[string]any{
			"Mounts": []map[string]any{{"Type": "bind", "Source": "/", "Target": "/host"}},
		},
	})
	resp, err = transport.decorateContainerCreationOperation(req, containerObjectIdentifier, portainer.ContainerResourceControl)
	require.ErrorIs(t, err, ErrBindMountsForbidden)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	err = resp.Body.Close()
	require.NoError(t, err)

	// HostConfig.Mounts with a non-bind type is allowed for regular users
	req = makeRequest(userToken, map[string]any{
		"HostConfig": map[string]any{
			"Mounts": []map[string]any{{"Type": "volume", "Source": "myvolume", "Target": "/data"}},
		},
	})
	resp, err = transport.decorateContainerCreationOperation(req, containerObjectIdentifier, portainer.ContainerResourceControl)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.Equal(t, "abc123", resp.Header.Get("Location"))

	err = resp.Body.Close()
	require.NoError(t, err)
}

func TestDecorateContainerCreationOperation_BindMountRestrictions(t *testing.T) {
	t.Parallel()

	f := func(extraRoutes RoutesDefinition, body map[string]any, asAdmin, wantForbidden bool) {
		t.Helper()

		fx := newContainerCreationFixtures(t, extraRoutes)

		user := fx.stdUser
		if asAdmin {
			user = fx.adminUser
		}

		resp, err := fx.newTransport().decorateContainerCreationOperation(fx.newRequest(t, body, user), containerObjectIdentifier, portainer.ContainerResourceControl)
		require.NotNil(t, resp)

		if wantForbidden {
			require.ErrorIs(t, err, ErrBindMountsForbidden)
			require.Equal(t, http.StatusForbidden, resp.StatusCode)

			return
		}

		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	// local driver's bind-mount trick inside HostConfig.Mounts is forbidden
	f(nil, map[string]any{
		"HostConfig": map[string]any{
			"Mounts": []map[string]any{{
				"Type":   "volume",
				"Target": "/host",
				"VolumeOptions": map[string]any{
					"DriverConfig": map[string]any{
						"Options": map[string]string{"type": "none", "o": "bind", "device": "/etc"},
					},
				},
			}},
		},
	}, false, true)

	// a real filesystem type mounted via a device is forbidden
	f(nil, map[string]any{
		"HostConfig": map[string]any{
			"Mounts": []map[string]any{{
				"Type":   "volume",
				"Target": "/host",
				"VolumeOptions": map[string]any{
					"DriverConfig": map[string]any{
						"Options": map[string]string{"type": "ext4", "device": "/dev/sda1"},
					},
				},
			}},
		},
	}, false, true)

	// VolumesFrom is forbidden for regular users
	f(nil, map[string]any{
		"HostConfig": map[string]any{"VolumesFrom": []string{"other-container"}},
	}, false, true)

	// VolumesFrom is allowed for admins
	f(nil, map[string]any{
		"HostConfig": map[string]any{"VolumesFrom": []string{"other-container"}},
	}, true, false)

	// a Windows drive-letter bind path is forbidden
	f(nil, map[string]any{
		"HostConfig": map[string]any{"Binds": []string{`C:\Users\Public:C:\data`}},
	}, false, true)

	// relative bind sources are host paths, not volume names
	for _, source := range []string{".", "..", "./x", "../x", "../../../../../../../../../"} {
		f(nil, map[string]any{
			"HostConfig": map[string]any{"Binds": []string{source + ":/host"}},
		}, false, true)
	}

	// bind Type match is case-insensitive
	f(nil, map[string]any{
		"HostConfig": map[string]any{"Mounts": []map[string]any{{"Type": "BIND", "Source": "/", "Target": "/host"}}},
	}, false, true)

	// referencing an existing volume that is actually bind-backed is forbidden
	f(RoutesDefinition{
		{http.MethodGet, "/volumes/evilvol"}: volume.Volume{
			Name:    "evilvol",
			Driver:  "local",
			Options: map[string]string{"type": "none", "o": "bind", "device": "/etc"},
		},
	}, map[string]any{
		"HostConfig": map[string]any{"Binds": []string{"evilvol:/data"}},
	}, false, true)

	// referencing an existing normal volume is allowed
	f(RoutesDefinition{
		{http.MethodGet, "/volumes/normalvol"}: volume.Volume{Name: "normalvol", Driver: "local"},
	}, map[string]any{
		"HostConfig": map[string]any{"Binds": []string{"normalvol:/data"}},
	}, false, false)
}

func TestDecorateContainerCreationOperation_NetworkResourceControl(t *testing.T) {
	t.Parallel()

	networkRoutes := func(name, id string) RoutesDefinition {
		return RoutesDefinition{
			{http.MethodGet, "/networks/" + name}: network.Inspect{ID: id, Name: name, Driver: "bridge"},
			{http.MethodGet, "/networks/" + id}:   network.Inspect{ID: id, Name: name, Driver: "bridge"},
		}
	}

	f := func(extraRoutes RoutesDefinition, body map[string]any, setup func(t *testing.T, fx *containerCreationFixtures), wantForbidden bool) {
		t.Helper()

		fx := newContainerCreationFixtures(t, extraRoutes)

		if setup != nil {
			setup(t, fx)
		}

		resp, err := fx.newTransport().decorateContainerCreationOperation(fx.newRequest(t, body, fx.stdUser), containerObjectIdentifier, portainer.ContainerResourceControl)
		require.NotNil(t, resp)

		if wantForbidden {
			require.ErrorIs(t, err, ErrNetworkAccessForbidden)
			require.Equal(t, http.StatusForbidden, resp.StatusCode)

			return
		}

		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	// an unspecified NetworkMode (engine default) needs no authorization
	f(nil, map[string]any{}, nil, false)

	// joining Docker's built-in bridge network needs no authorization
	f(nil, map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "bridge"},
	}, nil, false)

	// joining another container's network namespace is out of scope here (SEC-75)
	f(nil, map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "container:abc123"},
	}, nil, false)

	// the UI also keys EndpointsConfig by the bridge network mode
	f(nil, map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "bridge"},
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{"bridge": map[string]any{}},
		},
	}, nil, false)

	// the UI also keys EndpointsConfig by the container network mode
	f(nil, map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "container:abc123"},
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{"container:abc123": map[string]any{}},
		},
	}, nil, false)

	// joining Docker's built-in bridge network by ID needs no authorization
	f(networkRoutes("bridge", "bridgeid"), map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "bridgeid"},
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{"bridgeid": map[string]any{}},
		},
	}, nil, false)

	// joining a user-created network named like a built-in one is forbidden, by name and by ID
	f(networkRoutes("nat", "natid"), map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "nat"},
	}, nil, true)
	f(networkRoutes("nat", "natid"), map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "natid"},
	}, nil, true)

	// joining a named network with no resource control at all is forbidden
	f(networkRoutes("ownernet", "ownernetid"), map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "ownernet"},
	}, nil, true)

	// joining a named network privately owned by another user is forbidden
	f(networkRoutes("ownernet", "ownernetid"), map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "ownernet"},
	}, func(t *testing.T, fx *containerCreationFixtures) {
		t.Helper()

		err := fx.ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
			return tx.ResourceControl().Create(authorization.NewPrivateResourceControl("ownernetid", portainer.NetworkResourceControl, fx.adminUser.ID))
		})
		require.NoError(t, err)
	}, true)

	// joining a named network privately owned by the caller is allowed
	f(networkRoutes("mynet", "mynetid"), map[string]any{
		"HostConfig": map[string]any{"NetworkMode": "mynet"},
	}, func(t *testing.T, fx *containerCreationFixtures) {
		t.Helper()

		err := fx.ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
			return tx.ResourceControl().Create(authorization.NewPrivateResourceControl("mynetid", portainer.NetworkResourceControl, fx.stdUser.ID))
		})
		require.NoError(t, err)
	}, false)

	// a network referenced only through NetworkingConfig.EndpointsConfig is authorized too
	f(networkRoutes("ownernet", "ownernetid"), map[string]any{
		"NetworkingConfig": map[string]any{
			"EndpointsConfig": map[string]any{"ownernet": map[string]any{}},
		},
	}, nil, true)

	ownedAndForeign := RoutesDefinition{}
	maps.Copy(ownedAndForeign, networkRoutes("mynet", "mynetid"))
	maps.Copy(ownedAndForeign, networkRoutes("ownernet", "ownernetid"))
	maps.Copy(ownedAndForeign, networkRoutes("bridge", "bridgeid"))

	ownMynet := func(t *testing.T, fx *containerCreationFixtures) {
		t.Helper()

		err := fx.ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
			if err := tx.ResourceControl().Create(authorization.NewPrivateResourceControl("mynetid", portainer.NetworkResourceControl, fx.stdUser.ID)); err != nil {
				return err
			}

			return tx.ResourceControl().Create(authorization.NewPrivateResourceControl("ownernetid", portainer.NetworkResourceControl, fx.adminUser.ID))
		})
		require.NoError(t, err)
	}

	endpointsConfig := func(key string, settings any) map[string]any {
		return map[string]any{
			"HostConfig": map[string]any{"NetworkMode": key},
			"NetworkingConfig": map[string]any{
				"EndpointsConfig": map[string]any{key: settings},
			},
		}
	}

	// an owned network keyed with its own NetworkID is allowed
	f(ownedAndForeign, endpointsConfig("mynet", map[string]any{"NetworkID": "mynetid"}), ownMynet, false)

	// an owned network with a null or empty endpoint config is allowed
	f(ownedAndForeign, endpointsConfig("mynet", nil), ownMynet, false)
	f(ownedAndForeign, endpointsConfig("mynet", map[string]any{}), ownMynet, false)

	// a NetworkID naming a built-in network is allowed
	f(ownedAndForeign, endpointsConfig("mynet", map[string]any{"NetworkID": "bridgeid"}), ownMynet, false)

	// the daemon joins a user-defined key's NetworkID instead of the key, so another user's network ID is forbidden
	f(ownedAndForeign, endpointsConfig("mynet", map[string]any{"NetworkID": "ownernetid"}), ownMynet, true)

	// another user's network referenced by name in NetworkID is forbidden too
	f(ownedAndForeign, endpointsConfig("mynet", map[string]any{"NetworkID": "ownernet"}), ownMynet, true)

	// a lowercase key, which the daemon also accepts, is forbidden too
	f(ownedAndForeign, endpointsConfig("mynet", map[string]any{"networkid": "ownernetid"}), ownMynet, true)

	// keys skipped by the name check are still user-defined to the daemon, so their NetworkID is authorized
	f(ownedAndForeign, endpointsConfig("none", map[string]any{"NetworkID": "ownernetid"}), ownMynet, true)
	f(ownedAndForeign, endpointsConfig("service:x", map[string]any{"NetworkID": "ownernetid"}), ownMynet, true)
}

func TestDecorateContainerCreationOperation_CapabilitiesForbidden(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()

	for _, field := range []string{"CapAdd", "CapDrop"} {
		req := fx.newRequest(t, map[string]any{
			"HostConfig": map[string]any{field: []string{"SYS_ADMIN"}},
		}, fx.stdUser)

		resp, err := transport.decorateContainerCreationOperation(req, containerObjectIdentifier, portainer.ContainerResourceControl)
		require.ErrorIs(t, err, ErrContainerCapabilitiesForbidden, field)
		require.NotNil(t, resp, field)
		require.Equal(t, http.StatusForbidden, resp.StatusCode, field)

		err = resp.Body.Close()
		require.NoError(t, err, field)
	}
}

func TestDecorateContainerCreationOperation_DeviceMappingForbidden(t *testing.T) {
	t.Parallel()

	cases := []struct {
		field      string
		hostConfig map[string]any
	}{
		{"Devices", map[string]any{"Devices": []map[string]string{{"PathOnHost": "/dev/sda", "PathInContainer": "/dev/sda", "CgroupPermissions": "rwm"}}}},
		{"DeviceCgroupRules", map[string]any{"DeviceCgroupRules": []string{"b *:* rwm"}}},
		{"DeviceRequests", map[string]any{"DeviceRequests": []map[string]any{{"Driver": "nvidia", "Count": -1, "Capabilities": [][]string{{"gpu"}}}}}},
	}

	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			t.Parallel()

			body := map[string]any{"HostConfig": tc.hostConfig}
			fx := newContainerCreationFixtures(t, nil)
			transport := fx.newTransport()

			resp, err := transport.decorateContainerCreationOperation(fx.newRequest(t, body, fx.stdUser), containerObjectIdentifier, portainer.ContainerResourceControl)
			require.ErrorIs(t, err, ErrDeviceMappingForbidden)
			require.NotNil(t, resp)
			require.Equal(t, http.StatusForbidden, resp.StatusCode)
			require.NoError(t, resp.Body.Close())

			resp, err = transport.decorateContainerCreationOperation(fx.newRequest(t, body, fx.adminUser), containerObjectIdentifier, portainer.ContainerResourceControl)
			require.NoError(t, err)
			require.NotEqual(t, http.StatusForbidden, resp.StatusCode)
			require.NoError(t, resp.Body.Close())

			fx.setSecuritySettings(t, portainer.EndpointSecuritySettings{AllowDeviceMappingForRegularUsers: true})

			resp, err = transport.decorateContainerCreationOperation(fx.newRequest(t, body, fx.stdUser), containerObjectIdentifier, portainer.ContainerResourceControl)
			require.NoError(t, err)
			require.NotEqual(t, http.StatusForbidden, resp.StatusCode)
			require.NoError(t, resp.Body.Close())
		})
	}
}

func TestDecorateContainerCreationOperation_SecurityOptForbidden(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()

	forbidden := map[string]map[string]any{
		"SecurityOpt":         {"SecurityOpt": []string{"systempaths=unconfined"}},
		"empty MaskedPaths":   {"MaskedPaths": []string{}},
		"empty ReadonlyPaths": {"ReadonlyPaths": []string{}},
		"custom MaskedPaths":  {"MaskedPaths": []string{"/nonexistent"}},
		"lowercase key":       {"maskedpaths": []string{}},
	}

	for name, hostConfig := range forbidden {
		body := map[string]any{"HostConfig": hostConfig}

		resp, err := transport.decorateContainerCreationOperation(fx.newRequest(t, body, fx.stdUser), containerObjectIdentifier, portainer.ContainerResourceControl)
		require.ErrorIs(t, err, ErrSecurityOptSettingsForbidden, name)
		require.NotNil(t, resp, name)
		require.Equal(t, http.StatusForbidden, resp.StatusCode, name)
		require.NoError(t, resp.Body.Close(), name)

		resp, err = transport.decorateContainerCreationOperation(fx.newRequest(t, body, fx.adminUser), containerObjectIdentifier, portainer.ContainerResourceControl)
		require.NoError(t, err, name)
		require.NotNil(t, resp, name)
		require.NoError(t, resp.Body.Close(), name)
	}

	// omitted or null lists keep the daemon defaults
	allowed := map[string]map[string]any{
		"omitted": {},
		"null":    {"MaskedPaths": nil, "ReadonlyPaths": nil},
	}

	for name, hostConfig := range allowed {
		body := map[string]any{"HostConfig": hostConfig}

		resp, err := transport.decorateContainerCreationOperation(fx.newRequest(t, body, fx.stdUser), containerObjectIdentifier, portainer.ContainerResourceControl)
		require.NoError(t, err, name)
		require.NotNil(t, resp, name)
		require.Equal(t, http.StatusOK, resp.StatusCode, name)
		require.NoError(t, resp.Body.Close(), name)
	}
}

func TestDecorateContainerCreationOperation_PrivilegedForbidden(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()

	req := fx.newRequest(t, map[string]any{
		"HostConfig": map[string]any{"Privileged": true},
	}, fx.stdUser)

	resp, err := transport.decorateContainerCreationOperation(req, containerObjectIdentifier, portainer.ContainerResourceControl)
	require.ErrorIs(t, err, ErrPrivilegedModeForbidden)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
}

func TestCheckPrivilegedModeRestriction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		allowed    bool
		privileged bool
		wantErr    error
	}{
		{name: "privileged when disallowed is forbidden", allowed: false, privileged: true, wantErr: ErrPrivilegedModeForbidden},
		{name: "privileged when allowed passes", allowed: true, privileged: true},
		{name: "non-privileged when disallowed passes", allowed: false, privileged: false},
		{name: "non-privileged when allowed passes", allowed: true, privileged: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			settings := &portainer.EndpointSecuritySettings{AllowPrivilegedModeForRegularUsers: tt.allowed}
			err := CheckPrivilegedModeRestriction(settings, tt.privileged)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestDecorateExecCreationOperation_PrivilegedForbiddenForRegularUser(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()

	req := fx.newRequest(t, map[string]any{"Privileged": true, "Cmd": []string{"sh"}}, fx.stdUser)
	resp, err := transport.decorateExecCreationOperation(req, "abc123")
	require.ErrorIs(t, err, ErrPrivilegedModeForbidden)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
}

func TestDecorateExecCreationOperation_SettingsLookupFailureIsNotForbidden(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()
	transport.endpoint.ID = fx.endpointID + 1

	req := fx.newRequest(t, map[string]any{"Privileged": true, "Cmd": []string{"sh"}}, fx.stdUser)
	resp, err := transport.decorateExecCreationOperation(req, "abc123")
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrPrivilegedModeForbidden)
	require.Nil(t, resp)
}

func TestDecorateExecCreationOperation_MalformedBodyIsRejected(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()

	req := fx.newRequest(t, nil, fx.stdUser)
	req.Body = io.NopCloser(bytes.NewBufferString(`{"Privileged":true`))

	resp, err := transport.decorateExecCreationOperation(req, "abc123")
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}

	require.Error(t, err)
	require.Nil(t, resp)
}

func TestDecorateExecCreationOperation_MissingTokenIsRejected(t *testing.T) {
	t.Parallel()

	fx := newContainerCreationFixtures(t, nil)
	transport := fx.newTransport()

	req := httptest.NewRequest(http.MethodPost, fx.dockerSrv.URL+"/v"+fx.version+"/containers/abc123/exec", bytes.NewBufferString(`{"Privileged":true}`))

	resp, err := transport.decorateExecCreationOperation(req, "abc123")
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}

	require.Error(t, err)
	require.Nil(t, resp)
}
