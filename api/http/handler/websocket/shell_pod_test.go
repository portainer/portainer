package websocket

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/agentsign"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// newWebsocketTestHandler builds a websocket Handler backed by a test store with a single
// Kubernetes environment (ID 2) and a real bouncer, returning both the handler and that
// endpoint so callers can grant access via its UserAccessPolicies. KubernetesClientFactory is
// left nil so any handler that proceeds past authorization trips a clear panic. Shared by the
// exec/attach/pod/kubernetes-shell L2 tests (BE-13027).
func newWebsocketTestHandler(t *testing.T) (*Handler, *portainer.Endpoint) {
	t.Helper()

	_, store := datastore.MustNewTestStore(t, true, false)

	endpoint := &portainer.Endpoint{
		ID:      2,
		Name:    "target-env",
		Type:    portainer.AgentOnKubernetesEnvironment,
		GroupID: 1,
	}
	require.NoError(t, store.Endpoint().Create(endpoint))

	bouncer := security.NewRequestBouncer(t.Context(), store, nil, nil)

	handler := &Handler{
		DataStore:      store,
		requestBouncer: bouncer,
		// KubernetesClientFactory intentionally left nil.
	}

	return handler, endpoint
}

// TestWebsocketShellPodExec_deniesUnauthorizedEndpoint asserts a non-admin with no access
// policy on the environment is rejected with 403 — the environment-access (L2) gate (BE-13027).
func TestWebsocketShellPodExec_deniesUnauthorizedEndpoint(t *testing.T) {
	handler, _ := newWebsocketTestHandler(t)

	user := &portainer.User{Username: "restricted", Role: portainer.StandardUserRole}
	err := handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		return tx.User().Create(user)
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/websocket/kubernetes-shell?endpointId=2", nil)
	req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Role: portainer.StandardUserRole}))

	handlerErr := handler.websocketShellPodExec(httptest.NewRecorder(), req)

	require.NotNil(t, handlerErr, "expected an authorization error for a denied environment")
	assert.Equal(t, http.StatusForbidden, handlerErr.StatusCode)
}

// TestWebsocketShellPodExec_allowsAuthorizedEndpoint asserts an admin passes authorization and
// reaches the nil KubernetesClientFactory (panic proves auth did not block the request) (BE-13027).
func TestWebsocketShellPodExec_allowsAuthorizedEndpoint(t *testing.T) {
	handler, _ := newWebsocketTestHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/websocket/kubernetes-shell?endpointId=2", nil)
	req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: 1, Role: portainer.AdministratorRole}))

	assert.Panics(t, func() {
		_ = handler.websocketShellPodExec(httptest.NewRecorder(), req)
	})
}

// TestSetPodExecTarget_overridesCallerSuppliedParams asserts the shell path stamps the
// server-owned shell pod coordinates over any caller-supplied namespace/podName/containerName/
// command, so the agent's first-occurrence read cannot be redirected at another pod (C9S-353).
func TestSetPodExecTarget_overridesCallerSuppliedParams(t *testing.T) {
	u, err := url.Parse("/websocket/kubernetes-shell?endpointId=2&namespace=victim-ns&podName=victim&containerName=victim&command=cat+%2Fsecret")
	require.NoError(t, err)

	shellPod := &portainer.KubernetesShellPod{
		Namespace:        "portainer",
		PodName:          "portainer-pod-kubectl-shell-abc123",
		ContainerName:    "kubectl-shell-container",
		ShellExecCommand: "env TERM=xterm-256color /bin/bash",
	}

	setPodExecTarget(u, shellPod)

	q := u.Query()
	assert.Equal(t, []string{shellPod.Namespace}, q["namespace"])
	assert.Equal(t, []string{shellPod.PodName}, q["podName"])
	assert.Equal(t, []string{shellPod.ContainerName}, q["containerName"])
	assert.Equal(t, []string{shellPod.ShellExecCommand}, q["command"])
	assert.Equal(t, "2", q.Get("endpointId"))

	// The agent reads these with request.RetrieveQueryParameter (first occurrence); it must
	// now see the server's values, not the caller's.
	req := httptest.NewRequest(http.MethodGet, "/websocket/pod?"+u.RawQuery, nil)
	for name, want := range map[string]string{
		"namespace":     shellPod.Namespace,
		"podName":       shellPod.PodName,
		"containerName": shellPod.ContainerName,
		"command":       shellPod.ShellExecCommand,
	} {
		got, err := request.RetrieveQueryParameter(req, name, false)
		require.NoError(t, err)
		assert.Equalf(t, want, got, "agent read of %q must be the server value", name)
	}
}

