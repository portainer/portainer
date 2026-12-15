package cli

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/filesystem"
	"github.com/portainer/portainer/pkg/agentsign"
	"github.com/portainer/portainer/pkg/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

func TestClearUserClientCache(t *testing.T) {
	t.Parallel()
	factory, _ := NewClientFactory(nil, nil, nil, "", "", "")
	kcl := &KubeClient{}
	factory.endpointProxyClients.Set("12.1", kcl, 0)
	factory.endpointProxyClients.Set("12.12", kcl, 0)
	factory.endpointProxyClients.Set("12", kcl, 0)

	factory.ClearUserClientCache("12")

	if len(factory.endpointProxyClients.Items()) != 2 {
		t.Errorf("Incorrect clients cached after clearUserClientCache;\ngot=\n%d\nwant=\n%d", len(factory.endpointProxyClients.Items()), 2)
	}
	if _, ok := factory.GetProxyKubeClient("12", "12"); ok {
		t.Errorf("Expected not to find client cache for user after clear")
	}
}

func TestBuildLocalRestConfig(t *testing.T) {
	t.Run("uses the kubeconfig at DEV_KUBECONFIG_PATH when set", func(t *testing.T) {
		kubeconfigPath := filesystem.JoinPaths(t.TempDir(), "kubeconfig")
		require.NoError(t, os.WriteFile(kubeconfigPath, []byte(`
apiVersion: v1
kind: Config
clusters:
- name: local
  cluster:
    server: https://127.0.0.1:26443
    insecure-skip-tls-verify: true
contexts:
- name: local
  context:
    cluster: local
    user: local
current-context: local
users:
- name: local
  user:
    token: fake-token
`), 0o600))
		t.Setenv("DEV_KUBECONFIG_PATH", kubeconfigPath)

		config, err := buildLocalRestConfig()
		require.NoError(t, err)
		require.Equal(t, "https://127.0.0.1:26443", config.Host)
	})

	t.Run("falls back to the in-cluster config when unset", func(t *testing.T) {
		t.Setenv("DEV_KUBECONFIG_PATH", "")
		t.Setenv("KUBERNETES_SERVICE_HOST", "")
		t.Setenv("KUBERNETES_SERVICE_PORT", "")

		_, err := buildLocalRestConfig()
		require.ErrorIs(t, err, rest.ErrNotInCluster)
	})
}

// stubReverseTunnelService resolves the tunnel address buildEdgeConfig needs.
type stubReverseTunnelService struct {
	portainer.ReverseTunnelService
}

func (s *stubReverseTunnelService) TunnelAddr(endpoint *portainer.Endpoint) (string, error) {
	return "127.0.0.1:8000", nil
}

// recordingRoundTripper captures the headers the wrapped transport was handed.
type recordingRoundTripper struct {
	headers http.Header
}

func (rt *recordingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.headers = req.Header.Clone()

	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

// assertConfigSigning runs the config's transport wrapper and checks that the
// request is sent as Portainer in both modes, and whether the legacy agent
// headers were added.
func assertConfigSigning(t *testing.T, config *rest.Config, wantSigned bool) {
	t.Helper()

	require.NotNil(t, config.WrapTransport)

	recorder := &recordingRoundTripper{}
	request := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
	request.RequestURI = ""

	resp, err := config.WrapTransport(recorder).RoundTrip(request)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	require.Equal(t, string(agentsign.ReasonPortainer), recorder.headers.Get(agentsign.ReasonHeader))

	if !wantSigned {
		require.Empty(t, recorder.headers.Get(portainer.PortainerAgentPublicKeyHeader))
		require.Empty(t, recorder.headers.Get(portainer.PortainerAgentSignatureHeader))

		return
	}

	require.Equal(t, testhelpers.StubPublicKey, recorder.headers.Get(portainer.PortainerAgentPublicKeyHeader))
	require.Equal(t, testhelpers.StubSignature, recorder.headers.Get(portainer.PortainerAgentSignatureHeader))
}

func TestClientFactory_buildAgentConfig_SignsOnlyOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		fipsMode   bool
		wantSigned bool
	}{
		{name: "adds the legacy signature outside FIPS mode", fipsMode: false, wantSigned: true},
		{name: "omits the legacy signature in FIPS mode", fipsMode: true, wantSigned: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			factory, err := NewClientFactory(testhelpers.NewStubSignatureService(), nil, nil, "", "", "")
			require.NoError(t, err)

			config, err := factory.buildAgentConfig(&portainer.Endpoint{ID: 1, URL: "agent.example.com:9001"}, test.fipsMode)
			require.NoError(t, err)

			assertConfigSigning(t, config, test.wantSigned)
		})
	}
}

