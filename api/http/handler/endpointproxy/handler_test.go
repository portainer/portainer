package endpointproxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The session check runs on every route, before the environment is looked up
func TestProxyRoutes_RefuseKubernetesWorkloadAccessWithTheSessionCookie(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, false)
	h := NewHandler(testhelpers.NewTestRequestBouncer())
	h.DataStore = store

	tests := []struct {
		path      string
		webSocket bool
		want      int
	}{
		{path: "/1/kubernetes/api/v1/namespaces/default/services/http:web:80/proxy/", want: http.StatusForbidden},
		{path: "/1/agent/kubernetes/api/v1/namespaces/default/pods/web-0/proxy/", want: http.StatusForbidden},
		{path: "/1/docker/api/v1/namespaces/default/pods/web-0/exec", want: http.StatusForbidden},
		{path: "/1/agent/docker/api/v1/nodes/node-1/proxy/", want: http.StatusForbidden},
		{path: "/1/azure/api/v1/namespaces/default/services/web/proxy/", want: http.StatusForbidden},
		{path: "/1/kubernetesapi/v1/namespaces/default/services/web/proxy/agent/", want: http.StatusForbidden},
		{path: "/1/dockerapi/v1/namespaces/default/services/web/proxy/agent/", want: http.StatusForbidden},
		{path: "/1/agent/kubernetes/websocket/pod?podName=web-0&command=sh", webSocket: true, want: http.StatusForbidden},
		{path: "/1/kubernetes/api/v1/namespaces", want: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tt.path, nil)
			r.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "session"})
			if tt.webSocket {
				r.Header.Set("Connection", "Upgrade")
				r.Header.Set("Upgrade", "websocket")
			}
			rw := httptest.NewRecorder()

			h.ServeHTTP(rw, r)

			assert.Equal(t, tt.want, rw.Code)
		})
	}
}

// routeTaggingBouncer answers every request with the name of the access policy
// guarding the route, without reaching the proxy handler behind it.
type routeTaggingBouncer struct {
	security.BouncerService
}

func tagWith(tag string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(tag))
	})
}

func (routeTaggingBouncer) AuthenticatedAccess(http.Handler) http.Handler {
	return tagWith("session")
}

func (routeTaggingBouncer) AuthenticatedAccessAllowingKubeconfig(http.Handler) http.Handler {
	return tagWith("kubernetes-proxy")
}

func TestProxyRoutes_OnlyKubernetesAcceptsAKubeconfigToken(t *testing.T) {
	t.Parallel()

	h := NewHandler(routeTaggingBouncer{})

	tests := []struct {
		path string
		want string
	}{
		{path: "/1/kubernetes/api/v1/namespaces", want: "kubernetes-proxy"},
		{path: "/1/docker/containers/json", want: "session"},
		{path: "/1/azure/subscriptions", want: "session"},
		{path: "/1/agent/kubernetes/v2/browse", want: "session"},
		{path: "/1/agent/docker/containers/json", want: "session"},
		{path: "/1/agent/host/docker-storage", want: "session"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rw := httptest.NewRecorder()

			h.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, tt.path, nil))

			assert.Equal(t, tt.want, rw.Body.String())
		})
	}
}

func TestProxyRoutes_RefuseEnvironmentsOfAnotherType(t *testing.T) {
	t.Parallel()

	dockerTypes := []portainer.EndpointType{portainer.DockerEnvironment, portainer.AgentOnDockerEnvironment, portainer.EdgeAgentOnDockerEnvironment}
	kubernetesTypes := []portainer.EndpointType{portainer.KubernetesLocalEnvironment, portainer.AgentOnKubernetesEnvironment, portainer.EdgeAgentOnKubernetesEnvironment}
	azureTypes := []portainer.EndpointType{portainer.AzureEnvironment}
	allTypes := slices.Concat(dockerTypes, kubernetesTypes, azureTypes)

	// One environment per type, each stored under its type as its ID
	h, store := setupProxyHandler(t, testhelpers.NewTestRequestBouncer())
	for _, environmentType := range allTypes {
		require.NoError(t, store.Endpoint().Create(&portainer.Endpoint{
			ID:              portainer.EndpointID(environmentType),
			Type:            environmentType,
			EdgeID:          "edge-id",
			LastCheckInDate: 1,
		}))
	}

	routes := []struct {
		path    string
		accepts []portainer.EndpointType
	}{
		{path: "/docker/version", accepts: dockerTypes},
		{path: "/agent/docker/version", accepts: dockerTypes},
		{path: "/kubernetes/version", accepts: kubernetesTypes},
		{path: "/agent/kubernetes/version", accepts: kubernetesTypes},
		{path: "/azure/subscriptions", accepts: azureTypes},
	}

	for _, route := range routes {
		for _, environmentType := range allTypes {
			t.Run(fmt.Sprintf("%s on type %d", route.path, environmentType), func(t *testing.T) {
				rw := httptest.NewRecorder()

				h.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/%d%s", environmentType, route.path), nil))

				if !slices.Contains(route.accepts, environmentType) {
					assert.Equal(t, http.StatusBadRequest, rw.Code)
					return
				}

				// The test handler has no proxy factory, so an accepted request stops at creating the proxy
				assert.Contains(t, rw.Body.String(), "Unable to create proxy")
			})
		}
	}
}

// A caller without access to an environment learns nothing about its type
func TestProxyRoutes_RefuseEnvironmentsWithoutAccessBeforeCheckingTheirType(t *testing.T) {
	t.Parallel()

	h, store := setupProxyHandler(t, denyBouncer{BouncerService: testhelpers.NewTestRequestBouncer()})
	require.NoError(t, store.Endpoint().Create(&portainer.Endpoint{ID: 1, Type: portainer.DockerEnvironment}))
	require.NoError(t, store.Endpoint().Create(&portainer.Endpoint{ID: 2, Type: portainer.KubernetesLocalEnvironment}))

	for _, path := range []string{"/1/kubernetes/version", "/1/azure/subscriptions", "/2/docker/version"} {
		t.Run(path, func(t *testing.T) {
			rw := httptest.NewRecorder()

			h.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, path, nil))

			assert.Equal(t, http.StatusForbidden, rw.Code)
		})
	}
}
