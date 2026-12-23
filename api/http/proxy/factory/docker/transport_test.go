package docker

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/swarm"
	"github.com/docker/docker/api/types/system"
	"github.com/docker/docker/api/types/volume"
	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/portainer/portainer/pkg/libhttp/response"
	sigtest "github.com/portainer/portainer/pkg/testhelpers"
	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ProxyDockerRequest reads the FIPS global, so tests driving it need the mode set.
func init() {
	fips.InitFIPS(false)
}

func TestTransport_updateDefaultGitBranch(t *testing.T) {
	t.Parallel()
	type fields struct {
		gitService portainer.GitService
	}

	type args struct {
		request *http.Request
	}

	commitId := "my-latest-commit-id"
	defaultFields := fields{
		gitService: testhelpers.NewGitService(nil, commitId),
	}

	tests := []struct {
		name          string
		fields        fields
		args          args
		wantErr       bool
		expectedQuery string
	}{
		{
			name:   "append commit ID",
			fields: defaultFields,
			args: args{
				request: httptest.NewRequest(http.MethodPost, "http://unixsocket/build?dockerfile=Dockerfile&remote=https://my-host.com/my-user/my-repo.git&t=my-image", nil),
			},
			wantErr:       false,
			expectedQuery: fmt.Sprintf("dockerfile=Dockerfile&remote=https%%3A%%2F%%2Fmy-host.com%%2Fmy-user%%2Fmy-repo.git%%23%s&t=my-image", commitId),
		},
		{
			name:   "not append commit ID",
			fields: defaultFields,
			args: args{
				request: httptest.NewRequest(http.MethodPost, "http://unixsocket/build?dockerfile=Dockerfile&remote=https://my-host.com/my-user/my-repo/my-file&t=my-image", nil),
			},
			wantErr:       false,
			expectedQuery: "dockerfile=Dockerfile&remote=https://my-host.com/my-user/my-repo/my-file&t=my-image",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &Transport{
				gitService: tt.fields.gitService,
			}
			err := transport.updateDefaultGitBranch(tt.args.request)
			if (err != nil) != tt.wantErr {
				t.Errorf("updateDefaultGitBranch() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			assert.Equal(t, tt.expectedQuery, tt.args.request.URL.RawQuery)
		})
	}
}

type RoutesDefinition map[[2]string]any

func mockDockerAPIServer(t *testing.T, routes RoutesDefinition) (*httptest.Server, string) {
	version := "1.51"

	v := func(path string) string {
		return "/v" + version + path
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/_ping" {
			w.Header().Add("Api-Version", version)
			_, _ = w.Write([]byte{})
			return
		}

		for defs, rValue := range routes {
			method, path := defs[0], defs[1]
			if r.Method == method && r.URL.Path == v(path) {
				_ = response.JSON(w, rValue)
				return
			}
		}

		http.NotFound(w, r)
	}))
	require.NotNil(t, srv)

	return srv, version
}

