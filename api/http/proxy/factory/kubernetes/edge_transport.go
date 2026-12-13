package kubernetes

import (
	"errors"
	"net/http"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/proxy/factory/dockerhub"
	"github.com/portainer/portainer/api/http/proxy/factory/utils"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/agentidentity"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/portainer/portainer/pkg/libhttp/ssrf"
)

const edgeTransportMaxIdleConnsPerHost = 64

type edgeTransport struct {
	*baseTransport
	signatureService     portainer.DigitalSignatureService
	reverseTunnelService portainer.ReverseTunnelService
}

// NewAgentTransport returns a new transport that can be used to send signed requests to a Portainer Edge agent
func NewEdgeTransport(dataStore dataservices.DataStore, signatureService portainer.DigitalSignatureService, reverseTunnelService portainer.ReverseTunnelService, endpoint *portainer.Endpoint, tokenManager *tokenManager, k8sClientFactory *cli.ClientFactory, jwtService portainer.JWTService) *edgeTransport {
	httpTransport := ssrf.NewInternalTransport(nil)
	httpTransport.MaxIdleConnsPerHost = edgeTransportMaxIdleConnsPerHost

	transport := &edgeTransport{
		reverseTunnelService: reverseTunnelService,
		signatureService:     signatureService,
		baseTransport: newBaseTransport(
			httpTransport,
			tokenManager,
			endpoint,
			k8sClientFactory,
			dataStore,
			jwtService,
		),
	}

	transport.waitForTunnel = func() (string, error) {
		return reverseTunnelService.TunnelAddr(endpoint)
	}

	return transport
}

// RoundTrip is the implementation of the the http.RoundTripper interface
func (transport *edgeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.roundTrip(request, fips.FIPSMode())
}

func (transport *edgeTransport) roundTrip(request *http.Request, fipsMode bool) (*http.Response, error) {
	allowed, err := transport.isAgentRouteAllowed(request)
	if err != nil {
		return nil, err
	}

	if !allowed {
		return utils.WriteAccessDeniedResponse()
	}

	identity, err := transport.getRoundTripIdentity(request)
	if err != nil {
		return nil, err
	}

	if strings.HasPrefix(request.URL.Path, "/v2") {
		err := decorateAgentRequest(request, transport.dataStore, transport.k8sClientFactory, transport.endpoint.ID)
		if errors.Is(err, dockerhub.ErrRegistryAccessDenied) {
			return utils.WriteAccessDeniedResponse()
		} else if err != nil {
			return nil, err
		}
	}

	// The agent verifies this signature unless it is running in FIPS mode, where
	// it relies on mTLS instead. Skip sending it to match that behaviour.
	if !fipsMode {
		signature, err := transport.signatureService.CreateSignature(portainer.PortainerAgentSignatureMessage)
		if err != nil {
			return nil, err
		}

		request.Header.Set(portainer.PortainerAgentPublicKeyHeader, transport.signatureService.EncodedPublicKey())
		request.Header.Set(portainer.PortainerAgentSignatureHeader, signature)
	}

	response, err := agentidentity.NewTransport(identity, transport.signatureService, transport.baseTransport).RoundTrip(request)

	if err == nil {
		transport.reverseTunnelService.UpdateLastActivity(transport.endpoint.ID)
	}

	return response, err
}
