package websocket

import (
	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/pkg/agentidentity"
)

type webSocketRequestParams struct {
	ID       string
	nodeName string
	endpoint *portainer.Endpoint
	// identity is who a Kubernetes agent acts as. Docker requests have none.
	identity *agentidentity.Identity
}
