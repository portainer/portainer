package endpointproxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/apikey"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/proxy"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/jwt"

	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A kubeconfig token issued before tokens carried an environment claim passes the
// access check for every environment, so only the environment type keeps it off
// the Docker and Azure APIs
func TestProxyKubernetesAPI_KubeconfigTokenWithoutAnEnvironmentClaim(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, true)

	jwtService, err := jwt.NewService("1h", store)
	require.NoError(t, err)

	admin := &portainer.User{ID: 1, Role: portainer.AdministratorRole}
	require.NoError(t, store.User().Create(admin))

	h := NewHandler(security.NewRequestBouncer(t.Context(), store, jwtService, apikey.NewAPIKeyService(nil, nil)))
	h.DataStore = store
	h.ProxyManager = proxy.NewManager(nil)

	token := unscopedKubeconfigToken(t, store, admin)

	serve := func(t *testing.T, environmentType portainer.EndpointType) *httptest.ResponseRecorder {
		t.Helper()

		endpoint := &portainer.Endpoint{ID: portainer.EndpointID(environmentType), Type: environmentType}
		require.NoError(t, store.Endpoint().Create(endpoint))

		r := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/%d/kubernetes/version", endpoint.ID), nil)
		r.Header.Set("Authorization", "Bearer "+token)
		rw := httptest.NewRecorder()

		h.ServeHTTP(rw, r)

		return rw
	}

	t.Run("refused on a Docker environment", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, serve(t, portainer.DockerEnvironment).Code)
	})

	t.Run("refused on an Azure environment", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, serve(t, portainer.AzureEnvironment).Code)
	})

	t.Run("accepted on a Kubernetes environment", func(t *testing.T) {
		// The test handler has no proxy factory, so an accepted request stops at creating the proxy
		assert.Contains(t, serve(t, portainer.KubernetesLocalEnvironment).Body.String(), "Unable to create proxy")
	})
}

// unscopedKubeconfigToken forges a kubeconfig token carrying no environment claim,
// a shape the JWT service no longer mints
func unscopedKubeconfigToken(t *testing.T, store *datastore.Store, user *portainer.User) string {
	t.Helper()

	settings, err := store.Settings().Settings()
	require.NoError(t, err)

	token := gojwt.NewWithClaims(gojwt.SigningMethodHS256, gojwt.MapClaims{
		"id":    user.ID,
		"role":  user.Role,
		"scope": portainer.KubeconfigTokenScope,
		"jti":   "unscoped-kubeconfig",
		"iat":   time.Now().Unix(),
	})

	signed, err := token.SignedString(settings.OAuthSettings.KubeSecretKey)
	require.NoError(t, err)

	return signed
}
