package containers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/docker"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/http/middlewares"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/internal/testhelpers"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	gpusContainerID   = "3333333333333333333333333333333333333333333333333333333333333333"
	gpusContainerName = "gpu-target"
	gpusOwnerID       = portainer.UserID(2)
	gpusOtherUserID   = portainer.UserID(3)
)

// fakeGpusDaemon inspects one container, which requests GPUs 0 and 1, by its ID or name. When
// inspectStatus is not 200, every inspect fails with that status.
func fakeGpusDaemon(t *testing.T, inspectStatus int) string {
	t.Helper()

	writeJSON := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		assert.NoError(t, json.NewEncoder(w).Encode(body))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", "1.41")
			w.Header().Set("Ostype", "linux")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/json"):
			if inspectStatus != http.StatusOK {
				writeJSON(w, inspectStatus, map[string]string{"message": "inspect failed"})

				return
			}

			if ref := path.Base(path.Dir(r.URL.Path)); ref != gpusContainerID && ref != gpusContainerName {
				writeJSON(w, http.StatusNotFound, map[string]string{"message": "No such container"})

				return
			}

			writeJSON(w, http.StatusOK, map[string]any{
				"Id":     gpusContainerID,
				"Name":   "/" + gpusContainerName,
				"Config": map[string]any{"Labels": map[string]string{}},
				"HostConfig": map[string]any{
					"DeviceRequests": []map[string]any{{"Driver": "nvidia", "Count": 0, "DeviceIDs": []string{"0", "1"}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	return "tcp://" + strings.TrimPrefix(srv.URL, "http://")
}

// newGpusRouter serves GET /{id}/containers/{containerId}/gpus through the real endpoint
// middleware and handler.containerGpusInspect, as the given standard user. The owner holds a
// private resource control on the container.
func newGpusRouter(t *testing.T, inspectStatus int, userID portainer.UserID) http.Handler {
	t.Helper()

	_, store := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, store.Endpoint().Create(&portainer.Endpoint{ID: 1, Type: portainer.DockerEnvironment, URL: fakeGpusDaemon(t, inspectStatus)}))
	require.NoError(t, store.ResourceControl().Create(authorization.NewPrivateResourceControl(gpusContainerID, portainer.ContainerResourceControl, gpusOwnerID)))

	factory := dockerclient.NewClientFactory(nil, nil)
	handler := NewHandler("/containers", testhelpers.NewTestRequestBouncer(), store, factory, docker.NewContainerService(factory, store))

	asUser := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(security.StoreRestrictedRequestContext(r, &security.RestrictedRequestContext{
				UserID: userID,
				User:   &portainer.User{ID: userID, Role: portainer.StandardUserRole},
			})))
		})
	}

	router := mux.NewRouter()
	router.Handle("/{id}/containers/{containerId}/gpus",
		middlewares.WithEndpoint(store.Endpoint(), "id")(asUser(httperror.LoggerHandler(handler.containerGpusInspect)))).Methods(http.MethodGet)

	return router
}

func serveGpus(router http.Handler, containerRef string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/1/containers/"+containerRef+"/gpus", nil))

	return rr
}

func TestContainerGpusInspect_Owner_ByName(t *testing.T) {
	t.Parallel()

	rr := serveGpus(newGpusRouter(t, http.StatusOK, gpusOwnerID), gpusContainerName)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.JSONEq(t, `{"gpus":"id:0,1"}`, rr.Body.String())
}

func TestContainerGpusInspect_NonOwner_Forbidden(t *testing.T) {
	t.Parallel()

	rr := serveGpus(newGpusRouter(t, http.StatusOK, gpusOtherUserID), gpusContainerID)
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	require.NotContains(t, rr.Body.String(), "gpus")
}

func TestContainerGpusInspect_InspectStatus(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		containerRef  string
		inspectStatus int
		want          int
	}{
		{name: "unknown container is 404", containerRef: "unknown", inspectStatus: http.StatusOK, want: http.StatusNotFound},
		{name: "daemon error is 500", containerRef: gpusContainerID, inspectStatus: http.StatusInternalServerError, want: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rr := serveGpus(newGpusRouter(t, tc.inspectStatus, gpusOwnerID), tc.containerRef)
			require.Equal(t, tc.want, rr.Code, rr.Body.String())
		})
	}
}
