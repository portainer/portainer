package compose

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"testing/synctest"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/stacks/stackutils"
	spec "github.com/portainer/portainer/pkg/stacksecrets"

	"github.com/docker/compose/v2/pkg/api"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/stretchr/testify/require"
)

type initTestClient struct {
	client.APIClient
	result  spec.InitResult
	started bool
	exited  bool
}

func (d *initTestClient) ContainerInspect(context.Context, string) (container.InspectResponse, error) {
	return container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{State: &container.State{Running: d.started && !d.exited}},
		Config:            &container.Config{Labels: map[string]string{api.ServiceLabel: "backend"}},
	}, nil
}

func (d *initTestClient) ContainerStart(context.Context, string, container.StartOptions) error {
	d.started = true
	return nil
}

func (d *initTestClient) CopyFromContainer(_ context.Context, _, _ string) (io.ReadCloser, container.PathStat, error) {
	result := spec.InitResult{Attempt: "prior", Status: spec.InitReady}
	if d.started {
		result = d.result
	}
	data, _ := json.Marshal(result)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	size := int64(len(data))
	_ = tw.WriteHeader(&tar.Header{Name: spec.ResultFile, Mode: 0666, Size: size})
	_, _ = tw.Write(data)
	_ = tw.Close()
	return io.NopCloser(&buf), container.PathStat{Size: size}, nil
}

func TestSecretInitStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		result  spec.InitResult
		exited  bool
		message string
	}{
		{"success", spec.InitResult{Attempt: "new", Status: spec.InitReady}, false, ""},
		{"missing", spec.InitResult{Attempt: "new", Status: spec.SecretMissing}, true, "secret not found"},
		{"denied", spec.InitResult{Attempt: "new", Status: spec.SecretDenied}, true, "access denied"},
		{"file", spec.InitResult{Attempt: "new", Status: spec.FileFailed}, true, "cannot write a secret file"},
		{"untrusted", spec.InitResult{Attempt: "private-value", Status: "private-value"}, true, "invalid secret initialization result"},
		{"exit without result", spec.InitResult{}, true, "exited without reporting"},
		{"stale", spec.InitResult{Attempt: "prior", Status: spec.InitReady}, false, "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &initTestClient{result: tc.result, exited: tc.exited}
				c := &secretClient{APIClient: d, deploymentCtx: t.Context(), services: map[string]func(string) spec.Bootstrap{
					"backend": func(string) spec.Bootstrap {
						return spec.Bootstrap{Plan: spec.Plan{Options: spec.Options{Timeout: "1s"}}}
					},
				}}
				start := time.Now()
				err := c.ContainerStart(t.Context(), "id", container.StartOptions{})
				stack := &portainer.Stack{}
				stackutils.UpdateStackStatusFromDeploymentResult(stack, err)
				if tc.message == "" {
					require.NoError(t, err)
					require.Equal(t, portainer.StackStatusActive, stack.Status)
					return
				}
				require.ErrorContains(t, err, tc.message)
				require.Equal(t, portainer.StackStatusError, stack.Status)
				require.Len(t, stack.DeploymentStatus, 1)
				message := stack.DeploymentStatus[0].Message
				require.Contains(t, message, "service backend:")
				require.Contains(t, message, tc.message)
				require.NotContains(t, message, "private-value")
				require.LessOrEqual(t, time.Since(start), 6*time.Second)
			})
		})
	}
}