// TestWebsocketShellPodExec_allowsAuthorizedNonAdmin asserts a non-admin granted environment
// access passes authorization (reaching the nil client and panicking). CE has no operation-level
// (L3) layer, so environment access is the only gate (BE-13027).
func TestWebsocketShellPodExec_allowsAuthorizedNonAdmin(t *testing.T) {
	handler, endpoint := newWebsocketTestHandler(t)

	user := &portainer.User{Username: "standard", Role: portainer.StandardUserRole}
	err := handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		if err := tx.User().Create(user); err != nil {
			return err
		}
		// Access is by membership; the access policy's role is irrelevant to the CE access decision.
		endpoint.UserAccessPolicies = portainer.UserAccessPolicies{user.ID: {}}
		return tx.Endpoint().UpdateEndpoint(endpoint.ID, endpoint)
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/websocket/kubernetes-shell?endpointId=2", nil)
	req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Role: portainer.StandardUserRole}))

	assert.Panics(t, func() {
		_ = handler.websocketShellPodExec(httptest.NewRecorder(), req)
	})
}

// The kubectl shell handshake reaches the agent with a signed reason over the
// shell pod target the server pinned in the query, so the agent can verify
// exactly what it received. An administrator's shell pod runs as the
// cluster-admin service account, which the agent never allows for a
// kubectl-shell reason, so it is sent as an administrator's request.
func TestWebsocketShellPodExec_signsTheReasonOverThePinnedTarget(t *testing.T) {
	fips.InitFIPS(false)

	tests := []struct {
		name           string
		role           portainer.UserRole
		serviceAccount string
		want           agentsign.Reason
	}{
		{"administrator", portainer.AdministratorRole, "portainer-sa-clusteradmin", agentsign.ReasonAdmin},
		{"standard user", portainer.StandardUserRole, cli.UserServiceAccountName(1, "test"), agentsign.ReasonKubectlShell},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertShellHandshake(t, tt.role, tt.serviceAccount, tt.want)
		})
	}
}

func assertShellHandshake(t *testing.T, role portainer.UserRole, serviceAccount string, want agentsign.Reason) {
	t.Helper()

	handler, endpoint := newWebsocketTestHandler(t)

	signatureService := testhelpers.NewSignatureService(t)
	publicKey := decodePublicKey(t, signatureService.EncodedPublicKey())

	type handshake struct {
		podName string
		reason  agentsign.Reason
		err     error
		token   []string
	}
	received := make(chan handshake, 1)

	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reason, err := agentsign.Verify(r, nil, publicKey)
		received <- handshake{
			podName: r.URL.Query().Get("podName"),
			reason:  reason,
			err:     err,
			token:   r.Header.Values(portainer.PortainerAgentKubernetesSATokenHeader),
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer agent.Close()

	const shellPodName = "kubectl-shell-test"

	clientset := kfake.NewClientset(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: serviceAccount, Namespace: "portainer"}})
	clientset.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		pod := action.(k8stesting.CreateAction).GetObject().(*corev1.Pod)
		pod.Name = shellPodName
		pod.Status.Phase = corev1.PodRunning

		return false, nil, nil
	})

	handler.SignatureService = signatureService
	handler.KubernetesClientFactory = cli.NewTestClientFactory(endpoint.ID, cli.NewTestKubeClient(clientset))

	user := &portainer.User{ID: 1, Username: "shell-user", Role: role}
	err := handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		if err := tx.User().Create(user); err != nil {
			return err
		}
		endpoint.URL = strings.TrimPrefix(agent.URL, "http://")
		endpoint.UserAccessPolicies = portainer.UserAccessPolicies{user.ID: {}}

		return tx.Endpoint().UpdateEndpoint(endpoint.ID, endpoint)
	})
	require.NoError(t, err)

	// A caller-supplied target must not survive into the signed handshake.
	req := httptest.NewRequest(http.MethodGet, "/websocket/kubernetes-shell?endpointId=2&podName=kube-apiserver&namespace=kube-system", nil)
	req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: role}))

	require.Nil(t, handler.websocketShellPodExec(httptest.NewRecorder(), req))

	got := <-received
	require.NoError(t, got.err)
	assert.Equal(t, want, got.reason)
	assert.Equal(t, shellPodName, got.podName)
	assert.Empty(t, got.token)
}

func decodePublicKey(t *testing.T, encoded string) *ecdsa.PublicKey {
	t.Helper()

	der, err := hex.DecodeString(encoded)
	require.NoError(t, err)

	key, err := x509.ParsePKIXPublicKey(der)
	require.NoError(t, err)

	publicKey, ok := key.(*ecdsa.PublicKey)
	require.True(t, ok)

	return publicKey
}