func TestTransport_adminProxy(t *testing.T) {
	t.Parallel()
	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}
	std2 := portainer.User{ID: 3, Username: "std2", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.User().Create(&std2))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std1.ID: portainer.AccessPolicy{RoleID: 1}},
		}))

		return nil
	}))
	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		// allowed routes
		{http.MethodGet, "/plugins"}:            nil,
		{http.MethodGet, "/plugins/xxx/json"}:   nil,
		{http.MethodGet, "/plugins/privileges"}: nil,
		// admin routes ; see `adminOnlyRoutes`
		{http.MethodDelete, "/plugins/xxx"}:              nil,
		{http.MethodPost, "/plugins/sshfs/enable"}:       nil, // simulate plugin "sshfs"
		{http.MethodPost, "/plugins/vieux/sshfs/enable"}: nil, // simulate "vieux/sshfs"
		{http.MethodPost, "/plugins/xxx/disable"}:        nil,
		{http.MethodPost, "/plugins/pull"}:               nil,
		{http.MethodPost, "/plugins/xxx/push"}:           nil,
		{http.MethodPost, "/plugins/xxx/upgrade"}:        nil,
		{http.MethodPost, "/plugins/xxx/set"}:            nil,
		{http.MethodPost, "/plugins/create"}:             nil,
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method string, url string, token portainer.TokenData) (*http.Response, error) {
		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, nil)
		req = req.WithContext(security.StoreTokenData(req, &token))
		require.NotNil(t, req)

		return transport.ProxyDockerRequest(req)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}
	std2Token := portainer.TokenData{ID: std2.ID, Username: std2.Username, Role: std2.Role}

	{
		r, err := test(http.MethodGet, "/plugins", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/plugins", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/plugins", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/pull", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/pull", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/pull", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/sshfs/enable", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/sshfs/enable", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/vieux/sshfs/enable", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/plugins/vieux/sshfs/enable", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}
}

func TestTransport_getRealResourceID(t *testing.T) {
	t.Parallel()
	srv, _ := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodGet, "/networks"}:           []network.Summary{{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", Name: "mynetwork"}},
		{http.MethodGet, "/networks/mynetwork"}: network.Inspect{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", Name: "mynetwork"},
		{http.MethodGet, "/networks/16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4"}:        network.Inspect{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", Name: "mynetwork"},
		{http.MethodGet, "/containers/mycontainer/json"}:                                                      container.InspectResponse{ContainerJSONBase: &container.ContainerJSONBase{ID: "545fc03ed1fd5008c3bfa2441209ff024e21e396acbeb58b2355930ad1295aa6", Name: "mycontainer"}},
		{http.MethodGet, "/containers/545fc03ed1fd5008c3bfa2441209ff024e21e396acbeb58b2355930ad1295aa6/json"}: container.InspectResponse{ContainerJSONBase: &container.ContainerJSONBase{ID: "545fc03ed1fd5008c3bfa2441209ff024e21e396acbeb58b2355930ad1295aa6", Name: "mycontainer"}},
		{http.MethodGet, "/services/myservice"}:                                                               swarm.Service{ID: "ibt43uf5awhg06bxp8rkd7bhi", Spec: swarm.ServiceSpec{Annotations: swarm.Annotations{Name: "myservice"}}},
		{http.MethodGet, "/services/ibt43uf5awhg06bxp8rkd7bhi"}:                                               swarm.Service{ID: "ibt43uf5awhg06bxp8rkd7bhi", Spec: swarm.ServiceSpec{Annotations: swarm.Annotations{Name: "myservice"}}},
		{http.MethodGet, "/configs/myconfig"}:                                                                 swarm.Config{ID: "3mlqqza0k413ecebk0mfa11em", Spec: swarm.ConfigSpec{Annotations: swarm.Annotations{Name: "myconfig"}}},
		{http.MethodGet, "/configs/3mlqqza0k413ecebk0mfa11em"}:                                                swarm.Config{ID: "3mlqqza0k413ecebk0mfa11em", Spec: swarm.ConfigSpec{Annotations: swarm.Annotations{Name: "myconfig"}}},
		{http.MethodGet, "/secrets/mysecret"}:                                                                 swarm.Secret{ID: "v9i7o4ivg33u4z3jfyxto162d", Spec: swarm.SecretSpec{Annotations: swarm.Annotations{Name: "mysecret"}}},
		{http.MethodGet, "/secrets/v9i7o4ivg33u4z3jfyxto162d"}:                                                swarm.Secret{ID: "v9i7o4ivg33u4z3jfyxto162d", Spec: swarm.SecretSpec{Annotations: swarm.Annotations{Name: "mysecret"}}},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint: &portainer.Endpoint{URL: srv.URL},
	}

	client, err := transport.dockerClientFactory.CreateClient(transport.endpoint, "", nil)
	require.NoError(t, err)
	require.NotNil(t, client)

	test := func(rctype portainer.ResourceControlType, name string, id string, errOnUnknown bool) {
		// by id
		got, err := getDockerResourceUUID(client, rctype, id)
		require.NoError(t, err)
		require.Equal(t, id, got)

		// by name
		got, err = getDockerResourceUUID(client, rctype, name)
		require.NoError(t, err)
		require.Equal(t, id, got)

		// unknown for this type
		_, err = getDockerResourceUUID(client, rctype, "unknown")
		if errOnUnknown {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
	}

	test(portainer.NetworkResourceControl, "mynetwork", "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", true)
	test(portainer.ContainerResourceControl, "mycontainer", "545fc03ed1fd5008c3bfa2441209ff024e21e396acbeb58b2355930ad1295aa6", true)
	test(portainer.VolumeResourceControl, "anything", "", false)
	test(portainer.ServiceResourceControl, "myservice", "ibt43uf5awhg06bxp8rkd7bhi", true)
	test(portainer.ConfigResourceControl, "myconfig", "3mlqqza0k413ecebk0mfa11em", true)
	test(portainer.SecretResourceControl, "mysecret", "v9i7o4ivg33u4z3jfyxto162d", true)

	// validate that other types are not supported
	_, err = getDockerResourceUUID(client, portainer.ContainerGroupResourceControl, "")
	require.Error(t, err)
}

func TestTransport_proxyNetworkRequest(t *testing.T) {
	t.Parallel()
	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}
	std2 := portainer.User{ID: 3, Username: "std2", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.User().Create(&std2))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std1.ID: portainer.AccessPolicy{RoleID: 1}},
		}))

		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl("16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", portainer.NetworkResourceControl, std1.ID)))
		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl("mycontainerid", portainer.ContainerResourceControl, std1.ID)))
		// std1 owns a network named "prune", which must not grant access to the prune endpoint
		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl("prune", portainer.NetworkResourceControl, std1.ID)))

		return nil
	}))

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodGet, "/networks"}:           []network.Summary{{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", Name: "mynetwork"}},
		{http.MethodGet, "/networks/mynetwork"}: network.Inspect{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", Name: "mynetwork"},
		{http.MethodGet, "/networks/16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4"}:             network.Inspect{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", Name: "mynetwork"},
		{http.MethodPost, "/networks/mynetwork/connect"}:                                                           struct{}{},
		{http.MethodPost, "/networks/16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4/connect"}:    struct{}{},
		{http.MethodPost, "/networks/mynetwork/disconnect"}:                                                        struct{}{},
		{http.MethodPost, "/networks/16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4/disconnect"}: struct{}{},
		{http.MethodDelete, "/networks/mynetwork"}:                                                                 struct{}{},
		{http.MethodDelete, "/networks/16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4"}:          struct{}{},
		{http.MethodPost, "/networks/create"}:                                                                      network.CreateResponse{ID: "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4"},
		{http.MethodPost, "/networks/prune"}:                                                                       struct{}{},
		{http.MethodGet, "/containers/mycontainer/json"}:                                                           container.InspectResponse{ContainerJSONBase: &container.ContainerJSONBase{ID: "mycontainerid", Name: "mycontainer"}},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method string, url string, token portainer.TokenData) (*http.Response, error) {
		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, strings.NewReader(`{"Container":"mycontainer"}`))
		req = req.WithContext(security.StoreTokenData(req, &token))
		require.NotNil(t, req)

		return transport.proxyNetworkRequest(req, url)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}
	std2Token := portainer.TokenData{ID: std2.ID, Username: std2.Username, Role: std2.Role}

	{
		r, err := test(http.MethodGet, "/networks", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		var resp []network.Summary
		require.NoError(t, json.NewDecoder(r.Body).Decode(&resp))
		require.Len(t, resp, 1)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/networks", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		var resp []network.Summary
		require.NoError(t, json.NewDecoder(r.Body).Decode(&resp))
		require.Len(t, resp, 1)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/networks", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		var resp []network.Summary
		require.NoError(t, json.NewDecoder(r.Body).Decode(&resp))
		require.Empty(t, resp)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/networks/mynetwork", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/networks/mynetwork", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/networks/mynetwork", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodGet, "/networks/unknown", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusNotFound, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/mynetwork/connect", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/mynetwork/connect", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.NoError(t, r.Body.Close())
		require.Equal(t, http.StatusOK, r.StatusCode)
	}

	{
		r, err := test(http.MethodPost, "/networks/mynetwork/connect", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.NoError(t, r.Body.Close())
		require.Equal(t, http.StatusForbidden, r.StatusCode)
	}

	{
		r, err := test(http.MethodPost, "/networks/mynetwork/disconnect", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/mynetwork/disconnect", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/mynetwork/disconnect", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodDelete, "/networks/mynetwork", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodDelete, "/networks/mynetwork", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodDelete, "/networks/mynetwork", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/create", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusCreated, r.StatusCode)
		require.Equal(t, "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", r.Header.Get("Location"))
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/create", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusCreated, r.StatusCode)
		require.Equal(t, "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", r.Header.Get("Location"))
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/create", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusCreated, r.StatusCode)
		require.Equal(t, "16e37c629e88694663791dc738fd37affb908d7b85ce00a20680675d10554fd4", r.Header.Get("Location"))
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/prune", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/prune", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	{
		r, err := test(http.MethodPost, "/networks/prune", std2Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}
}

func TestTransport_proxyExecRequest_accessControl(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}
	std2 := portainer.User{ID: 3, Username: "std2", Role: portainer.StandardUserRole}

	containerID := "1111"
	execID := "2222"

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.User().Create(&std2))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID:   1,
			Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{
				std1.ID: portainer.AccessPolicy{RoleID: 1},
				std2.ID: portainer.AccessPolicy{RoleID: 1},
			},
		}))

		// Only std1 owns the container, std2 has no resource control for it
		require.NoError(t, tx.ResourceControl().Create(
			authorization.NewPrivateResourceControl(containerID, portainer.ContainerResourceControl, std1.ID),
		))

		return nil
	})
	require.NoError(t, err)

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodGet, "/exec/" + execID + "/json"}:    container.ExecInspect{ExecID: execID, ContainerID: containerID},
		{http.MethodPost, "/exec/" + execID + "/start"}:  struct{}{},
		{http.MethodPost, "/exec/" + execID + "/resize"}: struct{}{},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method, url string, token portainer.TokenData) (*http.Response, error) {
		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, nil)
		req = req.WithContext(security.StoreTokenData(req, &token))
		return transport.ProxyDockerRequest(req)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}
	std2Token := portainer.TokenData{ID: std2.ID, Username: std2.Username, Role: std2.Role}

	// admin can exec into any container
	r, err := test(http.MethodPost, "/exec/"+execID+"/start", adminToken)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// std1 owns the container, all exec operations allowed
	r, err = test(http.MethodPost, "/exec/"+execID+"/start", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodGet, "/exec/"+execID+"/json", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodPost, "/exec/"+execID+"/resize", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// std2 does NOT own the container, all exec operations must be blocked
	r, err = test(http.MethodPost, "/exec/"+execID+"/start", std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodGet, "/exec/"+execID+"/json", std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodPost, "/exec/"+execID+"/resize", std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())
}

func TestTransport_proxyExecRequest_createClientError(t *testing.T) {
	t.Parallel()

	// AzureEnvironment type causes CreateClient to return an error immediately
	transport := &Transport{
		endpoint:      &portainer.Endpoint{Type: portainer.AzureEnvironment},
		HTTPTransport: &http.Transport{},
	}

	req := httptest.NewRequest(http.MethodPost, "http://localhost/v1.51/exec/2222/start", nil)
	resp, err := transport.ProxyDockerRequest(req)
	require.Error(t, err)
	require.Nil(t, resp)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}
}

