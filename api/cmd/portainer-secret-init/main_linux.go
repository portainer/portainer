// Command portainer-secret-init resolves a private bootstrap configuration,
// then replaces itself with the original entrypoint, preserving PID and signals.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"

	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

func main() {
	attempt := rand.Text()
	status := run(attempt)
	// A successful exec does not return.
	_ = report(attempt, status)
	fmt.Fprintln(os.Stderr, "portainer-secret-init:", status.Message())
	os.Exit(1)
}

func report(attempt string, status spec.InitStatus) error {
	f, err := os.OpenFile(spec.Directory+"/"+spec.ResultFile, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(spec.InitResult{Attempt: attempt, Status: status})
	return errors.Join(err, f.Close())
}

func run(attempt string) spec.InitStatus {
	data, err := os.ReadFile(spec.Directory + "/bootstrap.json")
	var b spec.Bootstrap
	if err != nil || json.Unmarshal(data, &b) != nil || len(os.Args) < 2 {
		return spec.InvalidBootstrap
	}
	values := b.Snapshot
	if b.Plan.Options.Resolve == "startup" {
		values, err = fetch(b)
		if err != nil {
			switch {
			case errors.Is(err, spec.ErrDenied):
				return spec.SecretDenied
			case errors.Is(err, spec.ErrMissing):
				return spec.SecretMissing
			default:
				return spec.ResolutionFailed
			}
		}
	}
	if len(values) != len(b.Plan.Bindings) || len(values) == 0 {
		return spec.InvalidValues
	}
	for i, binding := range b.Plan.Bindings {
		v := values[i]
		switch binding.Type {
		case "environment":
			if os.Setenv(binding.Target, string(v)) != nil {
				return spec.EnvironmentFailed
			}
		case "file":
			// Docker gives us an empty tmpfs on every start. Never follow a symlink.
			f, err := os.OpenFile(binding.Target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
			if err != nil {
				return spec.FileFailed
			}
			_, err = f.Write(v)
			if f.Close() != nil || err != nil {
				return spec.FileFailed
			}
		default:
			return spec.InvalidBootstrap
		}
	}
	binary, err := exec.LookPath(os.Args[1])
	if err != nil {
		return spec.EntrypointMissing
	}
	if report(attempt, spec.InitReady) != nil {
		return spec.ReportFailed
	}
	_ = syscall.Exec(binary, os.Args[1:], os.Environ())
	return spec.ExecFailed
}

func fetch(b spec.Bootstrap) ([][]byte, error) {
	if err := spec.CheckURL(b.URL); err != nil {
		return nil, err
	}
	client, err := spec.Client(b.CA)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	var values [][]byte
	err = b.Plan.Options.Retry(context.Background(), func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.URL, strings.NewReader(b.Token))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
		case http.StatusForbidden:
			return spec.ErrDenied
		case http.StatusNotFound:
			return spec.ErrMissing
		default:
			return errors.New("resolver unavailable")
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, spec.MaxResponse+1))
		if err != nil || len(raw) > spec.MaxResponse {
			return errors.New("invalid response")
		}
		return json.Unmarshal(raw, &values)
	})
	return values, err
}
