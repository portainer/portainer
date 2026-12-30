package compose

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/portainer/portainer/api/stacksecrets"
	"github.com/portainer/portainer/pkg/libstack"
	spec "github.com/portainer/portainer/pkg/stacksecrets"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/cli/cli/command"
	"github.com/docker/compose/v2/pkg/api"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog/log"
)

const planLabel = "io.portainer.secret-plan"
const initVolumeLabel = "io.portainer.secret-init"

type secretCLI struct {
	command.Cli
	docker *secretClient
}

func (c secretCLI) Client() client.APIClient { return c.docker }

// Compose performs image pull/build before calling ContainerCreate. Intercept
// that call so replicas get distinct credentials bound to their actual IDs.
type secretClient struct {
	client.APIClient
	deploymentCtx context.Context
	init          []byte
	services      map[string]func(string) spec.Bootstrap
}

func (c *secretClient) prepare(ctx context.Context, r *stacksecrets.Resolver, project *types.Project, opts libstack.DeployOptions) error {
	if _, ok := project.Extensions[spec.BindingsKey]; ok {
		return errors.New("x-portainer-secrets must be configured on a service")
	}
	for name, service := range project.Services {
		raw, ok := service.Extensions[spec.BindingsKey]
		if !ok {
			if _, exists := service.Extensions[spec.OptionsKey]; exists {
				return fmt.Errorf("service %s: missing %s", name, spec.BindingsKey)
			}
			continue
		}
		p, err := spec.ParsePlan(raw, project.Extensions[spec.OptionsKey], service.Extensions[spec.OptionsKey])
		if err != nil {
			return fmt.Errorf("service %s: %w", name, err)
		}
		for _, b := range p.Bindings {
			if _, exists := service.Environment[b.Target]; b.Type == "environment" && exists {
				return fmt.Errorf("service %s: secret conflicts with environment", name)
			}
			if b.Type == "file" && len(service.Secrets) > 0 {
				return fmt.Errorf("service %s: file secrets require exclusive use of /run/secrets", name)
			}
		}
		scope := stacksecrets.Scope{StackID: int(opts.StackID), EndpointID: int(opts.EndpointID), Service: name}
		makeBoot, err := r.Prepare(ctx, scope, p)
		if err != nil {
			return fmt.Errorf("service %s: %w", name, err)
		}
		if c.services == nil {
			c.services = make(map[string]func(string) spec.Bootstrap)
			c.init = r.Init
		}
		c.services[name] = makeBoot
		// Compose excludes extensions from ServiceHash. Include only public plan
		// metadata so changes recreate the service. Never label a hash of a value.
		if service.Labels == nil {
			service.Labels = types.Labels{}
		}
		if _, ok := service.Labels[planLabel]; ok {
			return errors.New("reserved Portainer secret label")
		}
		if p.Options.Resolve == "deployment" {
			service.Labels[planLabel] = rand.Text()
		} else {
			data, _ := json.Marshal(makeBoot(""))
			h := sha256.New()
			h.Write(c.init)
			h.Write(data)
			service.Labels[planLabel] = fmt.Sprintf("%x", h.Sum(nil))
		}
		project.Services[name] = service
	}
	return nil
}

func overlaps(target, reserved string) bool {
	target = path.Clean(target)
	return target == "/" || target == reserved || strings.HasPrefix(target, reserved+"/") || strings.HasPrefix(reserved, target+"/")
}

