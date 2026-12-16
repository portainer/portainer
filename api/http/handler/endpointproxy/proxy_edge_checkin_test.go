package endpointproxy

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/internal/testhelpers"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func TestProxyRequests_RefuseEdgeEnvironmentsThatNeverCheckedIn(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, false)
	h := NewHandler(testhelpers.NewTestRequestBouncer())
	h.DataStore = store

	f := func(endpointID portainer.EndpointID, endpointType portainer.EndpointType, proxy func(http.ResponseWriter, *http.Request) *httperror.HandlerError) {
		t.Helper()

		// The environment is trusted and has an Edge ID, but its agent never checked in
		endpoint := &portainer.Endpoint{ID: endpointID, Type: endpointType, EdgeID: "edge-id", UserTrusted: true}
		err := store.Endpoint().Create(endpoint)
		require.NoError(t, err)

		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r = mux.SetURLVars(r, map[string]string{"id": strconv.Itoa(int(endpoint.ID))})

		herr := proxy(httptest.NewRecorder(), r)
		require.NotNil(t, herr)
		require.Equal(t, http.StatusInternalServerError, herr.StatusCode)
		require.Equal(t, "No Edge agent registered with the environment", herr.Message)
	}

	// Docker API proxy
	f(1, portainer.EdgeAgentOnDockerEnvironment, h.proxyRequestsToDockerAPI)

	// Kubernetes API proxy
	f(2, portainer.EdgeAgentOnKubernetesEnvironment, h.proxyRequestsToKubernetesAPI)
}
