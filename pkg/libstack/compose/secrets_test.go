package compose

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/stacksecrets"
	"github.com/portainer/portainer/pkg/libstack"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
	"github.com/stretchr/testify/require"
)

func TestSecretExtensions(t *testing.T) {
	for _, val := range []string{"{TOKEN: 'secret://prod/backend/key'}", "[{source: 'secret://prod/backend/key', target: /run/secrets/file, type: file}]"} {
		dir := t.TempDir()
		file := createFile(t, dir, "docker-compose.yml", "x-portainer-secret-options: {timeout: 10s}\nservices:\n  test:\n    image: nginx\n    x-portainer-secrets: "+val)
		opts := libstack.Options{ProjectName: "secret-test"}
		p, err := createProject(t.Context(), []string{file}, opts)
		require.NoError(t, err)
		plan, err := spec.ParsePlan(p.Services["test"].Extensions[spec.BindingsKey], p.Extensions[spec.OptionsKey])
		require.NoError(t, err)
		require.Len(t, plan.Bindings, 1)
		require.Equal(t, "10s", plan.Options.Timeout)
		err = (&secretClient{}).prepare(t.Context(), nil, p, libstack.DeployOptions{})
		require.ErrorContains(t, err, "access denied")
	}
}

// Opt-in Docker Desktop test using synthetic secrets and a temporary HTTPS
// resolver. No provider credentials or existing stack are used.
func TestSecretDockerRestart(t *testing.T) {
	init := os.Getenv("TEST_SECRET_INIT")
	if init == "" {
		t.Skip("set TEST_SECRET_INIT to the Linux init binary to run on Docker Desktop")
	}
	dir := t.TempDir()
	write := func(name string, v []byte) string {
		file := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(file, v, 0600))
		return file
	}
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	require.NoError(t, err)
	defer cli.Close()
	var current atomic.Value
	current.Store("marker-first")
	vault := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch current.Load() {
		case "denied":
			http.Error(w, "sensitive provider details", http.StatusForbidden)
			return
		case "missing":
			http.Error(w, "sensitive provider details", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]any{"password": current.Load()}}})
	}))
	defer vault.Close()
	vaultCA := write("vault.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: vault.Certificate().Raw}))
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"host.docker.internal"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	require.NoError(t, err)
	ca := write("resolver.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	require.NoError(t, err)
	defer listener.Close()
	url := fmt.Sprintf("https://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port)
	raw, err := json.Marshal(map[string]any{
		"resolverURL": url, "caFile": ca, "signingKeyFile": write("sign", []byte(rand.Text()+rand.Text())), "initFile": init,
		"providers": map[string]any{
			"dev":   map[string]any{"type": "vault", "config": map[string]string{"url": vault.URL, "caFile": vaultCA, "mount": "kv", "tokenFile": write("token", []byte("fake"))}},
			"local": map[string]any{"type": "portainer", "config": map[string]string{"keyFile": write("local-key", []byte((rand.Text() + rand.Text())[:32]))}},
		},
		"grants": []any{
			map[string]any{"endpointId": 7, "stackId": 9, "service": "back*", "allowDeployment": true, "sources": []string{"secret://dev/app/*"}},
			map[string]any{"endpointId": 7, "stackId": 9, "service": "backend", "allowDeployment": true, "sources": []string{"secret://local/app/password"}},
		},
	})
	require.NoError(t, err)
	_, db := datastore.MustNewTestStore(t, true, false)
	resolver, err := stacksecrets.Load(write("config", raw), db.Connection(), func(ctx context.Context, s stacksecrets.Scope, id string) bool {
		ctr, err := cli.ContainerInspect(ctx, id)
		return err == nil && ctr.State.Running
	})
	require.NoError(t, err)
	srv := &http.Server{Handler: resolver, TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}}
	go func() { _ = srv.ServeTLS(listener, "", "") }()
	defer srv.Close()
	var version uint64
	for _, mode := range []string{"deployment", "startup"} {
		t.Run(mode, func(t *testing.T) {
			rotate := func(value string) {
				meta, err := resolver.LocalStores()["local"].Write("secret://local/app/password", version, &value)
				require.NoError(t, err)
				version = meta.Version
				current.Store(value)
			}
			rotate("marker-first")
			name := "ptsecret" + strings.ToLower(rand.Text()[:10])
			d := NewComposeDeployer()
			d.SecretResolver = resolver
			// Exercise both the default image entrypoint and an explicit override.
			entrypoint := ""
			if mode == "deployment" {
				entrypoint = "entrypoint: []"
			}
			file := createFile(t, dir, mode+".yaml", `services:
  backend:
    image: nginx:alpine
    pull_policy: never
    container_name: `+name+`
    read_only: true
    stop_grace_period: 1s
    user: "1234:1234"
    `+entrypoint+`
    command: ["/bin/sh", "-ec", 'test "$$TOKEN" = "$$(cat /run/secrets/password)" && echo "$$TOKEN"; exec sleep 120']
    x-portainer-secret-options: {resolve: `+mode+`, retries: 1, timeout: 8s}
    x-portainer-secrets:
      - {type: file, target: /run/secrets/password, source: "secret://local/app/password"}
      - {type: environment, target: TOKEN, source: "secret://dev/app/password"}
`)
			opts := libstack.DeployOptions{StackID: 9, EndpointID: 7, Options: libstack.Options{ProjectName: name}}
			var volume string
			defer func() {
				require.NoError(t, d.Remove(context.Background(), name, nil, libstack.RemoveOptions{}))
				if volume != "" {
					_, err := cli.VolumeInspect(context.Background(), volume)
					if err == nil {
						_ = cli.VolumeRemove(context.Background(), volume, false)
					}
					require.True(t, errdefs.IsNotFound(err), "bootstrap volume survived compose down")
				}
			}()
			require.NoError(t, d.Deploy(t.Context(), []string{file}, opts))
			inspect, err := cli.ContainerInspect(t.Context(), name)
			require.NoError(t, err)
			for _, m := range inspect.Mounts {
				if m.Destination == spec.Directory {
					volume = m.Name
				}
			}
			require.NotEmpty(t, volume)
			meta, _ := json.Marshal(inspect.Config)
			require.NotContains(t, string(meta), "marker-first")
			logs := func() string {
				stream, err := cli.ContainerLogs(t.Context(), name, container.LogsOptions{ShowStdout: true, ShowStderr: true})
				if err != nil {
					return err.Error()
				}
				defer stream.Close()
				data, _ := io.ReadAll(stream)
				return string(data)
			}
			wait := func(first, second int) {
				deadline := time.Now().Add(12 * time.Second)
				for time.Now().Before(deadline) {
					output := logs()
					if strings.Count(output, "marker-first") == first && strings.Count(output, "marker-second") == second {
						return
					}
					time.Sleep(250 * time.Millisecond)
				}
				t.Fatalf("did not see expected markers in logs: %q", logs())
			}
			wait(1, 0)
			rotate("marker-second")
			timeout := 1
			require.NoError(t, cli.ContainerRestart(t.Context(), name, container.StopOptions{Timeout: &timeout}))
			if mode == "startup" {
				wait(1, 1)
				// Reuse a stopped container with a prior successful result. Neither
				// that result nor the previous error may satisfy the next start.
				require.NoError(t, cli.ContainerStop(t.Context(), name, container.StopOptions{Timeout: &timeout}))
				for _, tc := range []struct{ failure, message string }{
					{"denied", "service backend: secret access denied"},
					{"missing", "service backend: secret not found"},
				} {
					current.Store(tc.failure)
					err := d.Deploy(t.Context(), []string{file}, opts)
					require.ErrorContains(t, err, tc.message)
					require.NotContains(t, err.Error(), "sensitive provider details")
					require.NotContains(t, err.Error(), "marker-second")
					require.NotContains(t, err.Error(), "secret://")
					wait(1, 1)
				}
				current.Store("marker-second")
				require.NoError(t, d.Deploy(t.Context(), []string{file}, opts))
				wait(1, 2)
			} else {
				wait(2, 0)
				require.NoError(t, d.Deploy(t.Context(), []string{file}, opts))
				wait(0, 1)
				next, err := cli.ContainerInspect(t.Context(), name)
				require.NoError(t, err)
				require.NotEqual(t, inspect.ID, next.ID)
				old := volume
				for _, m := range next.Mounts {
					if m.Destination == spec.Directory {
						volume = m.Name
					}
				}
				require.NotEqual(t, old, volume)
				_, err = cli.VolumeInspect(t.Context(), old)
				require.True(t, errdefs.IsNotFound(err), "bootstrap volume survived compose replacement")
			}
		})
	}
}
