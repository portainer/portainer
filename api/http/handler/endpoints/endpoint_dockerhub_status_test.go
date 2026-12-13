package endpoints

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/apikey"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/portainer/portainer/api/jwt"

	"github.com/stretchr/testify/require"
)

func TestEndpointDockerhubStatus_ChecksRegistryAccess(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, false)

	// The store assigns user IDs in creation order.
	granted := &portainer.User{Username: "granted", Role: portainer.StandardUserRole}
	outsider := &portainer.User{Username: "outsider", Role: portainer.StandardUserRole}
	// revoked keeps a registry grant on the environment but has lost access to the environment itself.
	revoked := &portainer.User{Username: "revoked", Role: portainer.StandardUserRole}
	for _, user := range []*portainer.User{granted, outsider, revoked} {
		require.NoError(t, store.User().Create(user))
	}

	endpoint := &portainer.Endpoint{
		ID:      1,
		GroupID: portainer.EndpointGroupID(1),
		Type:    portainer.DockerEnvironment,
		URL:     "unix:///var/run/docker.sock",
		UserAccessPolicies: portainer.UserAccessPolicies{
			granted.ID:  portainer.AccessPolicy{},
			outsider.ID: portainer.AccessPolicy{},
		},
	}
	require.NoError(t, store.Endpoint().Create(endpoint))

	registry := &portainer.Registry{
		Type: portainer.DockerHubRegistry,
		RegistryAccesses: portainer.RegistryAccesses{
			endpoint.ID: portainer.RegistryAccessPolicies{
				UserAccessPolicies: portainer.UserAccessPolicies{
					granted.ID: portainer.AccessPolicy{},
					revoked.ID: portainer.AccessPolicy{},
				},
			},
		},
	}
	require.NoError(t, store.Registry().Create(registry))

	jwtService, err := jwt.NewService("1h", store)
	require.NoError(t, err)

	handler := NewHandler(security.NewRequestBouncer(t.Context(), store, jwtService, apikey.NewAPIKeyService(nil, nil)))
	handler.DataStore = store
	handler.PullLimitCheckDisabled = true

	tests := []struct {
		name       string
		user       *portainer.User
		registryID portainer.RegistryID
		wantStatus int
	}{
		{name: "a user granted the registry reads its limits", user: granted, registryID: registry.ID, wantStatus: http.StatusOK},
		{name: "a user without access to the registry is denied", user: outsider, registryID: registry.ID, wantStatus: http.StatusForbidden},
		{name: "a user without access to the environment is denied despite a registry grant", user: revoked, registryID: registry.ID, wantStatus: http.StatusForbidden},
		{name: "an unknown registry is not found", user: granted, registryID: 99, wantStatus: http.StatusNotFound},
		{name: "anyone reads the anonymous limits", user: outsider, registryID: 0, wantStatus: http.StatusOK},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/endpoints/%d/dockerhub/%d", endpoint.ID, test.registryID), nil)
			token, _, err := jwtService.GenerateToken(&portainer.TokenData{ID: test.user.ID, Username: test.user.Username, Role: test.user.Role})
			require.NoError(t, err)
			testhelpers.AddTestSecurityCookie(request, token)

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			require.Equal(t, test.wantStatus, recorder.Code, recorder.Body.String())
		})
	}
}