func TestTransport_proxyExecRequest_inspectError(t *testing.T) {
	t.Parallel()

	// Mock server that handles /_ping (for Docker client negotiation) but no exec routes
	srv, version := mockDockerAPIServer(t, RoutesDefinition{})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		HTTPTransport: &http.Transport{},
	}

	req := httptest.NewRequest(http.MethodPost, srv.URL+"/v"+version+"/exec/2222/start", nil)
	resp, err := transport.ProxyDockerRequest(req)
	require.Error(t, err)
	require.Nil(t, resp)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}
}

func TestTransport_proxyImageRequest_Prune(t *testing.T) {
	t.Parallel()
	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std1.ID: portainer.AccessPolicy{RoleID: 1}},
		}))

		return nil
	}))

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodPost, "/images/prune"}: struct {
			ImagesDeleted  []any `json:"ImagesDeleted"`
			SpaceReclaimed int   `json:"SpaceReclaimed"`
		}{
			ImagesDeleted:  []any{},
			SpaceReclaimed: 0,
		},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method string, url string, token portainer.TokenData) (*http.Response, error) {
		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, nil)
		req = req.WithContext(security.StoreTokenData(req, &token))
		require.NotNil(t, req)

		return transport.proxyImageRequest(req, url)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}

	// Admin should be able to prune images
	{
		r, err := test(http.MethodPost, "/images/prune", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	// Standard user should NOT be able to prune images (administrator operation)
	{
		r, err := test(http.MethodPost, "/images/prune", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}
}

func TestTransport_proxyBuildRequest_Prune(t *testing.T) {
	t.Parallel()
	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std1.ID: portainer.AccessPolicy{RoleID: 1}},
		}))

		return nil
	}))

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodPost, "/build/prune"}: struct {
			CachesDeleted  []string `json:"CachesDeleted"`
			SpaceReclaimed int      `json:"SpaceReclaimed"`
		}{
			CachesDeleted:  []string{},
			SpaceReclaimed: 0,
		},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method string, url string, token portainer.TokenData) (*http.Response, error) {
		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, nil)
		req = req.WithContext(security.StoreTokenData(req, &token))
		require.NotNil(t, req)

		return transport.proxyBuildRequest(req, url)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}

	// Admin should be able to prune build cache
	{
		r, err := test(http.MethodPost, "/build/prune", adminToken)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusOK, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	// Standard user should NOT be able to prune build cache (administrator operation)
	{
		r, err := test(http.MethodPost, "/build/prune", std1Token)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}
}

func TestTransport_proxyContainerRequest(t *testing.T) {
	t.Parallel()

	const containerID = "1111"

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}
	std2 := portainer.User{ID: 3, Username: "std2", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.User().Create(&std2))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std1.ID: portainer.AccessPolicy{RoleID: 1}},
		}))
		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl(containerID, portainer.ContainerResourceControl, std1.ID)))

		return nil
	}))

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodPost, "/containers/" + containerID + "/start"}:    struct{}{},
		{http.MethodGet, "/containers/" + containerID + "/attach/ws"}: struct{}{},
		{http.MethodDelete, "/containers/" + containerID}:             struct{}{},
		{http.MethodPost, "/containers/prune"}:                        struct{}{},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method, url string, token portainer.TokenData) (*http.Response, error) {
		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, nil)
		req = req.WithContext(security.StoreTokenData(req, &token))
		return transport.proxyContainerRequest(req, url)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}
	std2Token := portainer.TokenData{ID: std2.ID, Username: std2.Username, Role: std2.Role}

	// /containers/{id}/start (2-segment): admin and owner allowed, non-owner denied
	r, err := test(http.MethodPost, "/containers/"+containerID+"/start", adminToken)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodPost, "/containers/"+containerID+"/start", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodPost, "/containers/"+containerID+"/start", std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// /containers/{id}/attach/ws (3-segment): admin and owner allowed, non-owner denied
	r, err = test(http.MethodGet, "/containers/"+containerID+"/attach/ws", adminToken)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodGet, "/containers/"+containerID+"/attach/ws", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodGet, "/containers/"+containerID+"/attach/ws", std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// DELETE /containers/{id}: non-owner denied, admin allowed
	// std2 must be tested before admin: a successful delete removes the resource control from the datastore
	r, err = test(http.MethodDelete, "/containers/"+containerID, std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodDelete, "/containers/"+containerID, adminToken)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// /containers/prune: admin-only
	r, err = test(http.MethodPost, "/containers/prune", adminToken)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	r, err = test(http.MethodPost, "/containers/prune", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())
}

func TestTransport_proxyCommitRequest(t *testing.T) {
	t.Parallel()

	const containerID = "1111"

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}
	std2 := portainer.User{ID: 3, Username: "std2", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.User().Create(&std2))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{
				std1.ID: portainer.AccessPolicy{RoleID: 1},
				std2.ID: portainer.AccessPolicy{RoleID: 1},
			},
		}))
		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl(containerID, portainer.ContainerResourceControl, std1.ID)))

		return nil
	})
	require.NoError(t, err)

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodPost, "/commit"}: struct{}{},
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	f := func(query string, user portainer.User, expectedStatus int) {
		t.Helper()

		req := httptest.NewRequest(http.MethodPost, srv.URL+"/v"+version+"/commit"+query, nil)
		req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}))

		r, err := transport.ProxyDockerRequest(req)
		require.NoError(t, err)
		require.Equal(t, expectedStatus, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}

	// admin can commit any container
	f("?container="+containerID, admin, http.StatusOK)

	// the owner can commit the container
	f("?container="+containerID+"&repo=img", std1, http.StatusOK)

	// a user without access cannot commit the container
	f("?container="+containerID, std2, http.StatusForbidden)

	// a missing container parameter is denied
	f("", std1, http.StatusForbidden)

	// an empty container parameter is denied
	f("?container=", std1, http.StatusForbidden)

	// a repeated container parameter is denied
	f("?container="+containerID+"&container=other", std1, http.StatusForbidden)
}

// noopReverseTunnelService absorbs the keep-alive an Edge environment sends after
// a successful request.
type noopReverseTunnelService struct {
	portainer.ReverseTunnelService
}

func (s *noopReverseTunnelService) UpdateLastActivity(endpointID portainer.EndpointID) {}

// proxyForSignatureTest sends a request through proxyDockerRequest and returns the
// headers the daemon received. The path is deliberately outside
// prefixProxyFuncMap so the request falls straight through to the daemon.
func proxyForSignatureTest(t *testing.T, endpointType portainer.EndpointType, signatureService portainer.DigitalSignatureService, fipsMode bool) (http.Header, error) {
	t.Helper()

	var capturedHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	transport := &Transport{
		endpoint:             &portainer.Endpoint{URL: srv.URL, Type: endpointType},
		signatureService:     signatureService,
		reverseTunnelService: &noopReverseTunnelService{},
		HTTPTransport:        &http.Transport{},
	}

	req := httptest.NewRequest(http.MethodGet, srv.URL+"/info", nil)
	req.RequestURI = ""

	resp, err := transport.proxyDockerRequest(req, fipsMode)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}

	return capturedHeaders, err
}

