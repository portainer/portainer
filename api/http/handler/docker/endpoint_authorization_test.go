package docker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/apikey"
	"github.com/portainer/portainer/api/datastore"
	dockerdomain "github.com/portainer/portainer/api/docker"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/portainer/portainer/api/jwt"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unreachableDockerURL points the test environment at a port that refuses connections, so an
// authorized caller fails fast when the handler builds a docker client rather than blocking on a
// real daemon. The authorization middleware runs before this, which is what these tests assert.
const unreachableDockerURL = "tcp://127.0.0.1:1"

func newDashboardAuthTestHandler(t *testing.T) (*Handler, *jwt.Service, *datastore.Store) {
	t.Helper()
	fips.InitFIPS(false)

	_, store := datastore.MustNewTestStore(t, true, true)

	require.NoError(t, store.Endpoint().Create(&portainer.Endpoint{
		ID: 1, Name: "docker-env", Type: portainer.DockerEnvironment, URL: unreachableDockerURL,
	}))

	jwtService, err := jwt.NewService("1h", store)
	require.NoError(t, err)

	bouncer := security.NewRequestBouncer(t.Context(), store, jwtService, apikey.NewAPIKeyService(nil, nil))

	factory := dockerclient.NewClientFactory(nil, nil)
	authorizationService := authorization.NewService(store)
	containerService := dockerdomain.NewContainerService(factory, store)

	handler := NewHandler(bouncer, authorizationService, store, factory, containerService)

	return handler, jwtService, store
}

func dashboardRequest(t *testing.T, handler *Handler, jwtService *jwt.Service, user *portainer.User) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/docker/1/dashboard", nil)
	tk, _, err := jwtService.GenerateToken(&portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role})
	require.NoError(t, err)
	testhelpers.AddTestSecurityCookie(req, tk)

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

// TestEndpointAuthorization_DeniedUser_Returns403 verifies that the docker /dashboard
// route rejects users with no access policy for the target environment (R8S-1057).
func TestEndpointAuthorization_DeniedUser_Returns403(t *testing.T) {
	handler, jwtService, store := newDashboardAuthTestHandler(t)

	noAccessUser := &portainer.User{
		Username:                "no-access",
		Role:                    portainer.StandardUserRole,
		PortainerAuthorizations: authorization.DefaultPortainerAuthorizations(),
	}
	require.NoError(t, store.User().Create(noAccessUser))

	// A standard user with no access policy must be rejected before the dashboard handler
	// builds a docker client for the environment.
	rr := dashboardRequest(t, handler, jwtService, noAccessUser)

	assert.Equal(t, http.StatusForbidden, rr.Code)
}

// TestEndpointAuthorization_AuthorizedUser_NotForbidden verifies that the docker /dashboard
// route lets an authorized caller through the authorization middleware (R8S-1057). The request
// fails later when the handler cannot reach the docker daemon, but it must not be rejected with 403.
func TestEndpointAuthorization_AuthorizedUser_NotForbidden(t *testing.T) {
	handler, jwtService, store := newDashboardAuthTestHandler(t)

	adminUser := &portainer.User{Username: "admin", Role: portainer.AdministratorRole}
	require.NoError(t, store.User().Create(adminUser))

	rr := dashboardRequest(t, handler, jwtService, adminUser)

	assert.NotEqual(t, http.StatusForbidden, rr.Code)
}

// TestContainerRoutes_RouteAuthorization verifies that the recreate and GPUs routes apply the
// container's resource control to standard users, and let administrators through.
func TestContainerRoutes_RouteAuthorization(t *testing.T) {
	for _, route := range []struct {
		method        string
		path          string
		deniedMessage string
		allowedStatus int
		allowedBody   string
	}{
		// The fake daemon cannot complete a recreate, so a caller who passes the access check reaches it and gets a 500.
		{method: http.MethodPost, path: "/docker/1/containers/target/recreate", deniedMessage: "Permission denied to recreate the container", allowedStatus: http.StatusInternalServerError, allowedBody: "Error recreating container"},
		{method: http.MethodGet, path: "/docker/1/containers/target/gpus", deniedMessage: "Permission denied to access the container", allowedStatus: http.StatusOK, allowedBody: `"gpus":"none"`},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			for _, tc := range []struct {
				name          string
				role          portainer.UserRole
				owner         bool
				wantForbidden bool
			}{
				{name: "standard user without resource control is denied", role: portainer.StandardUserRole, wantForbidden: true},
				{name: "owner is allowed", role: portainer.StandardUserRole, owner: true},
				{name: "administrator is allowed", role: portainer.AdministratorRole},
			} {
				t.Run(tc.name, func(t *testing.T) {
					handler, jwtService, store := newDashboardAuthTestHandler(t)

					daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						switch {
						case strings.HasSuffix(r.URL.Path, "/_ping"):
							w.Header().Set("Api-Version", "1.41")
						case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/json"):
							_, _ = w.Write([]byte(`{"Id":"target","Config":{"Labels":{}},"HostConfig":{}}`))
						default:
							w.WriteHeader(http.StatusNotFound)
						}
					}))
					t.Cleanup(daemon.Close)

					user := &portainer.User{Username: "user", Role: tc.role}
					require.NoError(t, store.User().Create(user))

					if tc.owner {
						require.NoError(t, store.ResourceControl().Create(authorization.NewPrivateResourceControl("target", portainer.ContainerResourceControl, user.ID)))
					}

					endpoint, err := store.Endpoint().Endpoint(1)
					require.NoError(t, err)
					endpoint.URL = "tcp://" + strings.TrimPrefix(daemon.URL, "http://")
					endpoint.GroupID = 1
					endpoint.UserAccessPolicies = portainer.UserAccessPolicies{user.ID: portainer.AccessPolicy{}}
					require.NoError(t, store.Endpoint().UpdateEndpoint(1, endpoint))

					req := httptest.NewRequest(route.method, route.path, strings.NewReader("{}"))
					tk, _, err := jwtService.GenerateToken(&portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role})
					require.NoError(t, err)
					testhelpers.AddTestSecurityCookie(req, tk)

					rr := httptest.NewRecorder()
					handler.ServeHTTP(rr, req)

					if tc.wantForbidden {
						assert.Equal(t, http.StatusForbidden, rr.Code)
						assert.Contains(t, rr.Body.String(), route.deniedMessage)
						assert.Contains(t, rr.Body.String(), "not authorized to access this container")

						return
					}

					assert.Equal(t, route.allowedStatus, rr.Code, rr.Body.String())
					assert.Contains(t, rr.Body.String(), route.allowedBody)
				})
			}
		})
	}
}
