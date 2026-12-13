package kubernetes

import (
	"errors"
	"net/http"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/crypto"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/proxy/factory/dockerhub"
	"github.com/portainer/portainer/api/http/proxy/factory/utils"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/agentidentity"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/portainer/portainer/pkg/libhttp/ssrf"
)

type agentTransport struct {
	*baseTransport
	signatureService portainer.DigitalSignatureService
}

// NewAgentTransport returns a new transport that can be used to send signed requests to a Portainer agent
func NewAgentTransport(signatureService portainer.DigitalSignatureService, tokenManager *tokenManager, endpoint *portainer.Endpoint, k8sClientFactory *cli.ClientFactory, dataStore dataservices.DataStore, jwtService portainer.JWTService) (*agentTransport, error) {
	tlsConfig, err := crypto.CreateTLSConfigurationFromDisk(endpoint.TLSConfig)
	if err != nil {
		return nil, err
	}

	httpTransport := ssrf.NewTransport(tlsConfig)
	httpTransport.Protocols = ssrf.HTTP1Only()

	transport := &agentTransport{
		baseTransport: newBaseTransport(
			httpTransport,
			tokenManager,
			endpoint,
			k8sClientFactory,
			dataStore,
			jwtService,
		),
		signatureService: signatureService,
	}

	return transport, nil
}

// RoundTrip is the implementation of the the http.RoundTripper interface
func (transport *agentTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.roundTrip(request, fips.FIPSMode())
}

func (transport *agentTransport) roundTrip(request *http.Request, fipsMode bool) (*http.Response, error) {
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
	if err != nil {
		return response, err
	}
	response.Header.Set(portainer.PortainerCacheHeader, "true")

	return response, err
}
