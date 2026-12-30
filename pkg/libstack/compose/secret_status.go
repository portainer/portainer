package compose

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	spec "github.com/portainer/portainer/pkg/stacksecrets"

	"github.com/docker/compose/v2/pkg/api"
	"github.com/docker/docker/api/types/container"
)

// ContainerStart runs at the Compose start boundary, before post-start hooks
// and dependent services. The daemon accepting a start is not an init result.
func (c *secretClient) ContainerStart(ctx context.Context, id string, opts container.StartOptions) error {
	if len(c.services) == 0 {
		return c.APIClient.ContainerStart(ctx, id, opts)
	}
	ctr, err := c.ContainerInspect(ctx, id)
	if err != nil {
		return err
	}
	service := ctr.Config.Labels[api.ServiceLabel]
	makeBoot := c.services[service]
	if makeBoot == nil || ctr.State.Running {
		return c.APIClient.ContainerStart(ctx, id, opts)
	}

	// WithCli uses a background context. Honor deployment cancellation as
	// well as Compose's own cancellation of parallel starts.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.deploymentCtx, cancel)
	defer stop()
	previous, err := c.initResult(ctx, id)
	if err != nil {
		return fmt.Errorf("service %s: cannot read secret init status before start", service)
	}
	if err := c.APIClient.ContainerStart(ctx, id, opts); err != nil {
		return err
	}
	timeout, _ := time.ParseDuration(makeBoot("").Plan.Options.Timeout)
	// Allow time for Docker to start the process and return the final status.
	ctx, done := context.WithTimeout(ctx, timeout+5*time.Second)
	defer done()
	if err := c.waitForInit(ctx, id, previous.Attempt); err != nil {
		return fmt.Errorf("service %s: %w", service, err)
	}
	return nil
}

func (c *secretClient) waitForInit(ctx context.Context, id, previous string) error {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	exited := false
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return ctx.Err()
			}
			return errors.New("timed out waiting for secret initialization")
		case <-tick.C:
		}
		result, err := c.initResult(ctx, id)
		if err == nil && result.Attempt != "" && result.Attempt != previous {
			if result.Status == spec.InitReady {
				return nil
			}
			return errors.New(result.Status.Message())
		}
		if exited {
			return errors.New("container exited without reporting secret initialization status")
		}
		// Allow one final read if the process exited between reading the result
		// and inspecting the container.
		ctr, err := c.ContainerInspect(ctx, id)
		if err == nil && ctr.State != nil {
			exited = !ctr.State.Running || ctr.State.Restarting
		}
	}
}

// Read only the small status record. Logs and provider responses may contain
// secrets and must never be copied into stack deployment history.
func (c *secretClient) initResult(ctx context.Context, id string) (spec.InitResult, error) {
	var result spec.InitResult
	stream, stat, err := c.CopyFromContainer(ctx, id, spec.Directory+"/"+spec.ResultFile)
	if err != nil {
		return result, err
	}
	defer stream.Close()
	if !stat.Mode.IsRegular() || stat.Size > 512 {
		return result, errors.New("invalid secret init status file")
	}
	if stat.Size == 0 {
		return result, nil
	}
	tr := tar.NewReader(io.LimitReader(stream, 4096))
	h, err := tr.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Size > 512 {
		return result, errors.New("invalid secret init status archive")
	}
	err = json.NewDecoder(tr).Decode(&result)
	return result, err
}
