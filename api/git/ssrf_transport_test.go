package git

import (
	"net"
	"net/url"
	"testing"

	"github.com/portainer/portainer/pkg/libhttp/ssrf"

	portainer "github.com/portainer/portainer/api"

	gittransport "github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/proxy"
)

type staticAllowListService struct {
	parsed portainer.ParsedAllowList
}

func (s *staticAllowListService) ReadParsed(id portainer.AllowListKey) (*portainer.ParsedAllowList, error) {
	return &s.parsed, nil
}

func configureSSRF(t *testing.T, mode portainer.SSRFMode, entries []string) {
	t.Helper()

	parsed := ssrf.ParseAllowedHosts(entries)
	parsed.Mode = mode

	err := ssrf.Configure(&staticAllowListService{parsed: parsed})
	require.NoError(t, err)

	t.Cleanup(func() {
		err := ssrf.Configure(&staticAllowListService{parsed: portainer.ParsedAllowList{Mode: portainer.SSRFModeOff}})
		require.NoError(t, err)
	})
}

func TestPinSSHDial(t *testing.T) {
	f := func(ep *gittransport.Endpoint, wantSameEndpoint bool, wantProxyURL string) {
		t.Helper()

		got := pinSSHDial(ep)

		if wantSameEndpoint {
			require.Same(t, ep, got)
		} else {
			require.NotSame(t, ep, got)
			require.Equal(t, ep.Host, got.Host)
		}

		require.Equal(t, wantProxyURL, got.Proxy.URL)
	}

	// non-ssh protocols are left untouched
	f(&gittransport.Endpoint{Protocol: "git", Host: "git.example.com"}, true, "")

	// ssh endpoints with no proxy already configured get pinned through sshSSRFDialer
	f(&gittransport.Endpoint{Protocol: "ssh", Host: "git.example.com"}, false, sshSSRFProxyScheme+"://")

	// ssh endpoints with an existing proxy are left untouched
	f(&gittransport.Endpoint{Protocol: "ssh", Host: "git.example.com", Proxy: gittransport.ProxyOptions{URL: "socks5://proxy.example.com"}}, true, "socks5://proxy.example.com")
}

// TestRegisterSSHSSRFDialer_RoutesThroughSSRF verifies the actual injection
// point go-git's ssh transport uses: dial() calls proxy.FromURL(ep.Proxy.URL)
// to obtain a dialer, so this reproduces that lookup and confirms the dialer
// it gets back enforces the SSRF policy on the real TCP dial, not just on the
// preflight pinEndpointSSRF hostname check.
func TestRegisterSSHSSRFDialer_RoutesThroughSSRF(t *testing.T) {
	registerSSHSSRFDialer()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() {
		closeErr := l.Close()
		assert.NoError(t, closeErr)
	}()

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}

			closeErr := conn.Close()
			assert.NoError(t, closeErr)
		}
	}()

	proxyURL, err := url.Parse(sshSSRFProxyScheme + "://")
	require.NoError(t, err)

	dialer, err := proxy.FromURL(proxyURL, proxy.Direct)
	require.NoError(t, err)

	ctxDialer, ok := dialer.(proxy.ContextDialer)
	require.True(t, ok)

	configureSSRF(t, portainer.SSRFModeEnforce, nil)

	_, err = ctxDialer.DialContext(t.Context(), "tcp", l.Addr().String())
	require.Error(t, err)
	require.Contains(t, err.Error(), "ssrf")

	configureSSRF(t, portainer.SSRFModeEnforce, []string{"127.0.0.1"})

	conn, err := ctxDialer.DialContext(t.Context(), "tcp", l.Addr().String())
	require.NoError(t, err)

	closeErr := conn.Close()
	require.NoError(t, closeErr)
}

type recordingTransport struct {
	uploadPackCalled  bool
	receivePackCalled bool
	uploadPackEp      *gittransport.Endpoint
	receivePackEp     *gittransport.Endpoint
}

func (r *recordingTransport) NewUploadPackSession(ep *gittransport.Endpoint, auth gittransport.AuthMethod) (gittransport.UploadPackSession, error) {
	r.uploadPackCalled = true
	r.uploadPackEp = ep

	return nil, nil
}

func (r *recordingTransport) NewReceivePackSession(ep *gittransport.Endpoint, auth gittransport.AuthMethod) (gittransport.ReceivePackSession, error) {
	r.receivePackCalled = true
	r.receivePackEp = ep

	return nil, nil
}

func TestPinEndpointSSRF_BlocksDisallowedHost(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, nil)

	ep := &gittransport.Endpoint{Protocol: "git", Host: "169.254.169.254", Port: 9418}

	_, err := pinEndpointSSRF(ep)
	require.Error(t, err)
}

func TestPinEndpointSSRF_AllowsAllowedHost(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"localhost"})

	ep := &gittransport.Endpoint{Protocol: "git", Host: "localhost", Port: 9418}

	_, err := pinEndpointSSRF(ep)
	require.NoError(t, err)
}