func TestClientFactory_buildEdgeConfig_SignsOnlyOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		fipsMode   bool
		wantSigned bool
	}{
		{name: "adds the legacy signature outside FIPS mode", fipsMode: false, wantSigned: true},
		{name: "omits the legacy signature in FIPS mode", fipsMode: true, wantSigned: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			factory, err := NewClientFactory(testhelpers.NewStubSignatureService(), &stubReverseTunnelService{}, nil, "", "", "")
			require.NoError(t, err)

			config, err := factory.buildEdgeConfig(&portainer.Endpoint{ID: 1}, test.fipsMode)
			require.NoError(t, err)

			assertConfigSigning(t, config, test.wantSigned)
		})
	}
}

// In FIPS mode the signature must never be computed, not merely dropped after the
// fact, so a signature service that always fails must still yield a config.
func TestClientFactory_buildConfigs_FIPSModeNeverCreatesSignature(t *testing.T) {
	t.Parallel()

	factory, err := NewClientFactory(testhelpers.NewFailingSignatureService(), &stubReverseTunnelService{}, nil, "", "", "")
	require.NoError(t, err)

	agentConfig, err := factory.buildAgentConfig(&portainer.Endpoint{ID: 1, URL: "agent.example.com:9001"}, true)
	require.NoError(t, err)
	assertConfigSigning(t, agentConfig, false)

	edgeConfig, err := factory.buildEdgeConfig(&portainer.Endpoint{ID: 1}, true)
	require.NoError(t, err)
	assertConfigSigning(t, edgeConfig, false)
}

// The privileged client signs every request with the portainer reason in FIPS
// mode too, over exactly what goes on the wire, so the agent can verify it.
func TestClientFactory_buildAgentConfig_SignsThePortainerReasonInFIPSMode(t *testing.T) {
	t.Parallel()

	signatureService := testhelpers.NewSignatureService(t)
	publicKey := decodePublicKey(t, signatureService.EncodedPublicKey())

	const body = "namespace manifest"

	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, body, string(received))

		reason, err := agentsign.Verify(r, received, publicKey)
		assert.NoError(t, err)
		assert.Equal(t, agentsign.ReasonPortainer, reason)
		assert.Empty(t, r.Header.Get(portainer.PortainerAgentSignatureHeader), "no legacy signature in FIPS mode")
	}))
	defer agent.Close()

	factory, err := NewClientFactory(signatureService, nil, nil, "", "", "")
	require.NoError(t, err)

	config, err := factory.buildAgentConfig(&portainer.Endpoint{ID: 1, URL: agent.URL}, true)
	require.NoError(t, err)

	client, err := rest.HTTPClientFor(config)
	require.NoError(t, err)

	request, err := http.NewRequest(http.MethodPost, config.Host+"/api/v1/namespaces?dryRun=All&fieldManager=a%2Fb", strings.NewReader(body))
	require.NoError(t, err)

	resp, err := client.Do(request)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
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

func TestClientFactory_buildConfigs_SignatureFailurePropagatesOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	factory, err := NewClientFactory(testhelpers.NewFailingSignatureService(), &stubReverseTunnelService{}, nil, "", "", "")
	require.NoError(t, err)

	_, err = factory.buildAgentConfig(&portainer.Endpoint{ID: 1, URL: "agent.example.com:9001"}, false)
	require.ErrorContains(t, err, "signature failure")

	_, err = factory.buildEdgeConfig(&portainer.Endpoint{ID: 1}, false)
	require.ErrorContains(t, err, "signature failure")
}

func Test_restConfigFromKubeConfig_bypassProxy(t *testing.T) {
	t.Parallel()

	kubeConfig := []byte(`
apiVersion: v1
kind: Config
clusters:
- name: portainer
  cluster:
    server: https://10.1.2.3:9443/api/endpoints/1/kubernetes
    insecure-skip-tls-verify: true
contexts:
- name: portainer
  context:
    cluster: portainer
    user: portainer
current-context: portainer
users:
- name: portainer
  user:
    token: fake-token
`)

	config, err := restConfigFromKubeConfig(kubeConfig, false)
	require.NoError(t, err)
	require.Nil(t, config.Proxy, "without bypassProxy, client-go should keep using HTTPS_PROXY")

	config, err = restConfigFromKubeConfig(kubeConfig, true)
	require.NoError(t, err)
	require.NotNil(t, config.Proxy)

	req, err := http.NewRequest(http.MethodGet, config.Host, nil)
	require.NoError(t, err)

	proxyURL, err := config.Proxy(req)
	require.NoError(t, err)
	require.Nil(t, proxyURL, "the loopback should never go through a proxy")
}
