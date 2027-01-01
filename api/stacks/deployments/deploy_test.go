package deployments

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/crypto"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/datastore"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/portainer/portainer/pkg/libhttp/response"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const localhostCert = `-----BEGIN CERTIFICATE-----
MIIEOjCCAiKgAwIBAgIRALg8rJET2/9LjKSxHj0dQhYwDQYJKoZIhvcNAQELBQAw
FzEVMBMGA1UEAxMMUG9ydGFpbmVyIENBMB4XDTIzMTAxMTE5NDcxMVoXDTI1MDQx
MTE5NTM0MVowFDESMBAGA1UEAxMJbG9jYWxob3N0MIIBIjANBgkqhkiG9w0BAQEF
AAOCAQ8AMIIBCgKCAQEAx4nNGiwcCqUCxZyVLIHqvjTy20ZtZDVCedssTv1W5tmz
YqOIYGaW3CqzlRn6vBHu9bMHXef4+XfS0igKBn76MAKn5IcTccIWIal+5jq48pI3
c2FzQ3qNujX2zqZPjAjhJnVeVCP3kJu4wUtuubswLPBVLdktGa6EkL+8nu6o0Phw
6scV6s3gUmQk5/lpH4FIff8M7NAdTOxiFImQ1M0vplKtaEeiCnskpgyI8CbZl7X0
38Pu178W3+LqB7N4iMy2gKnBwjsXzw/+1dfUGkKjYdDBD+kNEKrQ4dwkjkrkQVdt
Z+GN26NvXHoeeyX/MLnVgdLbiIjvsf0DDIhabKqTcwIDAQABo4GDMIGAMA4GA1Ud
DwEB/wQEAwIDuDAdBgNVHSUEFjAUBggrBgEFBQcDAQYIKwYBBQUHAwIwHQYDVR0O
BBYEFPCefmK5Szzlfs8FRCa5+kRCIEWuMB8GA1UdIwQYMBaAFKZZ074SR/ajD3zE
gxpLGRvFT3XAMA8GA1UdEQQIMAaHBH8AAAEwDQYJKoZIhvcNAQELBQADggIBABcQ
/WPSUpuQvrcVBsmIlOMz74cDZYuIDls/mAcB/yP3mm+oWlO0qvH/F/BMs1P/bkgj
fByQZq8Zmi6/TEZNlGvW7KGx077VxDKi8jd1jL3gLDPmkFjYuGeIWQusgxBu1y3m
0WoTTqnkoism1mzV/dgNwrm3YQIV4H/fi9EEdQSm0UFRTKSAGBkwS7N2pmNb5yQO
U8glFpyznCv4evDJbs/JUUXKYExgFFhWUd25P7iBRLXg/BFfqdSTiUGUj/Msz0pO
Evqmq78eIiXjyyKSxzve6/mEIeq6AE3AC9zH+fwTd6Mhp+T2P/S/iO4EU19IMR4m
sbNBd6h/3GvRekO1KbqQ42awuMnxvWT0NVclSxiU1lMpAmRmk/w9z7wB3r4n7oh4
iiOTl5VSw1UBkcLDOJw+HB/FU2PdVFfIJKRfjLCZOGrcJX9vEcz7dYGpB5HrdqOc
/8q5j1g6f/pGE+20HITrtz6ChguETzqw5dLNeKeolC6bVH8yEtmpnP2n8VPnT9Di
V+hnONcJ+wd/dkBqabGr7LPG24Kj1F2Zp3CDDvJA94FaEsgaLfSg3JD+43uRCOWM
RuqU8bGuhQRqilR2dSIOrFaW2+MeUHsb24cUn/pkHqKpSg+RBEnf6QfGDlIgqYEl
19f/HFVBc/a8lM/D81lMyDbjQ9zH4LDYj4ipBbkL
-----END CERTIFICATE-----`

const localhostKey = `-----BEGIN RSA PRIVATE KEY-----
MIIEpAIBAAKCAQEAx4nNGiwcCqUCxZyVLIHqvjTy20ZtZDVCedssTv1W5tmzYqOI
YGaW3CqzlRn6vBHu9bMHXef4+XfS0igKBn76MAKn5IcTccIWIal+5jq48pI3c2Fz
Q3qNujX2zqZPjAjhJnVeVCP3kJu4wUtuubswLPBVLdktGa6EkL+8nu6o0Phw6scV
6s3gUmQk5/lpH4FIff8M7NAdTOxiFImQ1M0vplKtaEeiCnskpgyI8CbZl7X038Pu
178W3+LqB7N4iMy2gKnBwjsXzw/+1dfUGkKjYdDBD+kNEKrQ4dwkjkrkQVdtZ+GN
26NvXHoeeyX/MLnVgdLbiIjvsf0DDIhabKqTcwIDAQABAoIBAQCqSP6BPG195A52
iEeCISksw9ERsou+fflKNvIcQvV7swP0xOyooERUhhiVwQMKpx9QDUXXLRV8CHch
JExR+OEYQdv4GhJM/b6XYafLYQfe80thKyQLzTXQWSdUeffe4OEMShODKOKoRUyp
oO9Qj9/wKfX3V6S2iwnU4dxdofztv+YP9rYQyjnhKbv/9OfeCp2Pb9eFKKRsA+QQ
xneDz1+wr8ToTuiTn8HBPNSeSAKvhzXuzyluI7VAetRloNgCtumrA9kpVbW2cDgE
Gk0q3RY125ejFELQO/cOJFuBsqoJlvPxzg8/vHyfyF9hFMqbqvcUw2e1eqHpnJd5
dP4+ZGYZAoGBAOOFuPXMLBts0rN9mfNbVfx36H+aOCL77SafZvWm0D+rH69QN3/q
/ZSWQEjwH5Tzn1e+NVcl/Um2vL/dIyEGBklXQ7yAyJo25gpEOD/rt1U94HKzMOwy
yKtsKghRAOx0piie7ORS6MGbEOQxU3/1Eg1uvd0qoSnALqJ/le75QpFXAoGBAOCD
aZQTszzDddr1cFPzLyqjIGJWfPcDYSONXVcCeQmhvC7mkfw9SWdIfku7JbdNgFYq
ZAAU0klsLX0lEe8f4A12FnHNylKoxmTWdE3wWPptejdA1KUgzt/2kNljgOMFuY0Q
rlCEW/Jabrg5aFMwVVG8bHLZR0xalfniDvXLvnFFAoGACdztJLKiIto31BIYz2Th
OF2WVZnA3ztej3MPioydsHThnb7zePcd4QgWZ1MJe3KIMMyNEWcTMNPcINEcSb0y
HpHK3OwURiMlG8LTUWoNe4OALFi6QTL+YfgBZnTkflucLFyfVlKFxobLV6kPvpdI
Hg7z6heD/wRWwTKYtFBX42cCgYBIeoQJ9rYlRqB0eEm0AEzYweLBfFRJVgD0/j0E
ytqSPnFG3s6AFLTur9t9zUPmwhFNP9Aaqp4cb9zbiq0YejzVe6rRQHMxbiTmBslz
I8VFyzPqRHahfE7sxGeMlm/UWlPFc34ipigcvA8EUBwaxv60LVUBWp2Gy7OhANZ9
iTHI1QKBgQCdHFj9dnbpaEHA426CoaPsyj5cv2nBLRf8p1cs71sq+qQOGlGJfajm
L9x22ol5c5rToZa1qKSnSdSDCud298MyRujMUy2UcUKHeNs3MK9AT41sDv266I7b
vJUUCFYm8+9p6gTVOcoMit+eGSwa81PCPEs1TnU1PV/PaDFeUhn/mg==
-----END RSA PRIVATE KEY-----`

var adminUserContext = source.InsecureNewAdminContext()

type noopDeployer struct{}

func (s noopDeployer) GetDockerClientFactory() *dockerclient.ClientFactory {
	return nil
}

// without unpacker
func (s noopDeployer) DeploySwarmStack(_ context.Context, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry, prune, pullImage bool) error {
	return nil
}

func (s noopDeployer) DeployComposeStack(_ context.Context, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry, prune, forcePullImage, forceRecreate bool) error {
	return nil
}

func (s noopDeployer) UndeployComposeStack(_ context.Context, stack *portainer.Stack, endpoint *portainer.Endpoint) error {
	return nil
}

func (s noopDeployer) DeployKubernetesStack(_ context.Context, stack *portainer.Stack, endpoint *portainer.Endpoint, user *portainer.User) error {
	return nil
}

// with unpacker
func (s noopDeployer) DeployRemoteComposeStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry, prune, forcePullImage, forceRecreate bool) error {
	return nil
}
func (s noopDeployer) UndeployRemoteComposeStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint) error {
	return nil
}
func (s noopDeployer) StartRemoteComposeStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry) error {
	return nil
}
func (s noopDeployer) StopRemoteComposeStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint) error {
	return nil
}
func (s noopDeployer) DeployRemoteSwarmStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry, prune, pullImage bool) error {
	return nil
}
func (s noopDeployer) UndeployRemoteSwarmStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint) error {
	return nil
}
func (s noopDeployer) StartRemoteSwarmStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry) error {
	return nil
}
func (s noopDeployer) StopRemoteSwarmStack(_ context.Context, userId portainer.UserID, stack *portainer.Stack, endpoint *portainer.Endpoint) error {
	return nil
}

func agentServer(t *testing.T) string {
	h := http.NewServeMux()

	h.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(portainer.PortainerAgentHeader, "v2.19.0")
		w.Header().Set(portainer.HTTPResponseAgentPlatform, strconv.Itoa(int(portainer.AgentPlatformDocker)))

		_ = response.Empty(w)
	})

	cert, err := tls.X509KeyPair([]byte(localhostCert), []byte(localhostKey))
	require.NoError(t, err)

	tlsConfig := crypto.CreateTLSConfiguration(false)
	tlsConfig.Certificates = []tls.Certificate{cert}

	l, err := tls.Listen("tcp", "127.0.0.1:0", tlsConfig)
	require.NoError(t, err)

	s := &http.Server{
		Handler: h,
	}

	errCh := make(chan error)
	go func() {
		errCh <- s.Serve(l)
	}()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		require.NoError(t, s.Shutdown(ctx))
		require.ErrorIs(t, <-errCh, http.ErrServerClosed)
	})

	return "http://" + l.Addr().String()
}

func Test_redeployWhenChanged_FailsWhenCannotFindStack(t *testing.T) {
	t.Parallel()
	_, store := datastore.MustNewTestStore(t, false, true)

	err := RedeployWhenChanged(t.Context(), 1, nil, store, nil, nil)
	require.Error(t, err)
	assert.Truef(t, strings.HasPrefix(err.Error(), "failed to get the stack"), "it isn't an error we expected: %v", err.Error())
}

func Test_redeployWhenChanged_DoesNothingWhenNotAGitBasedStack(t *testing.T) {
	t.Parallel()
	_, store := datastore.MustNewTestStore(t, false, true)

	admin := &portainer.User{ID: 1, Username: "admin"}
	err := store.User().Create(admin)
	require.NoError(t, err, "error creating an admin")

	err = store.Stack().Create(&portainer.Stack{ID: 1, CreatedBy: "admin"})
	require.NoError(t, err, "failed to create a test stack")

	err = RedeployWhenChanged(t.Context(), 1, nil, store, testhelpers.NewGitService(nil, ""), nil)
	require.NoError(t, err)
}

func Test_redeployWhenChanged_DoesNothingWhenNoGitChanges(t *testing.T) {
	t.Parallel()
	_, store := datastore.MustNewTestStore(t, false, true)

	tmpDir := t.TempDir()

	admin := &portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	err := store.User().Create(admin)
	require.NoError(t, err, "error creating an admin")

	err = store.Endpoint().Create(&portainer.Endpoint{ID: 0})
	require.NoError(t, err, "error creating environment")

	src := &portainer.Source{
		Type: portainer.SourceTypeGit,
		Git: &gittypes.GitSource{
			URL: "url",
		},
	}
	err = store.Source().Create(adminUserContext, src)
	require.NoError(t, err, "failed to create source")

	wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: 2, Files: []portainer.ArtifactFile{{SourceID: src.ID}}}}}
	err = store.Workflow().Create(wf)
	require.NoError(t, err, "failed to create workflow")

	err = store.Stack().Create(&portainer.Stack{
		ID:          2,
		CreatedBy:   "admin",
		ProjectPath: tmpDir,
		WorkflowID:  wf.ID,
	})
	require.NoError(t, err, "failed to create a test stack")

	err = RedeployWhenChanged(t.Context(), 2, nil, store, testhelpers.NewGitService(nil, "oldHash"), nil)
	require.NoError(t, err)

	updatedSrc, err := store.Source().Read(adminUserContext, src.ID)
	require.NoError(t, err)
	require.Equal(t, portainer.SourceStatusHealthy, updatedSrc.Status)
	require.Empty(t, updatedSrc.StatusError)
	require.NotZero(t, updatedSrc.LastSync)
}

func Test_redeployWhenChanged_FailsWhenCannotClone(t *testing.T) {
	fips.InitFIPS(false)

	cloneErr := errors.New("failed to clone")
	_, store := datastore.MustNewTestStore(t, false, true)

	admin := &portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	err := store.User().Create(admin)
	require.NoError(t, err, "error creating an admin")

	err = store.Endpoint().Create(&portainer.Endpoint{
		ID:  0,
		URL: agentServer(t),
		TLSConfig: portainer.TLSConfiguration{
			TLS:           true,
			TLSSkipVerify: true,
		},
	})
	require.NoError(t, err, "error creating environment")

	src := &portainer.Source{
		Type: portainer.SourceTypeGit,
		Git: &gittypes.GitSource{
			URL: "url",
		},
	}
	err = store.Source().Create(adminUserContext, src)
	require.NoError(t, err, "failed to create source")

	wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{
		StackID: 3,
		Files:   []portainer.ArtifactFile{{SourceID: src.ID}},
	}}}
	err = store.Workflow().Create(wf)
	require.NoError(t, err, "failed to create workflow")

	err = store.Stack().Create(&portainer.Stack{
		ID:          3,
		CreatedBy:   "admin",
		WorkflowID:  wf.ID,
		ProjectPath: t.TempDir(),
	})
	require.NoError(t, err, "failed to create a test stack")

	err = RedeployWhenChanged(t.Context(), 3, nil, store, testhelpers.NewGitService(cloneErr, "newHash"), nil)
	require.Error(t, err)
	require.ErrorIs(t, err, cloneErr, "should failed to clone but didn't, check test setup")

	updatedSrc, err := store.Source().Read(adminUserContext, src.ID)
	require.NoError(t, err)
	require.Equal(t, portainer.SourceStatusError, updatedSrc.Status)
	require.Contains(t, updatedSrc.StatusError, cloneErr.Error())
	require.Zero(t, updatedSrc.LastSync)
}

func setupRedeployStore(t *testing.T, stackType portainer.StackType, stackID portainer.StackID) (dataservices.DataStore, portainer.StackID) {
	t.Helper()

	_, store := datastore.MustNewTestStore(t, false, true)
	tmpDir := t.TempDir()

	err := store.Endpoint().Create(&portainer.Endpoint{ID: 1})
	require.NoError(t, err, "error creating environment")

	username := "user"
	err = store.User().Create(&portainer.User{Username: username, Role: portainer.AdministratorRole})
	require.NoError(t, err, "error creating a user")

	src := &portainer.Source{
		Type: portainer.SourceTypeGit,
		Git: &gittypes.GitSource{
			URL: "url",
		},
	}
	err = store.Source().Create(adminUserContext, src)
	require.NoError(t, err, "failed to create source")

	wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: stackID, Files: []portainer.ArtifactFile{{SourceID: src.ID}}}}}
	err = store.Workflow().Create(wf)
	require.NoError(t, err, "failed to create workflow")

	err = store.Stack().Create(&portainer.Stack{
		ID:          stackID,
		EndpointID:  1,
		ProjectPath: tmpDir,
		UpdatedBy:   username,
		WorkflowID:  wf.ID,
		Type:        stackType,
	})
	require.NoError(t, err, "failed to create a test stack")

	return store, stackID
}

func Test_redeployWhenChanged_DockerComposeStack(t *testing.T) {
	t.Parallel()

	store, stackID := setupRedeployStore(t, portainer.DockerComposeStack, 4)

	err := RedeployWhenChanged(t.Context(), stackID, noopDeployer{}, store, testhelpers.NewGitService(nil, "newHash"), nil)
	require.NoError(t, err)
}

func Test_redeployWhenChanged_DockerSwarmStack(t *testing.T) {
	t.Parallel()

	store, stackID := setupRedeployStore(t, portainer.DockerSwarmStack, 5)

	err := RedeployWhenChanged(t.Context(), stackID, noopDeployer{}, store, testhelpers.NewGitService(nil, "newHash"), nil)
	require.NoError(t, err)
}

func Test_redeployWhenChanged_KubernetesStack(t *testing.T) {
	t.Parallel()

	store, stackID := setupRedeployStore(t, portainer.KubernetesStack, 6)

	err := RedeployWhenChanged(t.Context(), stackID, noopDeployer{}, store, testhelpers.NewGitService(nil, "newHash"), nil)
	require.NoError(t, err)
}

func Test_redeployWhenChanged_InactiveStack(t *testing.T) {
	t.Parallel()

	store, stackID := setupRedeployStore(t, portainer.DockerComposeStack, 10)

	err := store.UpdateTx(func(tx dataservices.DataStoreTx) error {
		stack, err := tx.Stack().Read(stackID)
		if err != nil {
			return err
		}

		stack.Status = portainer.StackStatusInactive
		stack.AutoUpdate = &portainer.AutoUpdateSettings{Webhook: "webhook-id"}

		return tx.Stack().Update(stackID, stack)
	})
	require.NoError(t, err)

	stackStatus := func() (portainer.StackStatus, error) {
		var stack *portainer.Stack
		err := store.ViewTx(func(tx dataservices.DataStoreTx) error {
			var err error
			stack, err = tx.Stack().Read(stackID)

			return err
		})
		if err != nil {
			return 0, err
		}

		return stack.Status, nil
	}

	// Polling skips inactive stacks even when they have a webhook
	err = RedeployWhenChanged(t.Context(), stackID, noopDeployer{}, store, testhelpers.NewGitService(nil, "newHash"), nil)
	require.NoError(t, err)

	status, err := stackStatus()
	require.NoError(t, err)
	require.Equal(t, portainer.StackStatusInactive, status)

	// Webhooks redeploy inactive stacks in the background
	err = RedeployWhenChangedFromWebhook(t.Context(), stackID, noopDeployer{}, store, testhelpers.NewGitService(nil, "newHash"), nil)
	require.NoError(t, err)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		status, err := stackStatus()
		require.NoError(c, err)
		assert.Equal(c, portainer.StackStatusActive, status)
	}, 5*time.Second, 10*time.Millisecond)
}

type failingDeployer struct {
	noopDeployer
	deployErr error
}

func (f failingDeployer) DeployKubernetesStack(_ context.Context, stack *portainer.Stack, endpoint *portainer.Endpoint, user *portainer.User) error {
	return f.deployErr
}

func Test_redeployWhenChanged_KubernetesStack_DeployFailure_DoesNotAdvanceArtifactHash(t *testing.T) {
	t.Parallel()

	store, stackID := setupRedeployStore(t, portainer.KubernetesStack, 7)
	deployErr := errors.New("failed to apply resources")

	err := RedeployWhenChanged(t.Context(), stackID, failingDeployer{deployErr: deployErr}, store, testhelpers.NewGitService(nil, "newHash"), nil)
	require.NoError(t, err, "a failed deploy is recorded on the stack, not returned as a scheduler error")

	var updated *portainer.Stack
	err = store.ViewTx(func(tx dataservices.DataStoreTx) error {
		var rerr error
		updated, rerr = tx.Stack().Read(stackID)
		return rerr
	})
	require.NoError(t, err)
	assert.Equal(t, portainer.StackStatusError, updated.Status)
	assert.Nil(t, updated.CurrentDeploymentInfo, "CurrentDeploymentInfo should stay at its pre-attempt value (nil here) since nothing was actually deployed")

	workflows, err := store.Workflow().ReadAll()
	require.NoError(t, err)
	require.Len(t, workflows, 1)
	require.Len(t, workflows[0].Artifacts, 1)
	require.Len(t, workflows[0].Artifacts[0].Files, 1)
	assert.Empty(t, workflows[0].Artifacts[0].Files[0].Hash, "artifact hash should stay at its old value (empty, in this fixture) since the deploy failed - the UI's git banner reads this field")
}

type stubSwarmStackManager struct {
	portainer.SwarmStackManager

	running map[portainer.StackID]bool
	errs    map[portainer.StackID]error
}

func (f *stubSwarmStackManager) CheckRunningStatus(_ context.Context, stack *portainer.Stack, _ *portainer.Endpoint) (bool, error) {
	if err, ok := f.errs[stack.ID]; ok {
		return false, err
	}

	return f.running[stack.ID], nil
}

func Test_ReconcileSwarmStackStatus(t *testing.T) {
	t.Parallel()

	newEndpoint := func(t *testing.T, store dataservices.DataStore, id portainer.EndpointID) {
		t.Helper()
		err := store.UpdateTx(func(tx dataservices.DataStoreTx) error {
			return tx.Endpoint().Create(&portainer.Endpoint{ID: id})
		})
		require.NoError(t, err, "error creating environment")
	}

	newSwarmStack := func(t *testing.T, store dataservices.DataStore, id portainer.StackID, endpointID portainer.EndpointID, stackType portainer.StackType, status portainer.StackStatus) *portainer.Stack {
		t.Helper()
		stack := &portainer.Stack{
			ID:         id,
			EndpointID: endpointID,
			Type:       stackType,
			Status:     status,
		}
		err := store.UpdateTx(func(tx dataservices.DataStoreTx) error {
			return tx.Stack().Create(stack)
		})
		require.NoError(t, err, "error creating stack")

		return stack
	}

	t.Run("flips a recovered errored swarm stack back to active", func(t *testing.T) {
		t.Parallel()
		_, store := datastore.MustNewTestStore(t, false, true)
		newEndpoint(t, store, 1)
		stack := newSwarmStack(t, store, 1, 1, portainer.DockerSwarmStack, portainer.StackStatusError)

		manager := &stubSwarmStackManager{running: map[portainer.StackID]bool{1: true}}

		err := ReconcileSwarmStackStatus(t.Context(), store, manager)
		require.NoError(t, err)

		result, err := store.Stack().Read(stack.ID)
		require.NoError(t, err)
		assert.Equal(t, portainer.StackStatusActive, result.Status)
		require.NotEmpty(t, result.DeploymentStatus)
		assert.Equal(t, portainer.StackStatusActive, result.DeploymentStatus[len(result.DeploymentStatus)-1].Status)
	})

	t.Run("leaves a still-failing swarm stack in the error state", func(t *testing.T) {
		t.Parallel()
		_, store := datastore.MustNewTestStore(t, false, true)
		newEndpoint(t, store, 1)
		stack := newSwarmStack(t, store, 1, 1, portainer.DockerSwarmStack, portainer.StackStatusError)

		manager := &stubSwarmStackManager{running: map[portainer.StackID]bool{1: false}}

		err := ReconcileSwarmStackStatus(t.Context(), store, manager)
		require.NoError(t, err)

		result, err := store.Stack().Read(stack.ID)
		require.NoError(t, err)
		assert.Equal(t, portainer.StackStatusError, result.Status)
	})

	t.Run("continues past a stack whose live check errors", func(t *testing.T) {
		t.Parallel()
		_, store := datastore.MustNewTestStore(t, false, true)
		newEndpoint(t, store, 1)
		stack := newSwarmStack(t, store, 1, 1, portainer.DockerSwarmStack, portainer.StackStatusError)

		manager := &stubSwarmStackManager{errs: map[portainer.StackID]error{1: errors.New("agent unreachable")}}

		err := ReconcileSwarmStackStatus(t.Context(), store, manager)
		require.NoError(t, err, "a single stack's check failing should not fail the whole reconcile pass")

		result, err := store.Stack().Read(stack.ID)
		require.NoError(t, err)
		assert.Equal(t, portainer.StackStatusError, result.Status, "status should be left untouched when the check itself failed")
	})

	t.Run("ignores stacks that aren't swarm stacks or aren't in the error state", func(t *testing.T) {
		t.Parallel()
		_, store := datastore.MustNewTestStore(t, false, true)
		newEndpoint(t, store, 1)
		composeStack := newSwarmStack(t, store, 1, 1, portainer.DockerComposeStack, portainer.StackStatusError)
		activeSwarmStack := newSwarmStack(t, store, 2, 1, portainer.DockerSwarmStack, portainer.StackStatusActive)

		manager := &stubSwarmStackManager{running: map[portainer.StackID]bool{1: true, 2: true}}

		err := ReconcileSwarmStackStatus(t.Context(), store, manager)
		require.NoError(t, err)

		result, err := store.Stack().Read(composeStack.ID)
		require.NoError(t, err)
		assert.Equal(t, portainer.StackStatusError, result.Status, "non-swarm stacks must not be touched")

		result, err = store.Stack().Read(activeSwarmStack.ID)
		require.NoError(t, err)
		assert.Equal(t, portainer.StackStatusActive, result.Status, "stacks that aren't in error must not be touched")
	})
}

func Test_getUserRegistries(t *testing.T) {
	t.Parallel()
	_, store := datastore.MustNewTestStore(t, false, true)

	endpointID := 123

	admin := &portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	err := store.User().Create(admin)
	require.NoError(t, err, "error creating an admin")

	user := &portainer.User{ID: 2, Username: "user", Role: portainer.StandardUserRole}
	err = store.User().Create(user)
	require.NoError(t, err, "error creating a user")

	team := portainer.Team{ID: 1}

	err = store.TeamMembership().Create(&portainer.TeamMembership{
		ID:     1,
		UserID: user.ID,
		TeamID: team.ID,
		Role:   portainer.TeamMember,
	})
	require.NoError(t, err)

	registryReachableByUser := portainer.Registry{
		ID:   1,
		Name: "registryReachableByUser",
		RegistryAccesses: portainer.RegistryAccesses{
			portainer.EndpointID(endpointID): {
				UserAccessPolicies: map[portainer.UserID]portainer.AccessPolicy{
					user.ID: {RoleID: portainer.RoleID(portainer.StandardUserRole)},
				},
			},
		},
	}
	err = store.Registry().Create(&registryReachableByUser)
	require.NoError(t, err, "couldn't create a registry")

	registryReachableByTeam := portainer.Registry{
		ID:   2,
		Name: "registryReachableByTeam",
		RegistryAccesses: portainer.RegistryAccesses{
			portainer.EndpointID(endpointID): {
				TeamAccessPolicies: map[portainer.TeamID]portainer.AccessPolicy{
					team.ID: {RoleID: portainer.RoleID(portainer.StandardUserRole)},
				},
			},
		},
	}
	err = store.Registry().Create(&registryReachableByTeam)
	require.NoError(t, err, "couldn't create a registry")

	registryRestricted := portainer.Registry{
		ID:   3,
		Name: "registryRestricted",
		RegistryAccesses: portainer.RegistryAccesses{
			portainer.EndpointID(endpointID): {
				UserAccessPolicies: map[portainer.UserID]portainer.AccessPolicy{
					user.ID + 100: {RoleID: portainer.RoleID(portainer.StandardUserRole)},
				},
			},
		},
	}
	err = store.Registry().Create(&registryRestricted)
	require.NoError(t, err, "couldn't create a registry")

	t.Run("admin should has access to all registries", func(t *testing.T) {
		registries, err := getUserRegistries(store, admin, portainer.EndpointID(endpointID))
		require.NoError(t, err)
		assert.ElementsMatch(t, []portainer.Registry{registryReachableByUser, registryReachableByTeam, registryRestricted}, registries)
	})

	t.Run("regular user has access to registries allowed to him and/or his team", func(t *testing.T) {
		registries, err := getUserRegistries(store, user, portainer.EndpointID(endpointID))
		require.NoError(t, err)
		assert.ElementsMatch(t, []portainer.Registry{registryReachableByUser, registryReachableByTeam}, registries)
	})
}

func Test_ValidateStackForUser_BindMountBlockedForNonAdmin(t *testing.T) {
	t.Parallel()

	fileService, err := filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)

	projectPath := t.TempDir()
	err = os.WriteFile(filesystem.JoinPaths(projectPath, "docker-compose.yml"), []byte("services:\n  web:\n    image: alpine\n    volumes:\n      - /:/host\n"), 0o600)
	require.NoError(t, err)

	stack := &portainer.Stack{Name: "evil", ProjectPath: projectPath, EntryPoint: "docker-compose.yml", Type: portainer.DockerComposeStack}
	endpoint := &portainer.Endpoint{ID: 1}
	user := &portainer.User{ID: 2, Role: portainer.StandardUserRole}
	admin := &portainer.User{ID: 1, Role: portainer.AdministratorRole}

	// A non-admin author is refused
	err = ValidateStackForUser(t.Context(), stack, endpoint, user, nil, noopDeployer{}, fileService)
	require.ErrorContains(t, err, "bind-mount disabled for non administrator users")

	// An admin author is not validated
	err = ValidateStackForUser(t.Context(), stack, endpoint, admin, nil, noopDeployer{}, fileService)
	require.NoError(t, err)

	// Without a file service a non-admin fails closed
	err = ValidateStackForUser(t.Context(), stack, endpoint, user, nil, noopDeployer{}, nil)
	require.Error(t, err)
}

type recordingDeployer struct {
	noopDeployer
	composeDeployed atomic.Bool
}

func (r *recordingDeployer) DeployComposeStack(ctx context.Context, stack *portainer.Stack, endpoint *portainer.Endpoint, registries []portainer.Registry, prune, forcePullImage, forceRecreate bool) error {
	r.composeDeployed.Store(true)

	return r.noopDeployer.DeployComposeStack(ctx, stack, endpoint, registries, prune, forcePullImage, forceRecreate)
}

func Test_redeployWhenChanged_NonAdminRestrictedComposeIsNotDeployed(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, false, true)

	fileService, err := filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)

	err = store.Endpoint().Create(&portainer.Endpoint{ID: 1})
	require.NoError(t, err)

	user := &portainer.User{Username: "user", Role: portainer.StandardUserRole}
	err = store.User().Create(user)
	require.NoError(t, err)

	userContext := source.NewUserContext(user, nil)

	src := &portainer.Source{Type: portainer.SourceTypeGit, Git: &gittypes.GitSource{URL: "url"}}
	err = store.Source().Create(userContext, src)
	require.NoError(t, err)

	wf := &portainer.Workflow{Artifacts: []portainer.Artifact{{StackID: 9, Files: []portainer.ArtifactFile{{SourceID: src.ID}}}}}
	err = store.Workflow().Create(wf)
	require.NoError(t, err)

	projectPath := t.TempDir()
	gitService := testhelpers.NewGitServiceWithClone("newHash", func(dst string) error {
		return os.WriteFile(filesystem.JoinPaths(dst, "docker-compose.yml"), []byte("services:\n  web:\n    image: alpine\n    privileged: true\n    volumes:\n      - /:/host\n"), 0o600)
	})

	err = store.Stack().Create(&portainer.Stack{
		ID:          9,
		EndpointID:  1,
		ProjectPath: projectPath,
		EntryPoint:  "docker-compose.yml",
		UpdatedBy:   user.Username,
		WorkflowID:  wf.ID,
		Type:        portainer.DockerComposeStack,
	})
	require.NoError(t, err)

	deployer := &recordingDeployer{}

	err = RedeployWhenChanged(t.Context(), 9, deployer, store, gitService, fileService)
	require.NoError(t, err)
	require.False(t, deployer.composeDeployed.Load(), "a restricted compose file must not reach the deployer")

	updated, err := store.Stack().Read(9)
	require.NoError(t, err)
	require.Equal(t, portainer.StackStatusError, updated.Status)
	require.NotEmpty(t, updated.DeploymentStatus)
	require.Contains(t, updated.DeploymentStatus[len(updated.DeploymentStatus)-1].Message, "bind-mount disabled for non administrator users")
}

type factoryDeployer struct {
	noopDeployer
}

func (factoryDeployer) GetDockerClientFactory() *dockerclient.ClientFactory {
	return dockerclient.NewClientFactory(nil, nil)
}

func Test_ValidateStackForUser_DockerClientCreationFails(t *testing.T) {
	t.Parallel()

	fileService, err := filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)

	stack := &portainer.Stack{Name: "s", ProjectPath: t.TempDir(), EntryPoint: "docker-compose.yml", Type: portainer.DockerComposeStack}
	endpoint := &portainer.Endpoint{ID: 1, Type: portainer.AzureEnvironment}
	user := &portainer.User{ID: 2, Role: portainer.StandardUserRole}

	// A failure to create the Docker client must fail closed
	err = ValidateStackForUser(t.Context(), stack, endpoint, user, nil, factoryDeployer{}, fileService)
	require.ErrorContains(t, err, "environment not supported")
}
