package kubernetes

import (
	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/snapshot"
)

type Snapshotter struct {
	clientFactory *cli.ClientFactory
	oldAgents     OldAgentWarnings
}

// NewSnapshotter returns a new Snapshotter instance
func NewSnapshotter(clientFactory *cli.ClientFactory) *Snapshotter {
	return &Snapshotter{
		clientFactory: clientFactory,
	}
}

// CreateSnapshot creates a snapshot of a specific Kubernetes environment(endpoint)
func (snapshotter *Snapshotter) CreateSnapshot(endpoint *portainer.Endpoint) (*portainer.KubernetesSnapshot, error) {
	client, _, err := snapshotter.clientFactory.CreateClient(endpoint)
	if err != nil {
		return nil, err
	}

	kubernetesSnapshot, err := snapshot.CreateKubernetesSnapshot(client)
	if err != nil {
		return nil, err
	}

	snapshotter.oldAgents.Warn(endpoint, endpoint.Agent.Version)

	return kubernetesSnapshot, nil
}
