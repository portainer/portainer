package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/filesystem"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/portainer/portainer/api/stacks/deployments"
	"github.com/portainer/portainer/api/stacks/teardown"
	"github.com/stretchr/testify/require"
)

type installGitService struct{ portainer.GitService }

func (g installGitService) CloneRepository(_ context.Context, dir, _, _, _, _ string, _ bool) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, filesystem.ComposeFileDefaultName), []byte("services:\n  web:\n    image: nginx\n"), 0600)
}

func installHandler(t *testing.T) *Handler {
	t.Helper()
	h, store := newStackStartHandler(t)
	_, err := mockCreateUser(store)
	require.NoError(t, err)
	_, err = mockCreateEndpoint(store)
	require.NoError(t, err)
	h.FileService, err = filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)
	h.ComposeStackManager = &stubComposeStackManager{}
	h.SwarmStackManager = swarmStackManager{}
	h.GitService = installGitService{testhelpers.NewGitService(nil, "first")}
	// Deliberately omit the deployer. Saving and deleting must not touch Docker.
	h.teardownService = teardown.NewService(h.FileService, nil, nil, nil, nil)
	return h
}

func installRequest(t *testing.T, h *Handler, method, path, body string, status int) portainer.Stack {
	t.Helper()
	req := mockCreateStackRequestWithSecurityContext(method, "/stacks/"+path, strings.NewReader(body))
	req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: 1}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, status, w.Code, w.Body.String())
	var stack portainer.Stack
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &stack))
	}
	return stack
}

func TestInstallStackSaveAndDelete(t *testing.T) {
	for _, kind := range []string{"standalone", "swarm"} {
		t.Run(kind, func(t *testing.T) {
			h := installHandler(t)
			stack := installRequest(t, h, "POST", "create/"+kind+"/string?endpointId=1&skipDeployment=true",
				`{"Name":"sample","SwarmID":"cluster","StackFileContent":"services: {}","Env":[{"name":"test","value":"hello"}]}`, 200)
			require.Equal(t, portainer.StackStatusInstalled, stack.Status)
			require.Empty(t, stack.DeploymentStatus)
			require.NotNil(t, stack.ResourceControl)
			require.Len(t, stack.Env, 1)
			require.FileExists(t, filepath.Join(stack.ProjectPath, stack.EntryPoint))
			updated := installRequest(t, h, "PUT", "1?endpointId=1", `{"StackFileContent":"services: {web: {image: nginx}}"}`, 200)
			require.Equal(t, portainer.StackStatusInstalled, updated.Status)
			content, err := os.ReadFile(filepath.Join(stack.ProjectPath, stack.EntryPoint))
			require.NoError(t, err)
			require.Contains(t, string(content), "nginx")
			installRequest(t, h, "POST", "1/stop?endpointId=1", "", 409)
			installRequest(t, h, "DELETE", "1?endpointId=1", "", 204)
			require.NoDirExists(t, stack.ProjectPath)
			_, err = h.DataStore.Stack().Read(stack.ID)
			require.True(t, h.DataStore.IsErrObjectNotFound(err))
		})
	}
}

