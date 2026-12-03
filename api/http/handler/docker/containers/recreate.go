package containers

import (
	"context"
	"errors"
	"net/http"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/docker/consts"
	"github.com/portainer/portainer/api/docker/images"
	"github.com/portainer/portainer/api/http/middlewares"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/logs"
	"github.com/portainer/portainer/api/uac"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"

	cerrdefs "github.com/containerd/errdefs"
	dockercontainer "github.com/docker/docker/api/types/container"
	"github.com/rs/zerolog/log"
)

type RecreatePayload struct {
	// PullImage if true will pull the image
	PullImage bool `json:"PullImage"`
}

func (r RecreatePayload) Validate(request *http.Request) error {
	return nil
}

// @id dockerContainerRecreate
// @summary Recreate a container
// @description Recreates the container, optionally pulling its image first, and moves its resource control and webhook to the new container.
// @description **Access policy**: authenticated user with access to the environment and to the container through its resource control
// @tags docker
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param environmentId path int true "Environment identifier"
// @param containerId path string true "Container identifier (full ID, short ID or name)"
// @param body body RecreatePayload false "Recreate options"
// @success 200 "Success"
// @failure 400 "Invalid request"
// @failure 403 "Permission denied to recreate the container"
// @failure 404 "Environment or container not found"
// @failure 500 "Server error"
// @router /docker/{environmentId}/containers/{containerId}/recreate [post]
func (handler *Handler) recreate(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	containerRef, err := request.RetrieveRouteVariableValue(r, "containerId")
	if err != nil {
		return httperror.BadRequest("Invalid containerId", err)
	}

	var payload RecreatePayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return httperror.BadRequest("Invalid request payload", err)
	}

	endpoint, err := middlewares.FetchEndpoint(r)
	if err != nil {
		return httperror.NotFound("Unable to find an environment on request context", err)
	}

	if err := handler.bouncer.AuthorizedEndpointOperation(r, endpoint); err != nil {
		return httperror.Forbidden("Permission denied to recreate the container", err)
	}

	agentTargetHeader := r.Header.Get(portainer.PortainerAgentTargetHeader)

	containerID, accessErr := handler.authorizeContainerRecreate(r, endpoint, containerRef, agentTargetHeader)
	if accessErr != nil {
		return accessErr
	}

	newContainer, err := handler.containerService.Recreate(context.TODO(), endpoint, containerID, payload.PullImage, "", agentTargetHeader)
	if err != nil {
		return httperror.InternalServerError("Error recreating container", err)
	}

	handler.updateWebhook(containerID, newContainer.ID)
	handler.createResourceControl(containerID, newContainer.ID)

	go func() {
		images.EvictImageStatus(containerID)
		images.EvictImageStatus(newContainer.Config.Labels[consts.ComposeStackNameLabel])
		images.EvictImageStatus(newContainer.Config.Labels[consts.SwarmServiceIDLabel])
	}()

	return response.JSON(w, newContainer)
}

// authorizeContainerRecreate resolves the container reference (full ID, short ID or name) to the
// container's full ID and checks that the caller may act on it through its resource control, the
// way the Docker proxy does for every other container operation. The resolved ID is returned so
// the recreate, resource-control and webhook steps all target the same container.
func (handler *Handler) authorizeContainerRecreate(r *http.Request, endpoint *portainer.Endpoint, containerRef string, agentTargetHeader string) (string, *httperror.HandlerError) {
	securityContext, err := security.RetrieveRestrictedRequestContext(r)
	if err != nil {
		return "", httperror.InternalServerError("Unable to retrieve user details from request context", err)
	}

	cli, err := handler.dockerClientFactory.CreateClient(endpoint, agentTargetHeader, nil)
	if err != nil {
		return "", httperror.InternalServerError("Unable to connect to the Docker daemon", err)
	}
	defer logs.CloseAndLogErr(cli)

	inspect, err := cli.ContainerInspect(r.Context(), containerRef)
	if cerrdefs.IsNotFound(err) {
		return "", httperror.NotFound("Unable to find the container", err)
	} else if err != nil {
		return "", httperror.InternalServerError("Unable to inspect the container", err)
	}

	var labels map[string]string
	if inspect.Config != nil {
		labels = inspect.Config.Labels
	}

	if err := handler.dataStore.ViewTx(func(tx dataservices.DataStoreTx) error {
		allowed, err := containerRecreateAccessAllowed(tx, endpoint.ID, securityContext, inspect.ID, labels)
		if err != nil {
			return err
		}

		if !allowed {
			return httperror.Forbidden("Permission denied to recreate the container", errors.New("user is not authorized to access this container"))
		}

		return nil
	}); err != nil {
		return "", response.TxErrorResponse(err)
	}

	return inspect.ID, nil
}

func containerRecreateAccessAllowed(tx dataservices.DataStoreTx, endpointID portainer.EndpointID, securityContext *security.RestrictedRequestContext, containerID string, labels map[string]string) (bool, error) {
	target := []dockercontainer.Summary{{ID: containerID, Labels: labels}}

	allowed, err := uac.FilterByResourceControl(target, securityContext.User, securityContext.UserMemberships, uac.ContainerResourceControlGetter(tx, endpointID))
	if err != nil {
		return false, err
	}

	return len(allowed) > 0, nil
}

func (handler *Handler) createResourceControl(oldContainerId string, newContainerId string) {
	resourceControls, err := handler.dataStore.ResourceControl().ReadAll()
	if err != nil {
		log.Error().Err(err).Msg("Exporting Resource Controls")

		return
	}

	resourceControl := authorization.GetResourceControlByResourceIDAndType(oldContainerId, portainer.ContainerResourceControl, resourceControls)
	if resourceControl == nil {
		return
	}

	resourceControl.ResourceID = newContainerId
	if err := handler.dataStore.ResourceControl().Create(resourceControl); err != nil {
		log.Error().Err(err).Str("containerId", newContainerId).Msg("Failed to create new resource control for container")
	}
}

func (handler *Handler) updateWebhook(oldContainerId string, newContainerId string) {
	webhook, err := handler.dataStore.Webhook().WebhookByResourceID(oldContainerId)
	if err != nil {
		log.Error().Err(err).Str("containerId", oldContainerId).Msg("cannot find webhook by containerId")

		return
	}

	webhook.ResourceID = newContainerId
	if err := handler.dataStore.Webhook().Update(webhook.ID, webhook); err != nil {
		log.Error().Err(err).Int("webhookId", int(webhook.ID)).Msg("cannot update webhook")
	}
}
