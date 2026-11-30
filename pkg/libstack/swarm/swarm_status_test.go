package swarm

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/swarm"
	"github.com/docker/docker/client"
	"github.com/portainer/portainer/api/filesystem"
	libstack "github.com/portainer/portainer/pkg/libstack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ensureIntegrationTest(t *testing.T) {
	t.Helper()

	if _, ok := os.LookupEnv("INTEGRATION_TEST"); !ok {
		t.Skip("skip an integration test")
	}
}

func TestSwarmProjectStatus(t *testing.T) {
	ensureIntegrationTest(t)

	testCases := []struct {
		TestName              string
		FileContent           string
		ExpectedStatus        libstack.Status
		ExpectedStatusMessage string
	}{
		{
			TestName: "running",
			FileContent: `version: '3'
services:
  web:
    image: nginx:latest`,
			ExpectedStatus: libstack.StatusRunning,
		},
		{
			TestName: "failed",
			FileContent: `version: '3'
services:
  failing:
    image: alpine:latest
    command: ["sh", "-c", "exit 1"]`,
			ExpectedStatus:        libstack.StatusError,
			ExpectedStatusMessage: "task: non-zero exit (1)",
		},
	}

	ensureSwarmMode(t)

	deployer := NewSwarmDeployer()
	dir := t.TempDir()

	for _, testCase := range testCases {
		t.Run(testCase.TestName, func(t *testing.T) {
			projectName := testCase.TestName

			composeFileName := fmt.Sprintf("docker-compose-%s.yml", projectName)
			composeFilePath := filesystem.JoinPaths(dir, composeFileName)

			f, err := os.Create(composeFilePath)
			require.NoError(t, err, "failed to create compose file")

			_, err = f.WriteString(testCase.FileContent)
			require.NoError(t, err, "failed to write compose file")

			err = deployer.Deploy(
				t.Context(),
				[]string{composeFilePath},
				DeployOptions{Options: Options{ProjectName: projectName}},
			)
			require.NoError(t, err, "failed to deploy stack")
			t.Cleanup(func() {
				err := deployer.Remove(context.Background(), projectName, RemoveOptions{})
				require.NoError(t, err, "failed to remove stack")

				result := waitForSwarmStatus(t, deployer, projectName, libstack.StatusRemoved)

				require.Equal(
					t,
					libstack.StatusRemoved,
					result.Status,
					"expected stack to be removed, got %s (err: %s)",
					result.Status,
					result.ErrorMsg,
				)
			})

			result := waitForSwarmStatus(t, deployer, projectName, testCase.ExpectedStatus)

			require.Equal(t, testCase.ExpectedStatus, result.Status, "unexpected status. Error message: %v", result.ErrorMsg)
			require.Equal(t, testCase.ExpectedStatusMessage, result.ErrorMsg)
		})
	}
}

// Old failed tasks must not fail a later scale-up. The healthcheck keeps the
// new replica starting for a few seconds, so the status check runs while fewer
// tasks are running than wanted, which is when old failures used to be counted.
func TestSwarmProjectStatus_IgnoresFailuresFromBeforeTheDeploy(t *testing.T) {
	ensureIntegrationTest(t)
	apiClient := ensureSwarmMode(t)

	const (
		killRounds  = 2
		projectName = "swarm-status-old-failure"
		serviceName = projectName + "_app"
		stackFile   = `services:
  app:
    image: alpine:latest
    command: ["sleep", "infinity"]
    healthcheck:
      test: ["CMD", "true"]
      interval: 5s
    deploy:
      replicas: %d`
	)

	deployer := NewSwarmDeployer()
	dir := t.TempDir()

	deploy := func(replicas int) {
		path := createComposeFile(t, dir, fmt.Sprintf("docker-compose-%d.yml", replicas), fmt.Sprintf(stackFile, replicas))
		require.NoError(t, deployer.Deploy(t.Context(), []string{path}, DeployOptions{Options: Options{ProjectName: projectName}}))
	}

	deploy(2)
	t.Cleanup(func() {
		require.NoError(t, deployer.Remove(context.Background(), projectName, RemoveOptions{}))

		result := waitForSwarmStatus(t, deployer, projectName, libstack.StatusRemoved)
		require.Equal(t, libstack.StatusRemoved, result.Status, "error message: %s", result.ErrorMsg)
	})

	result := waitForSwarmStatus(t, deployer, projectName, libstack.StatusRunning)
	require.Equal(t, libstack.StatusRunning, result.Status, "error message: %s", result.ErrorMsg)

	for range killRounds {
		killServiceContainers(t, apiClient, serviceName)
		waitForRunningReplicas(t, apiClient, serviceName, 2)
	}

	failedBefore, err := deployer.FailedTaskIDs(t.Context(), projectName, Options{})
	require.NoError(t, err)
	require.NotEmpty(t, failedBefore, "the killed tasks should be listed as failed")

	deploy(3)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	result = deployer.WaitForStatus(ctx, projectName, Options{}, libstack.StatusRunning, failedBefore)
	require.Equal(t, libstack.StatusRunning, result.Status, "old failures should be ignored, error message: %s", result.ErrorMsg)
	require.Empty(t, result.ErrorMsg)
}

