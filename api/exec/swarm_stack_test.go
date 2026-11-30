package exec

import (
	"context"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/pkg/libstack"
	"github.com/portainer/portainer/pkg/libstack/swarm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubSwarmDeployer struct {
	swarm.Deployer

	waitResult libstack.WaitResult
}

func (s *stubSwarmDeployer) WaitForStatus(context.Context, string, swarm.Options, libstack.Status, map[string]struct{}) libstack.WaitResult {
	return s.waitResult
}

func TestSwarmStackManager_CheckRunningStatus(t *testing.T) {
	t.Parallel()

	stack := &portainer.Stack{Name: "my-stack"}
	// unix:// URLs skip fetchEndpointProxy's proxy-manager path entirely, so a nil proxyManager is safe here.
	endpoint := &portainer.Endpoint{URL: "unix:///var/run/docker.sock"}

	tests := []struct {
		name            string
		waitResult      libstack.WaitResult
		expectedRunning bool
	}{
		{
			name:            "reports running once Running is confirmed",
			waitResult:      libstack.WaitResult{Status: libstack.StatusRunning},
			expectedRunning: true,
		},
		{
			name:            "reports not running when an explicit failure is observed",
			waitResult:      libstack.WaitResult{Status: libstack.StatusError, ErrorMsg: "no such image"},
			expectedRunning: false,
		},
		{
			name:            "reports not running when the probe times out without confirming",
			waitResult:      libstack.WaitResult{Status: libstack.StatusRunning, ErrorMsg: "failed to wait for status: context deadline exceeded"},
			expectedRunning: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			deployer := &stubSwarmDeployer{waitResult: tt.waitResult}
			manager := NewSwarmStackManager(deployer, nil)

			running, err := manager.CheckRunningStatus(t.Context(), stack, endpoint)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedRunning, running)
		})
	}
}

const (
	callFailedTaskIDs = "FailedTaskIDs"
	callDeploy        = "Deploy"
	callWaitForStatus = "WaitForStatus"
)

// recordingSwarmDeployer records the order of its calls and the failed tasks the wait receives.
type recordingSwarmDeployer struct {
	swarm.Deployer
	failedTaskIDs    map[string]struct{}
	calls            []string
	waitFailedBefore map[string]struct{}
}

func (r *recordingSwarmDeployer) FailedTaskIDs(context.Context, string, swarm.Options) (map[string]struct{}, error) {
	r.calls = append(r.calls, callFailedTaskIDs)

	return r.failedTaskIDs, nil
}

func (r *recordingSwarmDeployer) Deploy(context.Context, []string, swarm.DeployOptions) error {
	r.calls = append(r.calls, callDeploy)

	return nil
}

func (r *recordingSwarmDeployer) WaitForStatus(_ context.Context, _ string, _ swarm.Options, status libstack.Status, failedBefore map[string]struct{}) libstack.WaitResult {
	r.calls = append(r.calls, callWaitForStatus)
	r.waitFailedBefore = failedBefore

	return libstack.WaitResult{Status: status}
}

func TestSwarmStackManager_Deploy_PassesFailedTasksReadBeforeDeployToWait(t *testing.T) {
	t.Parallel()

	failedBefore := map[string]struct{}{"old-task": {}}
	deployer := &recordingSwarmDeployer{failedTaskIDs: failedBefore}
	manager := NewSwarmStackManager(deployer, nil)

	stack := &portainer.Stack{Name: "my-stack"}
	// unix:// URLs skip fetchEndpointProxy's proxy-manager path entirely, so a nil proxyManager is safe here.
	endpoint := &portainer.Endpoint{URL: "unix:///var/run/docker.sock"}

	require.NoError(t, manager.Deploy(t.Context(), stack, false, false, endpoint, nil))

	assert.Equal(t, []string{callFailedTaskIDs, callDeploy, callWaitForStatus}, deployer.calls)
	assert.Equal(t, failedBefore, deployer.waitFailedBefore)
}
