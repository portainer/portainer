package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/logs"
	"github.com/portainer/portainer/pkg/endpoints"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	dockerclient "github.com/docker/docker/client"
)

const (
	defaultTunnelName = "portainer"
	// fixed name of the connector container, so the UI always knows where to find it
	defaultConnectorName = "cloudflared-portainer"
	connectorImage       = "cloudflare/cloudflared:latest"
	connectorNetwork     = "cloudflared-net"
	connectorLabel       = "io.portainer.cloudflare.connector"
)

var errConnectorExists = errors.New("connector container already exists")

type connectorStartPayload struct {
	// Docker environment where the cloudflared container is started
	EndpointID portainer.EndpointID
	// Remove and recreate the container if it already exists
	Replace bool
}

func (p *connectorStartPayload) Validate(r *http.Request) error {
	if p.EndpointID == 0 {
		return errors.New("EndpointID is required")
	}

	return nil
}

type connectorStartResponse struct {
	ContainerName string
	ContainerID   string
	Network       string
}

// @id CloudflareConnectorStart
// @summary Start the cloudflared connector on a Docker environment
// @description Pulls cloudflare/cloudflared, creates the cloudflared-net network if needed and starts the
// @description connector with the tunnel token. The token never leaves the Portainer server.
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param body body connectorStartPayload true "Target environment"
// @success 200 {object} connectorStartResponse "Success"
// @failure 400 "Invalid request"
// @failure 409 "A container with the connector name already exists"
// @failure 500 "Server error"
// @router /cloudflare/connector [post]
func (h *Handler) connectorStart(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	var payload connectorStartPayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return httperror.BadRequest("Invalid request payload", err)
	}

	settings, cf, herr := h.configuredClient()
	if herr != nil {
		return herr
	}

	endpoint, err := h.dataStore.Endpoint().Endpoint(payload.EndpointID)
	if err != nil {
		return httperror.NotFound("Unable to find the environment", err)
	}

	if !endpoints.IsDockerEndpoint(endpoint) {
		return httperror.BadRequest("The connector can only be started on a Docker environment", errors.New("not a docker environment"))
	}

	ctx := r.Context()

	token, err := cf.GetTunnelToken(ctx, settings.AccountID, settings.TunnelID)
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the tunnel token", err)
	}

	cli, err := h.dockerClientFactory.CreateClient(endpoint, "", nil)
	if err != nil {
		return httperror.InternalServerError("Unable to connect to the Docker environment", err)
	}
	defer logs.CloseAndLogErr(cli)

	name := defaultConnectorName

	if _, err := cli.ContainerInspect(ctx, name); err == nil {
		if !payload.Replace {
			return httperror.Conflict(fmt.Sprintf("A container named %s already exists", name), errConnectorExists)
		}

		if err := cli.ContainerRemove(ctx, name, container.RemoveOptions{Force: true}); err != nil {
			return httperror.InternalServerError("Unable to remove the existing connector container", err)
		}
	} else if !cerrdefs.IsNotFound(err) {
		return httperror.InternalServerError("Unable to inspect the connector container", err)
	}

	if err := ensureNetwork(ctx, cli, connectorNetwork); err != nil {
		return httperror.InternalServerError("Unable to create the connector network", err)
	}

	reader, err := cli.ImagePull(ctx, connectorImage, image.PullOptions{})
	if err != nil {
		return httperror.InternalServerError("Unable to pull the cloudflared image", err)
	}
	_, _ = io.Copy(io.Discard, reader)
	logs.CloseAndLogErr(reader)

	created, err := cli.ContainerCreate(ctx,
		&container.Config{
			Image: connectorImage,
			Cmd:   []string{"tunnel", "--no-autoupdate", "run"},
			// passed as an environment variable so it does not show up in the process list
			Env:    []string{"TUNNEL_TOKEN=" + token},
			Labels: map[string]string{connectorLabel: settings.TunnelID},
		},
		&container.HostConfig{
			NetworkMode:   container.NetworkMode(connectorNetwork),
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		},
		nil, nil, name)
	if err != nil {
		return httperror.InternalServerError("Unable to create the connector container", err)
	}

	if err := cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return httperror.InternalServerError("Unable to start the connector container", err)
	}

	return response.JSON(w, connectorStartResponse{
		ContainerName: name,
		ContainerID:   created.ID,
		Network:       connectorNetwork,
	})
}

func ensureNetwork(ctx context.Context, cli *dockerclient.Client, name string) error {
	_, err := cli.NetworkInspect(ctx, name, network.InspectOptions{})
	if err == nil {
		return nil
	}

	if !cerrdefs.IsNotFound(err) {
		return err
	}

	_, err = cli.NetworkCreate(ctx, name, network.CreateOptions{Driver: "bridge"})

	return err
}

type tunnelStatusResponse struct {
	ID   string
	Name string
	// inactive (never connected), healthy, degraded or down
	Status string
	// Number of active connections to the Cloudflare edge
	Connections int
}

// @id CloudflareTunnelStatus
// @summary Inspect the status of the configured tunnel
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @produce json
// @success 200 {object} tunnelStatusResponse "Success"
// @failure 400 "Integration not configured"
// @failure 500 "Server error"
// @router /cloudflare/tunnel [get]
func (h *Handler) tunnelStatus(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	settings, cf, herr := h.configuredClient()
	if herr != nil {
		return herr
	}

	tunnel, err := cf.GetTunnel(r.Context(), settings.AccountID, settings.TunnelID)
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the tunnel", err)
	}

	return response.JSON(w, tunnelStatusResponse{
		ID:          tunnel.ID,
		Name:        tunnel.Name,
		Status:      tunnel.Status,
		Connections: len(tunnel.Connections),
	})
}
