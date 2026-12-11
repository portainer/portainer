package git

import (
	"context"
	"net"
	"net/url"
	"strconv"

	"github.com/portainer/portainer/pkg/libhttp/ssrf"

	gittransport "github.com/go-git/go-git/v5/plumbing/transport"
	"golang.org/x/net/proxy"
)

const gitDefaultPort = 9418

const sshSSRFProxyScheme = "portainer-ssrf"

func registerSSHSSRFDialer() {
	proxy.RegisterDialerType(sshSSRFProxyScheme, func(*url.URL, proxy.Dialer) (proxy.Dialer, error) {
		return sshSSRFDialer{}, nil
	})
}

type sshSSRFDialer struct{}

func (sshSSRFDialer) Dial(network, addr string) (net.Conn, error) {
	return sshSSRFDialer{}.DialContext(context.Background(), network, addr)
}

func (sshSSRFDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}

	pinnedHost, err := ssrf.PinnedHost(ctx, host)
	if err != nil {
		return nil, err
	}

	return proxy.Dial(ctx, network, net.JoinHostPort(pinnedHost, port))
}

// ssrfGitTransport wraps a git:// transport and validates the resolved IP
// against the SSRF policy before establishing connections.
type ssrfGitTransport struct {
	inner gittransport.Transport
}

// NewSSRFGitTransport wraps inner and blocks connections to private IP ranges
// according to the active SSRF policy.
func NewSSRFGitTransport(inner gittransport.Transport) gittransport.Transport {
	return &ssrfGitTransport{inner: inner}
}

func (t *ssrfGitTransport) NewUploadPackSession(ep *gittransport.Endpoint, auth gittransport.AuthMethod) (gittransport.UploadPackSession, error) {
	pinnedEp, err := pinEndpointSSRF(ep)
	if err != nil {
		return nil, err
	}

	return t.inner.NewUploadPackSession(pinSSHDial(pinnedEp), auth)
}

func (t *ssrfGitTransport) NewReceivePackSession(ep *gittransport.Endpoint, auth gittransport.AuthMethod) (gittransport.ReceivePackSession, error) {
	pinnedEp, err := pinEndpointSSRF(ep)
	if err != nil {
		return nil, err
	}

	return t.inner.NewReceivePackSession(pinSSHDial(pinnedEp), auth)
}

func pinSSHDial(ep *gittransport.Endpoint) *gittransport.Endpoint {
	if ep.Protocol != "ssh" || ep.Proxy.URL != "" {
		return ep
	}

	pinned := *ep
	pinned.Proxy.URL = sshSSRFProxyScheme + "://"

	return &pinned
}

func pinEndpointSSRF(ep *gittransport.Endpoint) (*gittransport.Endpoint, error) {
	port := ep.Port
	if port <= 0 {
		port = gitDefaultPort
	}

	addr := net.JoinHostPort(ep.Host, strconv.Itoa(port))

	if ep.Protocol != "git" {
		if err := ssrf.CheckURL(context.Background(), "git://"+addr+"/"); err != nil {
			return nil, err
		}

		return ep, nil
	}

	pinnedHost, err := ssrf.PinnedHost(context.Background(), ep.Host)
	if err != nil {
		return nil, err
	}

	pinnedEp := *ep
	pinnedEp.Host = pinnedHost

	return &pinnedEp, nil
}
