package containers

import (
	"errors"
	"net/http"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/logs"
	"github.com/portainer/portainer/api/uac"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/response"

	cerrdefs "github.com/containerd/errdefs"
	dockercontainer "github.com/docker/docker/api/types/container"
)

// inspectAuthorizedContainer resolves the container reference (full ID, short ID or name) and checks
// its resource control. It returns the inspected container so the caller acts on the one authorized.
func (handler *Handler) inspectAuthorizedContainer(r *http.Request, endpoint *portainer.Endpoint, containerRef string, agentTargetHeader string, deniedMessage string) (dockercontainer.InspectResponse, *httperror.HandlerError) {
	securityContext, err := security.RetrieveRestrictedRequestContext(r)
	if err != nil {
		return dockercontainer.InspectResponse{}, httperror.InternalServerError("Unable to retrieve user details from request context", err)
	}

	cli, err := handler.dockerClientFactory.CreateClient(endpoint, agentTargetHeader, nil)
	if err != nil {
		return dockercontainer.InspectResponse{}, httperror.InternalServerError("Unable to connect to the Docker daemon", err)
	}
	defer logs.CloseAndLogErr(cli)

	inspect, err := cli.ContainerInspect(r.Context(), containerRef)
	if cerrdefs.IsNotFound(err) {
		return dockercontainer.InspectResponse{}, httperror.NotFound("Unable to find the container", err)
	} else if err != nil {
		return dockercontainer.InspectResponse{}, httperror.InternalServerError("Unable to inspect the container", err)
	}

	var labels map[string]string
	if inspect.Config != nil {
		labels = inspect.Config.Labels
	}

	if err := handler.dataStore.ViewTx(func(tx dataservices.DataStoreTx) error {
		allowed, err := containerAccessAllowed(tx, endpoint.ID, securityContext, inspect.ID, labels)
		if err != nil {
			return err
		}

		if !allowed {
			return httperror.Forbidden(deniedMessage, errors.New("user is not authorized to access this container"))
		}

		return nil
	}); err != nil {
		return dockercontainer.InspectResponse{}, response.TxErrorResponse(err)
	}

	return inspect, nil
}

func containerAccessAllowed(tx dataservices.DataStoreTx, endpointID portainer.EndpointID, securityContext *security.RestrictedRequestContext, containerID string, labels map[string]string) (bool, error) {
	target := []dockercontainer.Summary{{ID: containerID, Labels: labels}}

	allowed, err := uac.FilterByResourceControl(target, securityContext.User, securityContext.UserMemberships, uac.ContainerResourceControlGetter(tx, endpointID))
	if err != nil {
		return false, err
	}

	return len(allowed) > 0, nil
}
