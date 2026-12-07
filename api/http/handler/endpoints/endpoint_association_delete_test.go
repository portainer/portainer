package endpoints

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func TestEndpointAssociationDelete(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, false)

	handler := NewHandler(testhelpers.NewTestRequestBouncer())
	handler.DataStore = store

	nextID := portainer.EndpointID(1)

	f := func(enforceEdgeID bool, wantEdgeID string) {
		t.Helper()

		settings, err := store.Settings().Settings()
		require.NoError(t, err)

		settings.EnforceEdgeID = enforceEdgeID
		err = store.Settings().UpdateSettings(settings)
		require.NoError(t, err)

		endpoint := &portainer.Endpoint{
			ID:              nextID,
			Name:            "env-" + strconv.Itoa(int(nextID)),
			Type:            portainer.EdgeAgentOnDockerEnvironment,
			EdgeID:          "edge-id",
			LastCheckInDate: 1234,
		}
		nextID++

		err = store.Endpoint().Create(endpoint)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		req = mux.SetURLVars(req, map[string]string{"id": strconv.Itoa(int(endpoint.ID))})

		rec := httptest.NewRecorder()
		hErr := handler.endpointAssociationDelete(rec, req)
		require.Nil(t, hErr)

		stored, err := store.Endpoint().Endpoint(endpoint.ID)
		require.NoError(t, err)
		require.Equal(t, wantEdgeID, stored.EdgeID)
		require.Zero(t, stored.LastCheckInDate)
	}

	// The Edge ID is cleared so the next agent can pair when EnforceEdgeID is off
	f(false, "")

	// The Edge ID is kept when EnforceEdgeID is on, so the environment cannot be re-paired by anyone
	f(true, "edge-id")
}
