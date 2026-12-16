package teams

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"
)

type teamUpdatePayload struct {
	// Name
	Name string `example:"developers"`
}

func (payload *teamUpdatePayload) Validate(r *http.Request) error {
	return nil
}

// @id TeamUpdate
// @summary Update a team
// @description Update a team.
// @description **Access policy**: administrator
// @tags teams
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param id path int true "Team identifier"
// @param body body teamUpdatePayload true "Team details"
// @success 200 {object} portainer.Team "Success"
// @failure 400 "Invalid request"
// @failure 403 "Permission denied"
// @failure 404 "Team not found"
// @failure 409 "A team with the same name already exists"
// @failure 500 "Server error"
// @router /teams/{id} [put]
func (handler *Handler) teamUpdate(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	teamID, err := request.RetrieveNumericRouteVariableValue(r, "id")
	if err != nil {
		return httperror.BadRequest("Invalid team identifier route variable", err)
	}

	var payload teamUpdatePayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return httperror.BadRequest("Invalid request payload", err)
	}

	var team *portainer.Team
	err = handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		team, err = updateTeam(tx, portainer.TeamID(teamID), payload)
		return err
	})

	return response.TxResponse(w, team, err)
}

func updateTeam(tx dataservices.DataStoreTx, teamID portainer.TeamID, payload teamUpdatePayload) (*portainer.Team, error) {
	team, err := tx.Team().Read(teamID)
	if tx.IsErrObjectNotFound(err) {
		return nil, httperror.NotFound("Unable to find a team with the specified identifier inside the database", err)
	} else if err != nil {
		return nil, httperror.InternalServerError("Unable to find a team with the specified identifier inside the database", err)
	}

	if payload.Name != "" && payload.Name != team.Name {
		taken, err := isTeamNameTaken(tx, payload.Name, team.ID)
		if err != nil {
			return nil, httperror.InternalServerError("Unable to retrieve teams from the database", err)
		}
		if taken {
			return nil, httperror.Conflict("A team with the same name already exists", errors.New("Team already exists"))
		}
	}

	if payload.Name != "" {
		team.Name = payload.Name
	}

	if err := tx.Team().Update(team.ID, team); err != nil {
		return nil, httperror.NotFound("Unable to persist team changes inside the database", err)
	}

	return team, nil
}

func isTeamNameTaken(tx dataservices.DataStoreTx, name string, teamID portainer.TeamID) (bool, error) {
	teams, err := tx.Team().ReadAll()
	if err != nil {
		return false, err
	}

	return slices.ContainsFunc(teams, func(t portainer.Team) bool {
		return t.ID != teamID && strings.EqualFold(t.Name, name)
	}), nil
}
