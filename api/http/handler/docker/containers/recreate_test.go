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
	"github.com/stretchr/testify/require"
)

const (
	recreateOldContainerID = "1111111111111111111111111111111111111111111111111111111111111111"
	recreateNewContainerID = "2222222222222222222222222222222222222222222222222222222222222222"
	recreateContainerName  = "target"
	recreateOwnerID        = portainer.UserID(2)
	recreateOtherUserID    = portainer.UserID(3)
)

// fakeRecreateDaemon answers the Docker calls a recreate makes for a container with no
// networks: inspect (old and new container), stop, rename, create, start and remove. When
// inspectStatus is not 200, every inspect fails with that status. Stop, rename and remove by
// container name fail, so a recreate must act on the resolved container ID.
func fakeRecreateDaemon(t *testing.T, inspectStatus int) string {
	t.Helper()

	container := func(id string) map[string]any {
		return map[string]any{
			"Id":              id,
			"Name":            "/" + recreateContainerName,
			"Config":          map[string]any{"Image": "nginx:latest", "Labels": map[string]string{}},
			"NetworkSettings": map[string]any{"Networks": map[string]any{}},
			"State":           map[string]any{"Running": true},
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", "1.41")
			w.Header().Set("Ostype", "linux")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/json"):
			if inspectStatus != http.StatusOK {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(inspectStatus)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "inspect failed"})

				return
			}

			id := recreateOldContainerID
			if path.Base(strings.TrimSuffix(r.URL.Path, "/json")) == recreateNewContainerID {
				id = recreateNewContainerID
			}

			_ = json.NewEncoder(w).Encode(container(id))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/create"):
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"Id": recreateNewContainerID, "Warnings": []string{}})
		case (r.Method == http.MethodPost || r.Method == http.MethodDelete) && strings.Contains(r.URL.Path, "/"+recreateContainerName+"/"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost, r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	return "tcp://" + strings.TrimPrefix(srv.URL, "http://")
}

// newRecreateRouter serves POST /{id}/containers/{containerId}/recreate through the real
// endpoint middleware and handler.recreate, as the given user. The owner holds a private
// resource control and a webhook on the old container.
func newRecreateRouter(t *testing.T, inspectStatus int, userID portainer.UserID) (http.Handler, *datastore.Store) {
	t.Helper()

	_, store := datastore.MustNewTestStore(t, true, false)

	require.NoError(t, store.Endpoint().Create(&portainer.Endpoint{ID: 1, Type: portainer.DockerEnvironment, URL: fakeRecreateDaemon(t, inspectStatus)}))
	require.NoError(t, store.ResourceControl().Create(authorization.NewPrivateResourceControl(recreateOldContainerID, portainer.ContainerResourceControl, recreateOwnerID)))
	require.NoError(t, store.Webhook().Create(&portainer.Webhook{ID: 1, Token: "token", ResourceID: recreateOldContainerID, EndpointID: 1}))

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
	router.Handle("/{id}/containers/{containerId}/recreate",
		middlewares.WithEndpoint(store.Endpoint(), "id")(asUser(httperror.LoggerHandler(handler.recreate)))).Methods(http.MethodPost)

	return router, store
}

func serveRecreate(router http.Handler, containerRef, body string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/1/containers/"+containerRef+"/recreate", strings.NewReader(body)))

	return rr
}

// TestRecreate_Owner_ByName_MovesResourceControlAndWebhook covers the full success path:
// the owner recreates by name, and the resource control and webhook follow the new container.
func TestRecreate_Owner_ByName_MovesResourceControlAndWebhook(t *testing.T) {
	t.Parallel()

	router, store := newRecreateRouter(t, http.StatusOK, recreateOwnerID)

	rr := serveRecreate(router, recreateContainerName, `{"PullImage": false}`)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	rc, err := store.ResourceControl().ResourceControlByResourceIDAndType(recreateNewContainerID, portainer.ContainerResourceControl)
	require.NoError(t, err)
	require.NotNil(t, rc)
	require.True(t, authorization.UserCanAccessResource(recreateOwnerID, nil, rc))

	webhook, err := store.Webhook().WebhookByResourceID(recreateNewContainerID)
	require.NoError(t, err)
	require.Equal(t, portainer.WebhookID(1), webhook.ID)
}

func TestRecreate_NonOwner_Forbidden(t *testing.T) {
	t.Parallel()

	router, store := newRecreateRouter(t, http.StatusOK, recreateOtherUserID)

	rr := serveRecreate(router, recreateOldContainerID, `{}`)
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())

	webhook, err := store.Webhook().WebhookByResourceID(recreateOldContainerID)
	require.NoError(t, err)
	require.Equal(t, portainer.WebhookID(1), webhook.ID)
}

func TestRecreate_InspectStatus(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		inspectStatus int
		want          int
	}{
		{name: "missing container is 404", inspectStatus: http.StatusNotFound, want: http.StatusNotFound},
		{name: "daemon error is 500", inspectStatus: http.StatusInternalServerError, want: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			router, _ := newRecreateRouter(t, tc.inspectStatus, recreateOwnerID)

			rr := serveRecreate(router, recreateOldContainerID, `{}`)
			require.Equal(t, tc.want, rr.Code, rr.Body.String())
		})
	}
}

func TestRecreate_InvalidPayload(t *testing.T) {
	t.Parallel()

	router, _ := newRecreateRouter(t, http.StatusOK, recreateOwnerID)

	rr := serveRecreate(router, recreateOldContainerID, `not json`)
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
}
