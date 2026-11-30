package agent

import (
	"net/http"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/pkg/fips"
)

// Transport is an http.Transport wrapper that adds custom http headers to communicate to an Agent
type Transport struct {
	httpTransport    *http.Transport
	signatureService portainer.DigitalSignatureService
}

// NewTransport returns a new transport that can be used to send signed requests to a Portainer agent
func NewTransport(signatureService portainer.DigitalSignatureService, httpTransport *http.Transport) *Transport {
	transport := &Transport{
		httpTransport:    httpTransport,
		signatureService: signatureService,
	}

	return transport
}

// RoundTrip is the implementation of the http.RoundTripper interface
func (transport *Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.roundTrip(request, fips.FIPSMode())
}

func (transport *Transport) roundTrip(request *http.Request, fipsMode bool) (*http.Response, error) {
	// The agent verifies this signature unless it is running in FIPS mode, where it
	// relies on mTLS instead. Skip sending it to match that behaviour.
	if !fipsMode {
		signature, err := transport.signatureService.CreateSignature(portainer.PortainerAgentSignatureMessage)
		if err != nil {
			return nil, err
		}

		request.Header.Set(portainer.PortainerAgentPublicKeyHeader, transport.signatureService.EncodedPublicKey())
		request.Header.Set(portainer.PortainerAgentSignatureHeader, signature)
	}

	return transport.httpTransport.RoundTrip(request)
}

// KubernetesTransport is a Transport that also tells the agent which
// Kubernetes ServiceAccount token to act as. Without it, the agent acts as its
// own ServiceAccount.
type KubernetesTransport struct {
	*Transport
	token string
}

// NewKubernetesTransport returns a new transport that sends signed requests to
// a Portainer agent, carrying the given Kubernetes ServiceAccount token
func NewKubernetesTransport(signatureService portainer.DigitalSignatureService, httpTransport *http.Transport, token string) *KubernetesTransport {
	return &KubernetesTransport{
		Transport: NewTransport(signatureService, httpTransport),
		token:     token,
	}
}

// RoundTrip is the implementation of the http.RoundTripper interface
func (transport *KubernetesTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request.Header.Set(portainer.PortainerAgentKubernetesSATokenHeader, transport.token)

	return transport.Transport.RoundTrip(request)
}
