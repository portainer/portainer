package docker

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/client"
)

var (
	windowsPathPrefix = regexp.MustCompile(`^([A-Za-z]:|\\\\)`)
	volumeNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
)

type MountDescriptor struct {
	Type       string
	Driver     string
	DriverOpts map[string]string
}

func IsBindMount(m MountDescriptor) bool {
	if strings.EqualFold(m.Type, "bind") || strings.EqualFold(m.Type, "npipe") {
		return true
	}

	isLocalDriver := m.Driver == "" || strings.EqualFold(m.Driver, "local")

	for key, value := range m.DriverOpts {
		if strings.EqualFold(key, "type") && strings.EqualFold(value, "bind") {
			return true
		}

		if strings.EqualFold(key, "o") {
			for token := range strings.SplitSeq(value, ",") {
				token = strings.TrimSpace(token)
				if strings.EqualFold(token, "bind") || strings.EqualFold(token, "rbind") {
					return true
				}
			}
		}

		if isLocalDriver && strings.EqualFold(key, "device") && value != "" {
			return true
		}
	}

	return false
}

// IsBindPath reports whether a HostConfig.Binds entry mounts a host path. Any
// source that is not a valid volume name is a host path: Podman resolves
// relative sources such as ".." against its working directory.
func IsBindPath(bind string) bool {
	if strings.HasPrefix(bind, "/") || windowsPathPrefix.MatchString(bind) {
		return true
	}

	source, _, _ := strings.Cut(bind, ":")

	return !volumeNamePattern.MatchString(source)
}

func InspectVolumeIsBindMount(ctx context.Context, cli *client.Client, volumeName string) (bool, error) {
	vol, err := cli.VolumeInspect(ctx, volumeName)
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("failed to inspect volume %q: %w", volumeName, err)
	}

	return IsBindMount(MountDescriptor{Driver: vol.Driver, DriverOpts: vol.Options}), nil
}