func (c *secretClient) ContainerCreate(ctx context.Context, cfg *container.Config, host *container.HostConfig, net *network.NetworkingConfig, platform *ocispec.Platform, name string) (container.CreateResponse, error) {
	makeBoot := c.services[cfg.Labels[api.ServiceLabel]]
	if makeBoot == nil {
		return c.APIClient.ContainerCreate(ctx, cfg, host, net, platform, name)
	}
	var empty container.CreateResponse
	img, err := c.ImageInspect(ctx, cfg.Image)
	if err != nil {
		return empty, err
	}
	if img.Config == nil || img.Os != "linux" || img.Architecture != runtime.GOARCH {
		return empty, errors.New("secret init requires a Linux image matching the Portainer architecture")
	}
	ep, cmd := cfg.Entrypoint, cfg.Cmd
	if ep == nil {
		ep = img.Config.Entrypoint
		if cmd == nil {
			cmd = img.Config.Cmd
		}
	}
	if len(ep) == 1 && ep[0] == "" {
		ep = nil
	}
	args := append([]string{spec.Directory + "/init"}, ep...)
	args = append(args, cmd...)
	if len(args) < 2 {
		return empty, errors.New("secret service has no entrypoint or command")
	}
	cfg.Entrypoint = args
	cfg.Cmd = nil
	// Use an anonymous, no-copy volume so neither the image nor the container
	// layer contains a credential. It also works with a read-only rootfs.
	files := false
	for _, b := range makeBoot("").Plan.Bindings {
		files = files || b.Type == "file"
	}
	conflict := func(dst string) bool { return overlaps(dst, spec.Directory) || (files && overlaps(dst, spec.Files)) }
	for dst := range img.Config.Volumes {
		if conflict(dst) {
			return empty, errors.New("image volume overlaps secret runtime")
		}
	}
	for dst := range cfg.Volumes {
		if conflict(dst) {
			return empty, errors.New("volume overlaps secret runtime")
		}
	}
	for dst := range host.Tmpfs {
		if conflict(dst) {
			return empty, errors.New("tmpfs overlaps secret runtime")
		}
	}
	for _, m := range host.Mounts {
		if conflict(m.Target) {
			return empty, errors.New("mount overlaps secret runtime")
		}
	}
	for _, bind := range host.Binds {
		fields := strings.Split(bind, ":")
		if len(fields) < 2 || conflict(fields[1]) {
			return empty, errors.New("bind overlaps secret runtime")
		}
	}
	if len(host.VolumesFrom) > 0 {
		return empty, errors.New("volumes_from is incompatible with secret init")
	}
	host.Mounts = append(host.Mounts, mount.Mount{Type: mount.TypeVolume, Target: spec.Directory, VolumeOptions: &mount.VolumeOptions{
		NoCopy: true, Labels: map[string]string{initVolumeLabel: "true"},
	}})
	if files {
		host.Tmpfs = maps.Clone(host.Tmpfs)
		if host.Tmpfs == nil {
			host.Tmpfs = map[string]string{}
		}
		host.Tmpfs[spec.Files] = "rw,noexec,nosuid,nodev,size=2m,mode=1777"
	}
	created, err := c.APIClient.ContainerCreate(ctx, cfg, host, net, platform, name)
	if err != nil {
		return empty, err
	}
	if err := c.install(ctx, created.ID, makeBoot(created.ID)); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_ = c.ContainerRemove(cleanup, created.ID, container.RemoveOptions{RemoveVolumes: true})
		return empty, errors.New("unable to install secret init")
	}
	return created, nil
}

// Compose normally preserves anonymous volumes during replacement and down.
// Remove only our own volume, leaving unrelated application data untouched.
func (c *secretClient) ContainerRemove(ctx context.Context, id string, opts container.RemoveOptions) error {
	if opts.RemoveVolumes {
		return c.APIClient.ContainerRemove(ctx, id, opts)
	}
	var volume string
	if ctr, err := c.ContainerInspect(ctx, id); err == nil && ctr.Config != nil && ctr.Config.Labels[planLabel] != "" {
		for _, m := range ctr.Mounts {
			if m.Type == mount.TypeVolume && m.Destination == spec.Directory && m.Name != "" {
				v, err := c.VolumeInspect(ctx, m.Name)
				if err == nil && v.Labels[initVolumeLabel] == "true" {
					if _, anonymous := v.Labels["com.docker.volume.anonymous"]; anonymous {
						volume = m.Name
					}
				}
			}
		}
	}
	if err := c.APIClient.ContainerRemove(ctx, id, opts); err != nil {
		return err
	}
	if volume != "" {
		if err := c.VolumeRemove(ctx, volume, false); err != nil && !errdefs.IsNotFound(err) {
			log.Warn().Str("volume", volume).Msg("could not remove secret init volume")
		}
	}
	return nil
}

func (c *secretClient) install(ctx context.Context, id string, b spec.Bootstrap) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, file := range []struct {
		name string
		mode int64
		data []byte
	}{
		{"bootstrap.json", 0444, data}, {"init", 0555, c.init},
		// The init process runs as the image user, including arbitrary numeric UIDs.
		{spec.ResultFile, 0666, nil},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: file.name, Mode: file.mode, Size: int64(len(file.data))}); err != nil {
			return err
		}
		if _, err := tw.Write(file.data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return c.CopyToContainer(ctx, id, spec.Directory, &buf, container.CopyToContainerOptions{})
}