func TestInstallGitStack(t *testing.T) {
	for _, pull := range []bool{false, true} {
		name := "deploy saved checkout"
		if pull {
			name = "pull then deploy"
		}
		t.Run(name, func(t *testing.T) {
			h := installHandler(t)
			stack := installRequest(t, h, "POST", "create/standalone/repository?endpointId=1&skipDeployment=true",
				`{"Name":"git-test","RepositoryURL":"https://example.com/demo.git","RepositoryReferenceName":"refs/heads/main","AutoUpdate":{"Webhook":"d41b3116-0d66-428b-a924-92aa7d9d80b4"}}`, 200)
			require.Equal(t, portainer.StackStatusInstalled, stack.Status)
			require.NotNil(t, stack.GitConfig)
			require.Equal(t, "first", stack.GitConfig.ConfigHash)
			require.NoError(t, deployments.RedeployWhenChanged(t.Context(), stack.ID, nil, h.DataStore, nil, nil))
			installRequest(t, h, "POST", "webhooks/"+stack.AutoUpdate.Webhook, "", 409)
			h.GitService = installGitService{testhelpers.NewGitService(nil, "second")}
			updated := installRequest(t, h, "PUT", "1/git/redeploy?endpointId=1", `{"SkipDeployment":true}`, 200)
			require.Equal(t, portainer.StackStatusInstalled, updated.Status)
			require.Equal(t, "second", updated.GitConfig.ConfigHash)
			require.Nil(t, updated.CurrentDeploymentInfo)
			h.GitService = installGitService{testhelpers.NewGitService(nil, "third")}
			h.StackDeployer = &stubStackDeployer{}
			var deploying portainer.Stack
			wantHash := "second"
			if pull {
				deploying = installRequest(t, h, "PUT", "1/git/redeploy?endpointId=1", "{}", 200)
				wantHash = "third"
			} else {
				deploying = installRequest(t, h, "POST", "1/start?endpointId=1", "", 200)
			}
			require.Equal(t, portainer.StackStatusDeploying, deploying.Status)
			require.Equal(t, portainer.StackStatusInstalled, deploying.DeploymentStartStatus)
			require.Eventually(t, func() bool {
				saved, err := h.DataStore.Stack().Read(stack.ID)
				return err == nil && saved.Status == portainer.StackStatusActive && !saved.AwaitingFirstDeployment && saved.CurrentDeploymentInfo != nil && saved.CurrentDeploymentInfo.ConfigHash == wantHash
			}, 3*time.Second, 10*time.Millisecond)
			installRequest(t, h, "PUT", "1/git/redeploy?endpointId=1", `{"SkipDeployment":true}`, 409)
			installRequest(t, h, "PUT", "1?endpointId=1&skipDeployment=true", `{"StackFileContent":"services: {}"}`, 409)
		})
	}
}

func TestInstallUpload(t *testing.T) {
	for _, kind := range []string{"swarm", "standalone"} {
		t.Run(kind, func(t *testing.T) {
			h := installHandler(t)
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			require.NoError(t, form.WriteField("Name", "sample"))
			require.NoError(t, form.WriteField("SwarmID", "cluster"))
			part, err := form.CreateFormFile("file", "compose.yml")
			require.NoError(t, err)
			_, err = part.Write([]byte("services: {}"))
			require.NoError(t, err)
			require.NoError(t, form.Close())
			req := mockCreateStackRequestWithSecurityContext("POST", "/stacks/create/"+kind+"/file?endpointId=1&skipDeployment=true", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: 1})))
			require.Equal(t, 200, w.Code, w.Body.String())
			stack, err := h.DataStore.Stack().Read(1)
			require.NoError(t, err)
			require.Equal(t, portainer.StackStatusInstalled, stack.Status)
			require.FileExists(t, filepath.Join(stack.ProjectPath, stack.EntryPoint))
		})
	}
}

type failedHashLookup struct{ installGitService }

func (failedHashLookup) LatestCommitID(context.Context, string, string, string, string, bool) (string, error) {
	return "", errors.New("cannot read hash")
}

func TestInstallGitFailedPullPreservesCheckout(t *testing.T) {
	h := installHandler(t)
	stack := installRequest(t, h, "POST", "create/swarm/repository?endpointId=1&skipDeployment=true",
		`{"Name":"sample","SwarmID":"cluster","RepositoryURL":"https://example.com/demo.git","RepositoryReferenceName":"refs/heads/main","ComposeFile":"docker-compose.yml"}`, 200)
	require.Equal(t, portainer.StackStatusInstalled, stack.Status)
	marker := filepath.Join(stack.ProjectPath, "original")
	require.NoError(t, os.WriteFile(marker, []byte("original checkout"), 0600))
	h.GitService = failedHashLookup{installGitService{testhelpers.NewGitService(nil, "")}}
	installRequest(t, h, "PUT", "1/git/redeploy?endpointId=1", `{"SkipDeployment":true}`, 500)
	require.FileExists(t, marker)
	saved, err := h.DataStore.Stack().Read(stack.ID)
	require.NoError(t, err)
	require.Equal(t, portainer.StackStatusInstalled, saved.Status)
}

