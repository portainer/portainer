package factory

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/pkg/agentidentity"
	"github.com/portainer/portainer/pkg/agentsign"
	"github.com/portainer/portainer/pkg/testhelpers"

	"github.com/stretchr/testify/require"
)

// sendThroughAgentProxy sends a kubectl-style request, bearing the user's token
// as Authorization, through proxyServer and returns the headers the agent got.
func sendThroughAgentProxy(t *testing.T, agentHeaders <-chan http.Header, proxyServer *ProxyServer) http.Header {
	t.Helper()

	request, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/kubernetes/api/v1/namespaces", proxyServer.Port), nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer user-sa-token")

	resp, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	return <-agentHeaders
}

func newFakeAgent(t *testing.T) (*portainer.Endpoint, <-chan http.Header) {
	t.Helper()

	agentHeaders := make(chan http.Header, 1)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agentHeaders <- r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(agent.Close)

	endpoint := &portainer.Endpoint{
		ID:   1,
		Type: portainer.AgentOnKubernetesEnvironment,
		URL:  strings.TrimPrefix(agent.URL, "http://"),
	}

	return endpoint, agentHeaders
}

func TestNewKubernetesDeployerAgentProxy_ForwardsServiceAccountToken(t *testing.T) {
	t.Parallel()

	endpoint, agentHeaders := newFakeAgent(t)
	factory := &ProxyFactory{signatureService: testhelpers.NewSignatureService(t)}

	user, err := agentidentity.User("user-sa-token")
	require.NoError(t, err)

	proxyServer, err := factory.NewKubernetesDeployerAgentProxy(endpoint, user)
	require.NoError(t, err)
	defer proxyServer.Close()

	headers := sendThroughAgentProxy(t, agentHeaders, proxyServer)

	require.Equal(t, "user-sa-token", headers.Get(portainer.PortainerAgentKubernetesSATokenHeader))
	require.Empty(t, headers.Get(agentsign.ReasonHeader))
	require.Empty(t, headers.Get("Authorization"))
	require.NotEmpty(t, headers.Get(portainer.PortainerAgentSignatureHeader))
}

func TestNewKubernetesDeployerAgentProxy_SignsAnAdministratorsRequest(t *testing.T) {
	t.Parallel()

	endpoint, agentHeaders := newFakeAgent(t)
	factory := &ProxyFactory{signatureService: testhelpers.NewSignatureService(t)}

	proxyServer, err := factory.NewKubernetesDeployerAgentProxy(endpoint, agentidentity.Privileged(agentsign.ReasonAdmin))
	require.NoError(t, err)
	defer proxyServer.Close()

	headers := sendThroughAgentProxy(t, agentHeaders, proxyServer)

	require.Empty(t, headers.Values(portainer.PortainerAgentKubernetesSATokenHeader))
	require.Equal(t, string(agentsign.ReasonAdmin), headers.Get(agentsign.ReasonHeader))
	require.NotEmpty(t, headers.Get(agentsign.SignatureHeader))
}

func TestNewAgentProxy_SendsNoServiceAccountToken(t *testing.T) {
	t.Parallel()

	endpoint, agentHeaders := newFakeAgent(t)
	factory := &ProxyFactory{signatureService: testhelpers.NewSignatureService(t)}

	proxyServer, err := factory.NewAgentProxy(endpoint)
	require.NoError(t, err)
	defer proxyServer.Close()

	headers := sendThroughAgentProxy(t, agentHeaders, proxyServer)

	require.Empty(t, headers.Get(portainer.PortainerAgentKubernetesSATokenHeader))
	require.Empty(t, headers.Get("Authorization"))
}

const dialTimeout = time.Second

// nonLoopbackIPv4 returns an IPv4 address of this host that is not loopback,
// or skips the test when the host has none.
func nonLoopbackIPv4(t *testing.T) string {
	t.Helper()

	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)

	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if ok && ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() && !ipNet.IP.IsLinkLocalUnicast() {
			return ipNet.IP.String()
		}
	}

	t.Skip("no non-loopback IPv4 address on this host")

	return ""
}

func TestNewLocalProxyServer_ListensOnLoopbackOnly(t *testing.T) {
	t.Parallel()

	hostIP := nonLoopbackIPv4(t)

	proxyServer, err := newLocalProxyServer(&url.URL{}, http.DefaultTransport)
	require.NoError(t, err)
	defer proxyServer.Close()

	port := strconv.Itoa(proxyServer.Port)

	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), dialTimeout)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	_, err = net.DialTimeout("tcp", net.JoinHostPort(hostIP, port), dialTimeout)
	require.Error(t, err, "the local proxy server must not be reachable outside loopback")
}