func TestTransport_proxyDockerRequest_SignsOnlyOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		endpointType portainer.EndpointType
		fipsMode     bool
		wantSigned   bool
	}{
		{
			name:         "agent environment outside FIPS mode is signed",
			endpointType: portainer.AgentOnDockerEnvironment,
			fipsMode:     false,
			wantSigned:   true,
		},
		{
			name:         "edge agent environment outside FIPS mode is signed",
			endpointType: portainer.EdgeAgentOnDockerEnvironment,
			fipsMode:     false,
			wantSigned:   true,
		},
		{
			name:         "agent environment in FIPS mode is unsigned",
			endpointType: portainer.AgentOnDockerEnvironment,
			fipsMode:     true,
			wantSigned:   false,
		},
		{
			name:         "edge agent environment in FIPS mode is unsigned",
			endpointType: portainer.EdgeAgentOnDockerEnvironment,
			fipsMode:     true,
			wantSigned:   false,
		},
		// The signature is only ever meant for agents, so a plain Docker
		// environment stays unsigned in either mode.
		{
			name:         "plain docker environment outside FIPS mode is unsigned",
			endpointType: portainer.DockerEnvironment,
			fipsMode:     false,
			wantSigned:   false,
		},
		{
			name:         "plain docker environment in FIPS mode is unsigned",
			endpointType: portainer.DockerEnvironment,
			fipsMode:     true,
			wantSigned:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			headers, err := proxyForSignatureTest(t, test.endpointType, sigtest.NewSignatureService(t), test.fipsMode)
			require.NoError(t, err)

			if test.wantSigned {
				require.NotEmpty(t, headers.Get(portainer.PortainerAgentPublicKeyHeader))
				require.NotEmpty(t, headers.Get(portainer.PortainerAgentSignatureHeader))
			} else {
				require.Empty(t, headers.Get(portainer.PortainerAgentPublicKeyHeader))
				require.Empty(t, headers.Get(portainer.PortainerAgentSignatureHeader))
			}
		})
	}
}

// In FIPS mode the signature must never be computed, not merely dropped after the
// fact, so a signature service that always fails must not break the request.
func TestTransport_proxyDockerRequest_FIPSModeNeverCreatesSignature(t *testing.T) {
	t.Parallel()

	_, err := proxyForSignatureTest(t, portainer.AgentOnDockerEnvironment, sigtest.NewFailingSignatureService(), true)
	require.NoError(t, err)
}

func TestTransport_proxyDockerRequest_SignatureFailurePropagatesOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	_, err := proxyForSignatureTest(t, portainer.AgentOnDockerEnvironment, sigtest.NewFailingSignatureService(), false)
	require.Error(t, err)
	require.ErrorContains(t, err, "signature failure")
}

func TestTransport_ProxyDockerRequest_rejectsEncodedSeparator(t *testing.T) {
	t.Parallel()

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodGet, "/images/alpine/get"}: nil,
	})
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{URL: srv.URL},
		dataStore:     nil,
		HTTPTransport: &http.Transport{},
	}

	proxy := func(url string) (*http.Response, error) {
		req := httptest.NewRequest(http.MethodGet, srv.URL+"/v"+version+url, nil)
		require.NotNil(t, req)

		return transport.ProxyDockerRequest(req)
	}

	// encoded slash path is rejected.
	for _, encoded := range []string{
		"/images%2falpine%2fget",
		"/images%2Falpine%2Fget",
		"/exec%2fabc123%2fstart",
		"/images%5calpine%5cget",
	} {
		r, err := proxy(encoded)
		require.NoError(t, err)
		require.NotNil(t, r)
		require.Equal(t, http.StatusForbidden, r.StatusCode, "expected %q to be rejected", encoded)
		require.NoError(t, r.Body.Close())
	}

	// Literal slash path passes the guard and reaches the daemon.
	r, err := proxy("/images/alpine/get")
	require.NoError(t, err)
	require.NotNil(t, r)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())
}

func TestTransport_proxyDockerRequest_agentWebsocketIsAdminOnly(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	transport := &Transport{
		endpoint:             &portainer.Endpoint{URL: srv.URL, Type: portainer.AgentOnDockerEnvironment},
		signatureService:     sigtest.NewSignatureService(t),
		reverseTunnelService: &noopReverseTunnelService{},
		HTTPTransport:        &http.Transport{},
	}

	admin := portainer.TokenData{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std := portainer.TokenData{ID: 2, Username: "std", Role: portainer.StandardUserRole}

	f := func(token portainer.TokenData, path string, expectedStatus int) {
		t.Helper()

		req := httptest.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.RequestURI = ""
		req = req.WithContext(security.StoreTokenData(req, &token))

		resp, err := transport.proxyDockerRequest(req, false)
		require.NoError(t, err)
		require.Equal(t, expectedStatus, resp.StatusCode, path)
		require.NoError(t, resp.Body.Close())
	}

	// standard users cannot reach the agent websocket routes under any prefix
	f(std, "/websocket/attach?id=abc", http.StatusForbidden)
	f(std, "/websocket/exec?id=abc", http.StatusForbidden)
	f(std, "/websocket/pod", http.StatusForbidden)
	f(std, "/v1/websocket/attach?id=abc", http.StatusForbidden)
	f(std, "/v2/websocket/exec?id=abc", http.StatusForbidden)
	f(std, "/v1.41/websocket/attach?id=abc", http.StatusForbidden)
	f(std, "/containers/../websocket/attach?id=abc", http.StatusForbidden)

	// administrators keep access
	f(admin, "/websocket/attach?id=abc", http.StatusOK)
	f(admin, "/v1/websocket/exec?id=abc", http.StatusOK)
	f(admin, "/v2/websocket/attach?id=abc", http.StatusOK)

	// other agent routes are not affected
	f(std, "/v2/agents", http.StatusOK)
	f(std, "/ping", http.StatusOK)
}

func TestTransport_proxyBuildRequest_NetworkMode(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std := portainer.User{ID: 2, Username: "std", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		if err := tx.User().Create(&admin); err != nil {
			return err
		}

		if err := tx.User().Create(&std); err != nil {
			return err
		}

		if err := tx.Endpoint().Create(&portainer.Endpoint{ID: 1, Name: "env"}); err != nil {
			return err
		}

		return tx.ResourceControl().Create(authorization.NewPrivateResourceControl("ownernetid", portainer.NetworkResourceControl, admin.ID))
	})
	require.NoError(t, err)

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodPost, "/build"}:              map[string]any{},
		{http.MethodGet, "/networks/ownernet"}:   network.Inspect{ID: "ownernetid", Name: "ownernet"},
		{http.MethodGet, "/networks/ownernetid"}: network.Inspect{ID: "ownernetid", Name: "ownernet"},
		{http.MethodGet, "/networks/host"}:       network.Inspect{ID: "hostid", Name: "host", Driver: "host"},
		{http.MethodGet, "/networks/hostid"}:     network.Inspect{ID: "hostid", Name: "host", Driver: "host"},
		{http.MethodGet, "/networks/nat"}:        network.Inspect{ID: "natid", Name: "nat", Driver: "bridge"},
	})
	t.Cleanup(srv.Close)

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	f := func(user portainer.User, query string, contentType string, body string, wantStatus int) {
		t.Helper()

		req := httptest.NewRequest(http.MethodPost, srv.URL+"/v"+version+"/build"+query, strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}))

		resp, err := transport.proxyBuildRequest(req, "/build")
		require.NoError(t, err)
		require.Equal(t, wantStatus, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	}

	// a build without networkmode needs no authorization
	f(std, "", "", "FROM scratch", http.StatusOK)

	// building on Docker's built-in host network needs no authorization
	f(std, "?networkmode=host", "", "FROM scratch", http.StatusOK)

	// referencing Docker's built-in host network by ID needs no authorization either
	f(std, "?networkmode=hostid", "", "FROM scratch", http.StatusOK)

	// building on a user-created network named like a built-in one is forbidden
	f(std, "?networkmode=nat", "", "FROM scratch", http.StatusForbidden)

	// building on a network privately owned by another user is forbidden
	f(std, "?networkmode=ownernet", "", "FROM scratch", http.StatusForbidden)

	// referencing that network by ID is forbidden too
	f(std, "?networkmode=ownernetid", "", "FROM scratch", http.StatusForbidden)

	// smuggling networkmode through a form encoded body, which the daemon also reads, is forbidden
	f(std, "", "application/x-www-form-urlencoded", "networkmode=ownernet", http.StatusForbidden)

	// a repeated networkmode cannot hide a forbidden value behind an allowed one
	f(std, "?networkmode=host&networkmode=ownernet", "", "FROM scratch", http.StatusForbidden)

	// administrators may build on any network
	f(admin, "?networkmode=ownernet", "", "FROM scratch", http.StatusOK)
}

