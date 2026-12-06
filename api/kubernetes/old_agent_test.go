package kubernetes

import (
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/assert"
)

func TestOldAgentWarnings_firstSight(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		endpoint     *portainer.Endpoint
		agentVersion string
		want         bool
	}{
		{"old agent", &portainer.Endpoint{ID: 1, Type: portainer.AgentOnKubernetesEnvironment}, "2.45.4", true},
		{"old edge agent", &portainer.Endpoint{ID: 2, Type: portainer.EdgeAgentOnKubernetesEnvironment}, "2.33.0", true},
		{"identity agent", &portainer.Endpoint{ID: 3, Type: portainer.AgentOnKubernetesEnvironment}, IdentityAgentVersion, false},
		{"identity agent pre-release", &portainer.Endpoint{ID: 4, Type: portainer.AgentOnKubernetesEnvironment}, IdentityAgentVersion + "-rc1", false},
		{"newer agent", &portainer.Endpoint{ID: 5, Type: portainer.AgentOnKubernetesEnvironment}, "3.2.0", false},
		{"version not reported yet", &portainer.Endpoint{ID: 6, Type: portainer.AgentOnKubernetesEnvironment}, "", false},
		{"local environment", &portainer.Endpoint{ID: 7, Type: portainer.KubernetesLocalEnvironment}, "2.45.4", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			warnings := &OldAgentWarnings{}

			assert.Equal(t, tt.want, warnings.firstSight(tt.endpoint, tt.agentVersion))
		})
	}
}

func TestOldAgentWarnings_firstSightOncePerEnvironment(t *testing.T) {
	t.Parallel()

	warnings := &OldAgentWarnings{}
	first := &portainer.Endpoint{ID: 1, Type: portainer.AgentOnKubernetesEnvironment}
	second := &portainer.Endpoint{ID: 2, Type: portainer.AgentOnKubernetesEnvironment}

	assert.True(t, warnings.firstSight(first, "2.45.4"))
	assert.False(t, warnings.firstSight(first, "2.45.4"))
	assert.True(t, warnings.firstSight(second, "2.45.4"))
}