func TestPinEndpointSSRF_DefaultsPortWhenUnset(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"localhost"})

	ep := &gittransport.Endpoint{Protocol: "git", Host: "localhost", Port: 0}

	_, err := pinEndpointSSRF(ep)
	require.NoError(t, err)
}

// The git:// wire protocol has go-git resolve and dial the host itself with no
// dial-level hook available, so pinEndpointSSRF closes the DNS-rebinding window
// by replacing the endpoint's Host with the IP it just validated.
func TestPinEndpointSSRF_PinsResolvedIPForGitProtocol(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"localhost"})

	ep := &gittransport.Endpoint{Protocol: "git", Host: "localhost", Port: 9418}

	pinnedEp, err := pinEndpointSSRF(ep)
	require.NoError(t, err)
	require.NotEqual(t, "localhost", pinnedEp.Host)

	ip := net.ParseIP(pinnedEp.Host)
	require.NotNil(t, ip)
}

// http(s) already gets a real dial-level hook further down the stack through
// http.DefaultTransport, so its Host must stay untouched here: replacing it
// with an IP would break TLS SNI and certificate validation. ssh gets its
// dial-level hook through pinSSHDial instead, and keeps its Host since it is
// also used for known_hosts lookups.
func TestPinEndpointSSRF_KeepsHostnameForNonGitProtocol(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"localhost"})

	ep := &gittransport.Endpoint{Protocol: "https", Host: "localhost", Port: 0}

	pinnedEp, err := pinEndpointSSRF(ep)
	require.NoError(t, err)
	require.Equal(t, "localhost", pinnedEp.Host)
}

func TestNewSSRFGitTransport_NewUploadPackSession_Blocked(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, nil)

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep := &gittransport.Endpoint{Protocol: "git", Host: "169.254.169.254", Port: 9418}
	_, err := transport.NewUploadPackSession(ep, nil)
	require.Error(t, err)
	require.False(t, inner.uploadPackCalled)
}

func TestNewSSRFGitTransport_NewUploadPackSession_Allowed(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"localhost"})

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep := &gittransport.Endpoint{Protocol: "git", Host: "localhost", Port: 9418}
	_, err := transport.NewUploadPackSession(ep, nil)
	require.NoError(t, err)
	require.True(t, inner.uploadPackCalled)
	require.NotEqual(t, "localhost", inner.uploadPackEp.Host)
}

func TestNewSSRFGitTransport_NewReceivePackSession_Blocked(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, nil)

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep := &gittransport.Endpoint{Protocol: "git", Host: "169.254.169.254", Port: 9418}
	_, err := transport.NewReceivePackSession(ep, nil)
	require.Error(t, err)
	require.False(t, inner.receivePackCalled)
}

func TestNewSSRFGitTransport_NewReceivePackSession_Allowed(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"localhost"})

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep := &gittransport.Endpoint{Protocol: "git", Host: "localhost", Port: 9418}
	_, err := transport.NewReceivePackSession(ep, nil)
	require.NoError(t, err)
	require.True(t, inner.receivePackCalled)
	require.NotEqual(t, "localhost", inner.receivePackEp.Host)
}

// Since BE-13445 (#3641) InstallSSRFProtocols registers http and https through
// NewSSRFGitTransport as well as git and ssh, so git-over-HTTPS — the dominant
// case for stacks, edge stacks, custom templates and GitOps sources — now goes
// through this wrapper. Endpoints parsed from an http(s) URL carry Port 0, so
// pinEndpointSSRF synthesises "git://<host>:9418/" for the ssrf.CheckURL call;
// that is harmless because ssrf.CheckURL matches on hostname only, but it is
// worth pinning. Their Host is left untouched (see
// TestPinEndpointSSRF_KeepsHostnameForNonGitProtocol above): the real
// dial-level protection for these protocols lives in http.DefaultTransport.

func TestNewSSRFGitTransport_NewUploadPackSession_HTTPSBlocked(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, nil)

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep, err := gittransport.NewEndpoint("https://169.254.169.254/owner/repo.git")
	require.NoError(t, err)
	require.Zero(t, ep.Port)

	_, err = transport.NewUploadPackSession(ep, nil)
	require.Error(t, err)
	require.False(t, inner.uploadPackCalled)
}

func TestNewSSRFGitTransport_NewUploadPackSession_HTTPSAllowed(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, []string{"git.example.com"})

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep, err := gittransport.NewEndpoint("https://git.example.com/owner/repo.git")
	require.NoError(t, err)

	_, err = transport.NewUploadPackSession(ep, nil)
	require.NoError(t, err)
	require.True(t, inner.uploadPackCalled)
	require.Equal(t, "git.example.com", inner.uploadPackEp.Host)
}

func TestNewSSRFGitTransport_NewReceivePackSession_HTTPBlocked(t *testing.T) {
	configureSSRF(t, portainer.SSRFModeEnforce, nil)

	inner := &recordingTransport{}
	transport := NewSSRFGitTransport(inner)

	ep, err := gittransport.NewEndpoint("http://169.254.169.254/owner/repo.git")
	require.NoError(t, err)

	_, err = transport.NewReceivePackSession(ep, nil)
	require.Error(t, err)
	require.False(t, inner.receivePackCalled)
}