// A task of the new deploy can fail before the status check starts. With no restart,
// Swarm never creates another task, so the check must still report that failure.
func TestSwarmProjectStatus_ReportsFailureBeforeTheStatusCheckStarts(t *testing.T) {
	ensureIntegrationTest(t)
	apiClient := ensureSwarmMode(t)

	const (
		projectName = "swarm-status-early-failure"
		serviceName = projectName + "_exits-on-start"
		stackFile   = `services:
  exits-on-start:
    image: alpine:latest
    # Fails as soon as it starts.
    command: ["sh", "-c", "exit 1"]
    deploy:
      # Swarm never replaces the failed task, so no later failure can be reported instead.
      restart_policy:
        condition: none`
	)

	deployer := NewSwarmDeployer()
	path := createComposeFile(t, t.TempDir(), "docker-compose.yml", stackFile)

	failedBefore, err := deployer.FailedTaskIDs(t.Context(), projectName, Options{})
	require.NoError(t, err)

	require.NoError(t, deployer.Deploy(t.Context(), []string{path}, DeployOptions{Options: Options{ProjectName: projectName}}))
	t.Cleanup(func() {
		require.NoError(t, deployer.Remove(context.Background(), projectName, RemoveOptions{}))

		result := waitForSwarmStatus(t, deployer, projectName, libstack.StatusRemoved)
		require.Equal(t, libstack.StatusRemoved, result.Status, "error message: %s", result.ErrorMsg)
	})

	waitForFailedTask(t, apiClient, serviceName)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	result := deployer.WaitForStatus(ctx, projectName, Options{}, libstack.StatusRunning, failedBefore)
	require.Equal(t, libstack.StatusError, result.Status, "error message: %s", result.ErrorMsg)
	require.Equal(t, "task: non-zero exit (1)", result.ErrorMsg)
}

// waitForFailedTask waits until the service has a failed task. It asks Docker directly,
// so it does not rely on the code under test.
func waitForFailedTask(t *testing.T, apiClient client.APIClient, serviceName string) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		tasks, err := apiClient.TaskList(t.Context(), swarm.TaskListOptions{
			Filters: filters.NewArgs(filters.Arg("service", serviceName)),
		})
		require.NoError(c, err)
		require.NotEmpty(c, tasks)
		assert.Equal(c, swarm.TaskStateFailed, tasks[0].Status.State)
	}, 30*time.Second, time.Second)
}

// killServiceContainers kills every container of the service, as running out of
// memory would, and waits until Swarm marks their tasks as failed.
func killServiceContainers(t *testing.T, apiClient client.APIClient, serviceName string) {
	t.Helper()

	containers, err := apiClient.ContainerList(t.Context(), container.ListOptions{
		Filters: filters.NewArgs(filters.Arg("label", "com.docker.swarm.service.name="+serviceName)),
	})
	require.NoError(t, err)
	require.NotEmpty(t, containers)

	for _, ctr := range containers {
		require.NoError(t, apiClient.ContainerKill(t.Context(), ctr.ID, "KILL"))
	}

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		tasks, err := apiClient.TaskList(t.Context(), swarm.TaskListOptions{
			Filters: filters.NewArgs(filters.Arg("service", serviceName)),
		})
		require.NoError(c, err)

		failed := map[string]struct{}{}
		for _, task := range tasks {
			if task.Status.State == swarm.TaskStateFailed && task.Status.ContainerStatus != nil {
				failed[task.Status.ContainerStatus.ContainerID] = struct{}{}
			}
		}

		for _, ctr := range containers {
			assert.Contains(c, failed, ctr.ID, "the killed container's task should be recorded as failed")
		}
	}, 30*time.Second, time.Second)
}

// waitForRunningReplicas waits until the service has the given number of running
// tasks. It asks Docker directly, so it does not rely on the code under test.
func waitForRunningReplicas(t *testing.T, apiClient client.APIClient, serviceName string, replicas uint64) {
	t.Helper()

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		services, err := apiClient.ServiceList(t.Context(), swarm.ServiceListOptions{
			Filters: filters.NewArgs(filters.Arg("name", serviceName)),
			Status:  true,
		})
		require.NoError(c, err)
		require.Len(c, services, 1)
		require.NotNil(c, services[0].ServiceStatus)
		assert.Equal(c, replicas, services[0].ServiceStatus.RunningTasks, "the killed tasks should be replaced")
	}, time.Minute, time.Second)
}

func waitForSwarmStatus(
	t *testing.T,
	deployer *SwarmDeployer,
	projectName string,
	status libstack.Status,
) libstack.WaitResult {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	return deployer.WaitForStatus(ctx, projectName, Options{}, status, nil)
}