func TestInstallRejectsAmbiguousOptionsAndCollisions(t *testing.T) {
	h := installHandler(t)
	const body = `{"Name":"sample","SwarmID":"cluster","StackFileContent":"services: {}"}`
	installRequest(t, h, "POST", "create/standalone/string?endpointId=1&skipDeployment=yes", body, 400)
	installRequest(t, h, "POST", "create/kubernetes/string?endpointId=1&skipDeployment=true", body, 400)
	stack := installRequest(t, h, "POST", "create/swarm/string?endpointId=1&skipDeployment=true", body, 200)
	installRequest(t, h, "POST", "create/standalone/string?endpointId=1&skipDeployment=true", body, 409)
	require.FileExists(t, filepath.Join(stack.ProjectPath, stack.EntryPoint))
}

type blockingInstallDeployer struct {
	stubStackDeployer
	release chan struct{}
}

func (d *blockingInstallDeployer) DeployComposeStack(ctx context.Context, _ *portainer.Stack, _ *portainer.Endpoint, _ []portainer.Registry, _, _, _ bool) error {
	select {
	case <-d.release:
		return errors.New("deployment failed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestInstalledStackProtectsFirstDeployment(t *testing.T) {
	h := installHandler(t)
	stack := installRequest(t, h, "POST", "create/standalone/repository?endpointId=1&skipDeployment=true",
		`{"Name":"sample","RepositoryURL":"https://example.com/demo.git","RepositoryReferenceName":"refs/heads/main","AutoUpdate":{"Webhook":"d41b3116-0d66-428b-a924-92aa7d9d80b4"}}`, 200)
	release := make(chan struct{}, 1)
	defer close(release)
	h.StackDeployer = &blockingInstallDeployer{release: release}
	installRequest(t, h, "POST", "1/start?endpointId=1", "", 200)
	installRequest(t, h, "POST", "1/start?endpointId=1", "", 409)
	installRequest(t, h, "DELETE", "1?endpointId=1", "", 409)
	installRequest(t, h, "PUT", "1/git/redeploy?endpointId=1", `{"SkipDeployment":true}`, 409)
	release <- struct{}{}
	require.Eventually(t, func() bool {
		saved, err := h.DataStore.Stack().Read(stack.ID)
		return err == nil && saved.Status == portainer.StackStatusError && saved.AwaitingFirstDeployment
	}, 3*time.Second, 10*time.Millisecond)
	installRequest(t, h, "POST", "webhooks/"+stack.AutoUpdate.Webhook, "", 409)
	require.NoError(t, deployments.RedeployWhenChanged(t.Context(), stack.ID, nil, h.DataStore, nil, nil))
}

func TestInstallChangingGitReferenceRequiresPull(t *testing.T) {
	h := installHandler(t)
	installRequest(t, h, "POST", "create/standalone/repository?endpointId=1&skipDeployment=true",
		`{"Name":"sample","RepositoryURL":"https://example.com/demo.git","RepositoryReferenceName":"refs/heads/main"}`, 200)
	settings := installRequest(t, h, "POST", "1/git?endpointId=1",
		`{"RepositoryReferenceName":"refs/heads/staging"}`, 200)
	require.Empty(t, settings.GitConfig.ConfigHash)
	require.Nil(t, settings.CurrentDeploymentInfo)
	installRequest(t, h, "POST", "1/start?endpointId=1", "", 409)
	pulled := installRequest(t, h, "PUT", "1/git/redeploy?endpointId=1", `{"SkipDeployment":true}`, 200)
	require.NotEmpty(t, pulled.GitConfig.ConfigHash)
	require.Equal(t, "refs/heads/staging", pulled.GitConfig.ReferenceName)
	require.Equal(t, portainer.StackStatusInstalled, pulled.Status)
}