func TestTransport_proxyNetworkRequest_ConnectionContainer(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	attacker := portainer.User{ID: 2, Username: "attacker", Role: portainer.StandardUserRole}
	victim := portainer.User{ID: 3, Username: "victim", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		for _, user := range []*portainer.User{&admin, &attacker, &victim} {
			if err := tx.User().Create(user); err != nil {
				return err
			}
		}

		if err := tx.Endpoint().Create(&portainer.Endpoint{ID: 1, Name: "env"}); err != nil {
			return err
		}

		for _, rc := range []*portainer.ResourceControl{
			authorization.NewPrivateResourceControl("attackernetid", portainer.NetworkResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("victimnetid", portainer.NetworkResourceControl, victim.ID),
			authorization.NewPrivateResourceControl("attackerctrid", portainer.ContainerResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("victimctrid", portainer.ContainerResourceControl, victim.ID),
		} {
			if err := tx.ResourceControl().Create(rc); err != nil {
				return err
			}
		}

		return nil
	})
	require.NoError(t, err)

	routes := RoutesDefinition{}
	for _, name := range []string{"attackernet", "victimnet", "bridge"} {
		routes[[2]string{http.MethodGet, "/networks/" + name}] = network.Inspect{ID: name + "id", Name: name, Driver: "bridge"}
		routes[[2]string{http.MethodGet, "/networks/" + name + "id"}] = network.Inspect{ID: name + "id", Name: name, Driver: "bridge"}
		routes[[2]string{http.MethodPost, "/networks/" + name + "/connect"}] = struct{}{}
		routes[[2]string{http.MethodPost, "/networks/" + name + "/disconnect"}] = struct{}{}
	}

	for _, name := range []string{"attackerctr", "victimctr", "orphanctr"} {
		inspect := container.InspectResponse{ContainerJSONBase: &container.ContainerJSONBase{ID: name + "id", Name: name}, Config: &container.Config{}}
		routes[[2]string{http.MethodGet, "/containers/" + name + "/json"}] = inspect
		routes[[2]string{http.MethodGet, "/containers/" + name + "id/json"}] = inspect
	}

	srv, version := mockDockerAPIServer(t, routes)
	t.Cleanup(srv.Close)

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	f := func(user portainer.User, action string, networkName string, body string, wantStatus int) {
		t.Helper()

		url := "/networks/" + networkName + "/" + action
		req := httptest.NewRequest(http.MethodPost, srv.URL+"/v"+version+url, strings.NewReader(body))
		req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}))

		resp, err := transport.proxyNetworkRequest(req, url)
		require.NoError(t, err)
		require.Equal(t, wantStatus, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	}

	// connecting an owned container to an owned network is allowed
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr"}`, http.StatusOK)

	// disconnecting an owned container from an owned network is allowed
	f(attacker, "disconnect", "attackernet", `{"Container":"attackerctr"}`, http.StatusOK)

	// connecting an owned container to another user's network is forbidden
	f(attacker, "connect", "victimnet", `{"Container":"attackerctr"}`, http.StatusForbidden)

	// pulling another user's container into an owned network is forbidden
	f(attacker, "connect", "attackernet", `{"Container":"victimctr"}`, http.StatusForbidden)

	// referencing that container by ID is forbidden too
	f(attacker, "connect", "attackernet", `{"Container":"victimctrid"}`, http.StatusForbidden)

	// a lowercase key, which the daemon also accepts, is forbidden too
	f(attacker, "connect", "attackernet", `{"container":"victimctr"}`, http.StatusForbidden)

	// a duplicated key, where the daemon uses the last value, is forbidden too
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","Container":"victimctr"}`, http.StatusForbidden)

	// connecting a container with no resource control at all is forbidden
	f(attacker, "connect", "attackernet", `{"Container":"orphanctr"}`, http.StatusForbidden)

	// disconnecting another user's container from an owned network is forbidden
	f(attacker, "disconnect", "attackernet", `{"Container":"victimctr","Force":true}`, http.StatusForbidden)

	// an EndpointConfig.NetworkID naming an owned network by ID is allowed
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{"NetworkID":"attackernetid"}}`, http.StatusOK)

	// an EndpointConfig.NetworkID naming a built-in network is allowed
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{"NetworkID":"bridgeid"}}`, http.StatusOK)

	// an empty or null EndpointConfig is allowed
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{}}`, http.StatusOK)
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":null}`, http.StatusOK)

	// the daemon joins EndpointConfig.NetworkID over the URL network, so another user's network ID is forbidden
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{"NetworkID":"victimnetid"}}`, http.StatusForbidden)

	// another user's network referenced by name in EndpointConfig.NetworkID is forbidden too
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{"NetworkID":"victimnet"}}`, http.StatusForbidden)

	// lowercase keys, which the daemon also accepts, are forbidden too
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","endpointconfig":{"networkid":"victimnetid"}}`, http.StatusForbidden)

	// a duplicated NetworkID key, where the daemon uses the last value, is forbidden too
	f(attacker, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{"NetworkID":"attackernetid","NetworkID":"victimnetid"}}`, http.StatusForbidden)

	// administrators may connect any container to any network
	f(admin, "connect", "victimnet", `{"Container":"attackerctr"}`, http.StatusOK)

	// administrators may reference any network through EndpointConfig.NetworkID
	f(admin, "connect", "attackernet", `{"Container":"attackerctr","EndpointConfig":{"NetworkID":"victimnetid"}}`, http.StatusOK)
}

func TestTransport_proxyDockerRequest_SlashInResourceID(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	attacker := portainer.User{ID: 2, Username: "attacker", Role: portainer.StandardUserRole}
	victim := portainer.User{ID: 3, Username: "victim", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	endpoint := &portainer.Endpoint{ID: 1, Name: "env"}

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		for _, user := range []*portainer.User{&admin, &attacker, &victim} {
			if err := tx.User().Create(user); err != nil {
				return err
			}
		}

		if err := tx.Endpoint().Create(endpoint); err != nil {
			return err
		}

		for _, rc := range []*portainer.ResourceControl{
			authorization.NewPrivateResourceControl("attackernetid", portainer.NetworkResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("connectnetid", portainer.NetworkResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("ownnetid", portainer.NetworkResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("victimnetid", portainer.NetworkResourceControl, victim.ID),
			authorization.NewPrivateResourceControl("attackerctrid", portainer.ContainerResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("victimctrid", portainer.ContainerResourceControl, victim.ID),
			authorization.NewPrivateResourceControl("attackervol_dockerid", portainer.VolumeResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("updatecfgid", portainer.ConfigResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("victimcfgid", portainer.ConfigResourceControl, victim.ID),
			authorization.NewPrivateResourceControl("updatesecretid", portainer.SecretResourceControl, attacker.ID),
			authorization.NewPrivateResourceControl("victimsecretid", portainer.SecretResourceControl, victim.ID),
		} {
			if err := tx.ResourceControl().Create(rc); err != nil {
				return err
			}
		}

		return nil
	})
	require.NoError(t, err)

	attackerCtr := container.InspectResponse{ContainerJSONBase: &container.ContainerJSONBase{ID: "attackerctrid", Name: "/attackerctr"}, Config: &container.Config{}}
	victimCtr := container.InspectResponse{ContainerJSONBase: &container.ContainerJSONBase{ID: "victimctrid", Name: "/victimctr"}, Config: &container.Config{}}

	srv, version := mockDockerAPIServer(t, RoutesDefinition{
		{http.MethodGet, "/networks/attackernet"}:                    network.Inspect{ID: "attackernetid", Name: "attackernet"},
		{http.MethodGet, "/networks/connect"}:                        network.Inspect{ID: "connectnetid", Name: "connect"},
		{http.MethodGet, "/networks/victim/attackernet"}:             network.Inspect{ID: "victimnetid", Name: "victim/attackernet"},
		{http.MethodPost, "/networks/victim/attackernet/connect"}:    struct{}{},
		{http.MethodPost, "/networks/victim/attackernet/disconnect"}: struct{}{},
		{http.MethodDelete, "/networks/victim/attackernet"}:          struct{}{},
		{http.MethodGet, "/networks/attacker/ownnet"}:                network.Inspect{ID: "ownnetid", Name: "attacker/ownnet"},
		{http.MethodPost, "/networks/attacker/ownnet/connect"}:       struct{}{},
		{http.MethodDelete, "/networks/attacker/ownnet"}:             struct{}{},
		{http.MethodGet, "/containers/attackerctr/json"}:             attackerCtr,
		{http.MethodGet, "/containers/attackerctr/alias/json"}:       victimCtr,
		{http.MethodGet, "/containers/attackerctr/alias/logs"}:       struct{}{},
		{http.MethodPost, "/containers/attackerctr/alias/start"}:     struct{}{},
		{http.MethodDelete, "/containers/attackerctr/alias"}:         struct{}{},
		{http.MethodPost, "/containers/attackerctr/start"}:           struct{}{},
		{http.MethodGet, "/info"}:                                    system.Info{ID: "dockerid"},
		{http.MethodGet, "/volumes/victim/attackervol"}:              volume.Volume{Name: "victim/attackervol"},
		{http.MethodDelete, "/volumes/victim/attackervol"}:           struct{}{},
		{http.MethodGet, "/configs/update"}:                          swarm.Config{ID: "updatecfgid"},
		{http.MethodGet, "/configs/victimcfg"}:                       swarm.Config{ID: "victimcfgid"},
		{http.MethodPost, "/configs/update/update"}:                  struct{}{},
		{http.MethodPost, "/configs/victimcfg/update"}:               struct{}{},
		{http.MethodGet, "/secrets/update"}:                          swarm.Secret{ID: "updatesecretid"},
		{http.MethodGet, "/secrets/victimsecret"}:                    swarm.Secret{ID: "victimsecretid"},
		{http.MethodPost, "/secrets/update/update"}:                  struct{}{},
		{http.MethodPost, "/secrets/victimsecret/update"}:            struct{}{},
	})
	t.Cleanup(srv.Close)

	endpoint.URL = srv.URL

	transport := &Transport{
		endpoint:      endpoint,
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	f := func(user portainer.User, method string, url string, body string, wantStatus int) {
		t.Helper()

		req := httptest.NewRequest(method, srv.URL+"/v"+version+url, strings.NewReader(body))
		req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}))

		resp, err := transport.proxyDockerRequest(req, false)
		require.NoError(t, err)
		require.Equal(t, wantStatus, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	}

	// connecting to another user's network whose name contains a slash is forbidden, even when owning a network named after the verb
	f(attacker, http.MethodPost, "/networks/victim/attackernet/connect", `{"Container":"attackerctr"}`, http.StatusForbidden)

	// disconnecting from that network is forbidden too
	f(attacker, http.MethodPost, "/networks/victim/attackernet/disconnect", `{"Container":"attackerctr"}`, http.StatusForbidden)

	// inspecting that network is forbidden, even when owning a network named after its last path segment
	f(attacker, http.MethodGet, "/networks/victim/attackernet", "", http.StatusForbidden)

	// deleting that network is forbidden
	f(attacker, http.MethodDelete, "/networks/victim/attackernet", "", http.StatusForbidden)

	// an owned network whose name contains a slash can still be connected to, inspected and deleted
	f(attacker, http.MethodPost, "/networks/attacker/ownnet/connect", `{"Container":"attackerctr"}`, http.StatusOK)
	f(attacker, http.MethodGet, "/networks/attacker/ownnet", "", http.StatusOK)
	f(attacker, http.MethodDelete, "/networks/attacker/ownnet", "", http.StatusOK)

	// administrators may connect to any network whose name contains a slash
	f(admin, http.MethodPost, "/networks/victim/attackernet/connect", `{"Container":"victimctr"}`, http.StatusOK)

	// a legacy link name resolving to another user's container cannot be inspected
	f(attacker, http.MethodGet, "/containers/attackerctr/alias/json", "", http.StatusForbidden)

	// nor read through any other action
	f(attacker, http.MethodGet, "/containers/attackerctr/alias/logs", "", http.StatusForbidden)

	// nor started
	f(attacker, http.MethodPost, "/containers/attackerctr/alias/start", "", http.StatusForbidden)

	// nor deleted
	f(attacker, http.MethodDelete, "/containers/attackerctr/alias", "", http.StatusForbidden)

	// an owned container keeps working
	f(attacker, http.MethodPost, "/containers/attackerctr/start", "", http.StatusOK)

	// administrators may act on a container through its link name
	f(admin, http.MethodPost, "/containers/attackerctr/alias/start", "", http.StatusOK)

	// deleting another user's volume whose name contains a slash is forbidden, even when owning a volume named after its last path segment
	f(attacker, http.MethodDelete, "/volumes/victim/attackervol", "", http.StatusForbidden)

	// updating another user's config is forbidden, even when owning a config named update
	f(attacker, http.MethodPost, "/configs/victimcfg/update", "", http.StatusForbidden)

	// updating an owned config named update is allowed
	f(attacker, http.MethodPost, "/configs/update/update", "", http.StatusOK)

	// updating another user's secret is forbidden, even when owning a secret named update
	f(attacker, http.MethodPost, "/secrets/victimsecret/update", "", http.StatusForbidden)

	// updating an owned secret named update is allowed
	f(attacker, http.MethodPost, "/secrets/update/update", "", http.StatusOK)
}

func TestTransport_proxyDockerRequest_AgentRoutes(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	standard := portainer.User{ID: 2, Username: "standard", Role: portainer.StandardUserRole}
	endpoint := &portainer.Endpoint{
		ID:                 1,
		Type:               portainer.AgentOnDockerEnvironment,
		UserAccessPolicies: portainer.UserAccessPolicies{standard.ID: portainer.AccessPolicy{RoleID: 1}},
	}
	endpointVolumeBrowsingEnabled := &portainer.Endpoint{
		ID:                 2,
		Type:               portainer.AgentOnDockerEnvironment,
		UserAccessPolicies: portainer.UserAccessPolicies{standard.ID: portainer.AccessPolicy{RoleID: 1}},
		SecuritySettings:   portainer.EndpointSecuritySettings{AllowVolumeBrowserForRegularUsers: true},
	}

	_, ds := datastore.MustNewTestStore(t, true, false)
	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&standard))
		require.NoError(t, tx.Endpoint().Create(endpoint))
		require.NoError(t, tx.Endpoint().Create(endpointVolumeBrowsingEnabled))
		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl("myvolume_dockerid", portainer.VolumeResourceControl, standard.ID)))

		return tx.ResourceControl().Create(authorization.NewPrivateResourceControl("othervolume_dockerid", portainer.VolumeResourceControl, admin.ID))
	}))

	tests := []struct {
		name          string
		user          portainer.User
		endpoint      *portainer.Endpoint
		method        string
		path          string
		wantForwarded bool
	}{
		{name: "standard user cannot read host files", user: standard, method: http.MethodGet, path: "/browse/get?path=/host/etc/hostname"},
		{name: "standard user cannot list host files", user: standard, method: http.MethodGet, path: "/browse/ls?path=/host"},
		{name: "standard user cannot write host files", user: standard, method: http.MethodPost, path: "/browse/put"},
		{name: "standard user cannot delete host files", user: standard, method: http.MethodDelete, path: "/browse/delete?path=/host/tmp/marker"},
		{name: "standard user cannot browse their own volume through the v1 API when volume browsing is off", user: standard, method: http.MethodGet, path: "/v1/browse/myvolume/get?path=/secret"},
		{name: "standard user cannot browse someone else's volume through the v1 API", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v1/browse/othervolume/get?path=/secret"},
		{name: "standard user cannot browse someone else's volume through the v1 API by naming their own in the query", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v1/browse/othervolume/get?volumeID=myvolume&path=/secret"},
		{name: "standard user cannot browse the host through the v1 API", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v1/browse/get?path=/host/etc/hostname"},
		{name: "standard user browses their own volume through the v1 API when volume browsing is on", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v1/browse/myvolume/get?path=/secret", wantForwarded: true},
		{name: "standard user cannot browse their own volume through the unversioned API when volume browsing is off", user: standard, method: http.MethodGet, path: "/browse/get?volumeID=myvolume&path=/secret"},
		{name: "standard user cannot browse someone else's volume through the unversioned API", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/browse/get?volumeID=othervolume&path=/secret"},
		{name: "standard user cannot browse a volume named in the unversioned path", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/browse/myvolume/get?path=/secret"},
		{name: "standard user browses their own volume through the unversioned API when volume browsing is on", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/browse/get?volumeID=myvolume&path=/secret", wantForwarded: true},
		{name: "standard user cannot browse the host through the unversioned API when volume browsing is on", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/browse/get?path=/host/etc/hostname"},
		{name: "standard user cannot browse the host through the v2 API", user: standard, method: http.MethodGet, path: "/v2/browse/get?path=/host/etc/hostname"},
		{name: "standard user cannot browse someone else's volume through the v2 API", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v2/browse/get?volumeID=othervolume&path=/secret"},
		{name: "standard user cannot browse a volume named in the v2 path", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v2/browse/myvolume/get?path=/secret"},
		{name: "standard user browses their own volume through the v2 API when volume browsing is on", user: standard, endpoint: endpointVolumeBrowsingEnabled, method: http.MethodGet, path: "/v2/browse/get?volumeID=myvolume&path=/secret", wantForwarded: true},
		{name: "standard user cannot read the Edge key", user: standard, method: http.MethodGet, path: "/key"},
		{name: "standard user pings the agent", user: standard, method: http.MethodGet, path: "/ping", wantForwarded: true},
		{name: "standard user lists agents", user: standard, method: http.MethodGet, path: "/agents", wantForwarded: true},
		{name: "standard user lists agents through the v2 API", user: standard, method: http.MethodGet, path: "/v2/agents", wantForwarded: true},
		{name: "standard user reads host info", user: standard, method: http.MethodGet, path: "/host/info", wantForwarded: true},
		{name: "standard user reads host info through the v2 API", user: standard, method: http.MethodGet, path: "/v2/host/info", wantForwarded: true},
		{name: "standard user reads Docker storage usage", user: standard, method: http.MethodGet, path: "/host/docker-storage", wantForwarded: true},
		{name: "admin reads host files", user: admin, method: http.MethodGet, path: "/browse/get?path=/host/etc/hostname", wantForwarded: true},
		{name: "admin browses any volume through the v1 API regardless of volume browsing setting", user: admin, method: http.MethodGet, path: "/v1/browse/othervolume/get?path=/secret", wantForwarded: true},
		{name: "admin reads the Edge key", user: admin, method: http.MethodGet, path: "/key", wantForwarded: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			testEndpoint := endpoint
			if test.endpoint != nil {
				testEndpoint = test.endpoint
			}

			wantPath, _, _ := strings.Cut(test.path, "?")

			var forwarded atomic.Bool
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == wantPath {
					forwarded.Store(true)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer agent.Close()

			transport := &Transport{
				endpoint:         testEndpoint,
				dataStore:        ds,
				signatureService: sigtest.NewSignatureService(t),
				HTTPTransport:    &http.Transport{},
				// Lets getVolumeResourceID build "<volume>_dockerid" without a Docker client.
				dockerID: "dockerid",
			}

			request := httptest.NewRequest(test.method, agent.URL+test.path, nil)
			request = request.WithContext(security.StoreTokenData(request, &portainer.TokenData{
				ID:       test.user.ID,
				Username: test.user.Username,
				Role:     test.user.Role,
			}))

			resp, err := transport.proxyDockerRequest(request, false)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			require.Equal(t, test.wantForwarded, forwarded.Load())
			if !test.wantForwarded {
				require.Equal(t, http.StatusForbidden, resp.StatusCode)
			}
		})
	}
}

func TestTransport_proxyDockerRequest_PodmanNativeAPIIsAdminOnly(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	standard := portainer.User{ID: 2, Username: "standard", Role: portainer.StandardUserRole}
	endpoint := &portainer.Endpoint{
		ID:                 1,
		Type:               portainer.DockerEnvironment,
		ContainerEngine:    portainer.ContainerEnginePodman,
		UserAccessPolicies: portainer.UserAccessPolicies{standard.ID: portainer.AccessPolicy{RoleID: 1}},
	}

	_, ds := datastore.MustNewTestStore(t, true, false)
	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&standard))

		return tx.Endpoint().Create(endpoint)
	}))

	tests := []struct {
		name          string
		user          portainer.User
		method        string
		path          string
		wantForwarded bool
	}{
		{name: "standard user cannot create a container", user: standard, method: http.MethodPost, path: "/v5.0.0/libpod/containers/create"},
		{name: "standard user cannot start a container", user: standard, method: http.MethodPost, path: "/v5.0.0/libpod/containers/abc/start"},
		{name: "standard user cannot list containers", user: standard, method: http.MethodGet, path: "/v5.0.0/libpod/containers/json"},
		{name: "standard user cannot reach the unversioned API", user: standard, method: http.MethodPost, path: "/libpod/containers/create"},
		{name: "standard user cannot reach the API through the agent v1 prefix", user: standard, method: http.MethodPost, path: "/v1/libpod/containers/create"},
		{name: "standard user cannot reach the API through the agent v2 prefix", user: standard, method: http.MethodPost, path: "/v2/libpod/containers/create"},
		{name: "standard user cannot create a privileged container through the Docker-compatible API under the agent v1 prefix", user: standard, method: http.MethodPost, path: "/v1/containers/create"},
		{name: "admin creates a container", user: admin, method: http.MethodPost, path: "/v5.0.0/libpod/containers/create", wantForwarded: true},
		{name: "standard user cannot reach the API by climbing out of an agent route", user: standard, method: http.MethodPost, path: "/v2/agents/../libpod/containers/create"},
		{name: "standard user cannot reach the API under a version with letters", user: standard, method: http.MethodPost, path: "/v1a/libpod/containers/create"},
		{name: "standard user cannot reach the API under a version with a dash", user: standard, method: http.MethodPost, path: "/v5-dev/libpod/containers/create"},
		{name: "admin creates a container through the agent v1 prefix", user: admin, method: http.MethodPost, path: "/v1/libpod/containers/create", wantForwarded: true},
		{name: "standard user still reaches the Docker-compatible API", user: standard, method: http.MethodGet, path: "/v5.0.0/info", wantForwarded: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var forwarded atomic.Bool
			podman := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwarded.Store(true)
				w.WriteHeader(http.StatusOK)
			}))
			defer podman.Close()

			transport := &Transport{
				endpoint:         endpoint,
				dataStore:        ds,
				signatureService: sigtest.NewSignatureService(t),
				HTTPTransport:    &http.Transport{},
			}

			request := httptest.NewRequest(test.method, podman.URL+test.path, nil)
			request = request.WithContext(security.StoreTokenData(request, &portainer.TokenData{
				ID:       test.user.ID,
				Username: test.user.Username,
				Role:     test.user.Role,
			}))

			resp, err := transport.proxyDockerRequest(request, false)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			require.Equal(t, test.wantForwarded, forwarded.Load())
			if !test.wantForwarded {
				require.Equal(t, http.StatusForbidden, resp.StatusCode)
			}
		})
	}
}

func TestTransport_proxyDockerRequest_DockerHubStatusChecksRegistryAccess(t *testing.T) {
	t.Parallel()

	granted := portainer.User{ID: 1, Username: "granted", Role: portainer.StandardUserRole}
	outsider := portainer.User{ID: 2, Username: "outsider", Role: portainer.StandardUserRole}
	endpoint := &portainer.Endpoint{
		ID:   1,
		Type: portainer.AgentOnDockerEnvironment,
		UserAccessPolicies: portainer.UserAccessPolicies{
			granted.ID:  portainer.AccessPolicy{},
			outsider.ID: portainer.AccessPolicy{},
		},
	}
	registry := &portainer.Registry{
		ID:             1,
		Type:           portainer.DockerHubRegistry,
		Authentication: true,
		Username:       "hub-user",
		Password:       "hub-password",
		RegistryAccesses: portainer.RegistryAccesses{
			endpoint.ID: portainer.RegistryAccessPolicies{
				UserAccessPolicies: portainer.UserAccessPolicies{granted.ID: portainer.AccessPolicy{}},
			},
		},
	}

	_, ds := datastore.MustNewTestStore(t, false, false)
	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&granted))
		require.NoError(t, tx.User().Create(&outsider))
		require.NoError(t, tx.Endpoint().Create(endpoint))

		return tx.Registry().Create(registry)
	}))

	tests := []struct {
		name          string
		user          portainer.User
		wantForwarded bool
	}{
		{name: "a user granted the registry reaches the agent", user: granted, wantForwarded: true},
		{name: "a user without access to the registry is denied", user: outsider},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var forwarded atomic.Bool
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwarded.Store(true)
				w.WriteHeader(http.StatusOK)
			}))
			defer agent.Close()

			transport := &Transport{
				endpoint:         endpoint,
				dataStore:        ds,
				signatureService: sigtest.NewSignatureService(t),
				HTTPTransport:    &http.Transport{},
			}

			request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("%s/v2/dockerhub/%d", agent.URL, registry.ID), nil)
			request = request.WithContext(security.StoreTokenData(request, &portainer.TokenData{
				ID:       test.user.ID,
				Username: test.user.Username,
				Role:     test.user.Role,
			}))

			resp, err := transport.proxyDockerRequest(request, false)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			require.Equal(t, test.wantForwarded, forwarded.Load())
			if !test.wantForwarded {
				require.Equal(t, http.StatusForbidden, resp.StatusCode)
			}
		})
	}
}

// The Docker stub echoes the exec body it receives, so a passing request also proves
// the decorator restored the body it read before proxying.
func TestTransport_proxyContainerRequest_exec(t *testing.T) {
	t.Parallel()

	const (
		containerID      = "1111"
		dockerAPIVersion = "1.51"
	)

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std1 := portainer.User{ID: 2, Username: "std1", Role: portainer.StandardUserRole}
	std2 := portainer.User{ID: 3, Username: "std2", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		require.NoError(t, tx.User().Create(&admin))
		require.NoError(t, tx.User().Create(&std1))
		require.NoError(t, tx.User().Create(&std2))
		require.NoError(t, tx.Endpoint().Create(&portainer.Endpoint{
			ID: 1, Name: "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std1.ID: portainer.AccessPolicy{RoleID: 1}},
		}))
		require.NoError(t, tx.ResourceControl().Create(authorization.NewPrivateResourceControl(containerID, portainer.ContainerResourceControl, std1.ID)))

		return nil
	}))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v"+dockerAPIVersion+"/containers/"+containerID+"/exec" {
			http.NotFound(w, r)
			return
		}

		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusOK)
			return
		}

		w.WriteHeader(http.StatusCreated)
		_, _ = io.Copy(w, r.Body)
	}))
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	test := func(method, body string, token portainer.TokenData) (*http.Response, error) {
		url := "/containers/" + containerID + "/exec"
		req := httptest.NewRequest(method, srv.URL+"/v"+dockerAPIVersion+url, strings.NewReader(body))
		req = req.WithContext(security.StoreTokenData(req, &token))
		return transport.proxyContainerRequest(req, url)
	}

	adminToken := portainer.TokenData{ID: admin.ID, Username: admin.Username, Role: admin.Role}
	std1Token := portainer.TokenData{ID: std1.ID, Username: std1.Username, Role: std1.Role}
	std2Token := portainer.TokenData{ID: std2.ID, Username: std2.Username, Role: std2.Role}

	const (
		plainExec      = `{"Cmd":["sh"]}`
		privilegedExec = `{"Cmd":["sh"],"Privileged":true}`
	)

	// Owner creates a non-privileged exec: proxied with the original body
	r, err := test(http.MethodPost, plainExec, std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, r.StatusCode)
	received, err := io.ReadAll(r.Body)
	require.NoError(t, err)
	require.JSONEq(t, plainExec, string(received))
	require.NoError(t, r.Body.Close())

	// Owner creates a privileged exec while the environment disallows it: denied before reaching Docker
	r, err = test(http.MethodPost, privilegedExec, std1Token)
	require.ErrorIs(t, err, ErrPrivilegedModeForbidden)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// Admin creates a privileged exec: allowed
	r, err = test(http.MethodPost, privilegedExec, adminToken)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// Non-owner creates a non-privileged exec: denied by resource control
	r, err = test(http.MethodPost, plainExec, std2Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// Non-POST requests skip body inspection and keep resource-control checks
	r, err = test(http.MethodGet, "", std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, r.Body.Close())

	// Owner creates a privileged exec once the environment allows it: proxied with the original body
	require.NoError(t, ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		endpoint, err := tx.Endpoint().Endpoint(1)
		if err != nil {
			return err
		}

		endpoint.SecuritySettings.AllowPrivilegedModeForRegularUsers = true

		return tx.Endpoint().UpdateEndpoint(1, endpoint)
	}))

	r, err = test(http.MethodPost, privilegedExec, std1Token)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, r.StatusCode)
	received, err = io.ReadAll(r.Body)
	require.NoError(t, err)
	require.JSONEq(t, privilegedExec, string(received))
	require.NoError(t, r.Body.Close())
}
