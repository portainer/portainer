package teams

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"

	"github.com/stretchr/testify/require"
)

func TestTeamUpdate_Name(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T, names ...string) (*Handler, []*portainer.Team) {
		t.Helper()

		_, store := datastore.MustNewTestStore(t, true, false)

		teams := make([]*portainer.Team, 0, len(names))
		for _, name := range names {
			team := &portainer.Team{Name: name}
			require.NoError(t, store.Team().Create(team))
			teams = append(teams, team)
		}

		return &Handler{DataStore: store}, teams
	}

	renameTeam := func(t *testing.T, h *Handler, teamID portainer.TeamID, name string) int {
		t.Helper()

		body, err := json.Marshal(teamUpdatePayload{Name: name})
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/teams/%d", teamID), bytes.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"id": fmt.Sprintf("%d", teamID)})

		rec := httptest.NewRecorder()
		if handlerErr := h.teamUpdate(rec, req); handlerErr != nil {
			return handlerErr.StatusCode
		}

		return rec.Code
	}

	requireName := func(t *testing.T, h *Handler, teamID portainer.TeamID, name string) {
		t.Helper()

		team, err := h.DataStore.Team().Read(teamID)
		require.NoError(t, err)
		require.Equal(t, name, team.Name)
	}

	t.Run("renaming to another team's name in any case is refused", func(t *testing.T) {
		t.Parallel()
		h, teams := setup(t, "dev", "ops")

		require.Equal(t, http.StatusConflict, renameTeam(t, h, teams[1].ID, "dev"))
		require.Equal(t, http.StatusConflict, renameTeam(t, h, teams[1].ID, "Dev"))
		requireName(t, h, teams[1].ID, "ops")
	})

	t.Run("renaming to a different case of its own name is allowed", func(t *testing.T) {
		t.Parallel()
		h, teams := setup(t, "dev", "ops")

		require.Equal(t, http.StatusOK, renameTeam(t, h, teams[0].ID, "Dev"))
		requireName(t, h, teams[0].ID, "Dev")
	})

	t.Run("renaming to an unused name is allowed", func(t *testing.T) {
		t.Parallel()
		h, teams := setup(t, "dev", "ops")

		require.Equal(t, http.StatusOK, renameTeam(t, h, teams[1].ID, "platform"))
		requireName(t, h, teams[1].ID, "platform")
	})

	t.Run("teams that already share a name keep it and can take a new one", func(t *testing.T) {
		t.Parallel()
		h, teams := setup(t, "qa", "QA")

		require.Equal(t, http.StatusOK, renameTeam(t, h, teams[1].ID, "QA"))
		require.Equal(t, http.StatusConflict, renameTeam(t, h, teams[1].ID, "qa"))
		require.Equal(t, http.StatusOK, renameTeam(t, h, teams[1].ID, "testers"))
		requireName(t, h, teams[0].ID, "qa")
		requireName(t, h, teams[1].ID, "testers")
	})
}

func TestTeamUpdate_RequestErrors(t *testing.T) {
	t.Parallel()
	_, store := datastore.MustNewTestStore(t, true, false)

	team := &portainer.Team{Name: "dev"}
	require.NoError(t, store.Team().Create(team))

	h := &Handler{DataStore: store}

	for _, tc := range []struct {
		name       string
		routeID    string
		body       string
		wantStatus int
	}{
		{name: "non-numeric team identifier", routeID: "dev", body: `{"Name":"ops"}`, wantStatus: http.StatusBadRequest},
		{name: "malformed payload", routeID: fmt.Sprintf("%d", team.ID), body: `{"Name":`, wantStatus: http.StatusBadRequest},
		{name: "unknown team", routeID: "9999", body: `{"Name":"ops"}`, wantStatus: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodPut, "/teams/"+tc.routeID, strings.NewReader(tc.body))
			req = mux.SetURLVars(req, map[string]string{"id": tc.routeID})

			rec := httptest.NewRecorder()
			handlerErr := h.teamUpdate(rec, req)
			status := rec.Code
			if handlerErr != nil {
				status = handlerErr.StatusCode
			}

			require.Equal(t, tc.wantStatus, status)
		})
	}

	unchanged, err := store.Team().Read(team.ID)
	require.NoError(t, err)
	require.Equal(t, "dev", unchanged.Name)
}
