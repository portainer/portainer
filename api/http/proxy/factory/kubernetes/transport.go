package kubernetes

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/agentidentity"
	"github.com/portainer/portainer/pkg/agentsign"

	"github.com/pkg/errors"
	"github.com/rs/zerolog/log"
	"github.com/segmentio/encoding/json"
)

type baseTransport struct {
	httpTransport    *http.Transport
	tokenManager     *tokenManager
	endpoint         *portainer.Endpoint
	k8sClientFactory *cli.ClientFactory
	dataStore        dataservices.DataStore
	jwtService       portainer.JWTService
	waitForTunnel    func() (string, error)
}

func newBaseTransport(httpTransport *http.Transport, tokenManager *tokenManager, endpoint *portainer.Endpoint, k8sClientFactory *cli.ClientFactory, dataStore dataservices.DataStore, jwtService portainer.JWTService) *baseTransport {
	return &baseTransport{
		httpTransport:    httpTransport,
		tokenManager:     tokenManager,
		endpoint:         endpoint,
		k8sClientFactory: k8sClientFactory,
		dataStore:        dataStore,
		jwtService:       jwtService,
	}
}

// #region KUBERNETES PROXY

// proxyKubernetesRequest intercepts a Kubernetes API request and apply logic based
// on the requested operation.
func (transport *baseTransport) proxyKubernetesRequest(request *http.Request) (*http.Response, error) {
	// URL path examples:
	// http://localhost:9000/api/endpoints/3/kubernetes/api/v1/namespaces
	// http://localhost:9000/api/endpoints/3/kubernetes/apis/apps/v1/namespaces/default/deployments
	apiVersionRe := regexp.MustCompile(`^(/kubernetes)?/(api|apis/apps)/v[0-9](\.[0-9])?`)
	requestPath := apiVersionRe.ReplaceAllString(request.URL.Path, "")

	endpointRe := regexp.MustCompile(`([0-9]+)`)
	endpointIDMatch := endpointRe.FindAllString(request.RequestURI, 1)
	endpointID := 0
	if len(endpointIDMatch) > 0 {
		endpointID, _ = strconv.Atoi(endpointIDMatch[0])
	}

	switch {
	case strings.EqualFold(requestPath, "/namespaces/portainer/configmaps/portainer-config") && (request.Method == "PUT" || request.Method == "POST"):
		return transport.proxyPortainerConfigUpdate(request, portainer.EndpointID(endpointID))
	case strings.EqualFold(requestPath, "/namespaces"):
		return transport.executeKubernetesRequest(request)
	case strings.HasPrefix(requestPath, "/namespaces"):
		return transport.proxyNamespacedRequest(request, requestPath)
	default:
		return transport.executeKubernetesRequest(request)
	}
}

// proxyPortainerConfigUpdate forwards a portainer-config write and only refreshes the cached clients
// and user service accounts once Kubernetes has accepted it.
func (transport *baseTransport) proxyPortainerConfigUpdate(request *http.Request, endpointID portainer.EndpointID) (*http.Response, error) {
	resp, err := transport.executeKubernetesRequest(request)
	if !isSuccessfulResponse(resp, err) {
		return resp, err
	}

	transport.k8sClientFactory.ClearClientCache()
	transport.tokenManager.UpdateUserServiceAccountsForEndpoint(endpointID)

	return resp, nil
}

func (transport *baseTransport) proxyNamespacedRequest(request *http.Request, fullRequestPath string) (*http.Response, error) {
	requestPath := strings.TrimPrefix(fullRequestPath, "/namespaces/")
	split := strings.SplitN(requestPath, "/", 2)
	namespace := split[0]

	requestPath = ""
	if len(split) > 1 {
		requestPath = split[1]
	}

	switch {
	case strings.HasPrefix(requestPath, "pods"):
		return transport.proxyPodsRequest(request, namespace)
	case strings.HasPrefix(requestPath, "deployments"):
		return transport.proxyDeploymentsRequest(request, namespace, requestPath)
	case requestPath == "" && request.Method == "DELETE":
		return transport.proxyNamespaceDeleteOperation(request, namespace)
	default:
		return transport.executeKubernetesRequest(request)
	}
}

// addTokenForExec injects a kubeconfig token into the request header
// this is only used with kubeconfig for kubectl exec requests
func (transport *baseTransport) addTokenForExec(request *http.Request) error {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return err
	}

	token, err := transport.jwtService.GenerateTokenForKubeconfig(tokenData, transport.endpoint.ID)
	if err != nil {
		return err
	}

	request.Header.Set("Authorization", "Bearer "+token)
	return nil
}

func (transport *baseTransport) executeKubernetesRequest(request *http.Request) (*http.Response, error) {

	resp, err := transport.sendRequest(request)

	// This fix was made to resolve a k8s e2e test, more detailed investigation should be done later.
	if err == nil && resp.StatusCode == http.StatusMovedPermanently {
		oldLocation := resp.Header.Get("Location")
		if oldLocation != "" {
			stripedPrefix := strings.TrimSuffix(request.RequestURI, request.URL.Path)
			// local proxy strips "/kubernetes" but agent proxy and edge agent proxy do not
			stripedPrefix = strings.TrimSuffix(stripedPrefix, "/kubernetes")
			newLocation := stripedPrefix + "/kubernetes" + oldLocation
			resp.Header.Set("Location", newLocation)
		}
	}

	return resp, err
}

func (transport *baseTransport) sendRequest(request *http.Request) (*http.Response, error) {
	resp, err := transport.httpTransport.RoundTrip(request)
	if transport.waitForTunnel == nil || !isDialError(err) || (request.Body != nil && request.Body != http.NoBody) {
		return resp, err
	}

	tunnelAddr, err := transport.waitForTunnel()
	if err != nil {
		return nil, err
	}

	retry := request.Clone(request.Context())
	retry.URL.Host = tunnelAddr

	return transport.httpTransport.RoundTrip(retry)
}

func isDialError(err error) bool {
	var opErr *net.OpError

	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// isSuccessfulResponse reports whether Kubernetes accepted the forwarded request
func isSuccessfulResponse(resp *http.Response, err error) bool {
	return err == nil && resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices
}

// #endregion

// #region ROUND TRIP

func (transport *baseTransport) prepareRoundTrip(request *http.Request) (string, error) {
	token, _, err := transport.getRoundTripToken(request, transport.tokenManager)
	if err != nil {
		return "", err
	}

	request.Header.Set("Authorization", "Bearer "+token)

	return token, nil
}

// RoundTrip is the implementation of the the http.RoundTripper interface
func (transport *baseTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.proxyKubernetesRequest(request)
}

// getRoundTripToken returns the service account token request acts with, and
// whether it is the administrator's. An agent transport has no administrator
// token, so an administrator gets "" with isAdmin set.
func (transport *baseTransport) getRoundTripToken(request *http.Request, tokenManager *tokenManager) (token string, isAdmin bool, err error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return "", false, err
	}

	if tokenData.Role == portainer.AdministratorRole {
		return tokenManager.GetAdminServiceAccountToken(), true, nil
	}

	token, err = tokenManager.GetUserServiceAccountToken(int(tokenData.ID), transport.endpoint.ID)
	if err != nil {
		log.Error().
			Err(err).
			Msg("failed retrieving service account token")

		return "", false, err
	}

	return token, false, nil
}

// getRoundTripIdentity returns who an agent acts as for request: itself for an
// administrator, otherwise the user's service account.
func (transport *baseTransport) getRoundTripIdentity(request *http.Request) (agentidentity.Identity, error) {
	token, isAdmin, err := transport.getRoundTripToken(request, transport.tokenManager)
	if err != nil {
		return agentidentity.Identity{}, err
	}

	if isAdmin {
		return agentidentity.Privileged(agentsign.ReasonAdmin), nil
	}

	return agentidentity.User(token)
}

// #endregion

// #region AGENT ROUTES

// standardUserAgentRoutes are the only agent routes a non-administrator may
// reach. Every other agent route acts as the agent itself, not as the caller.
var standardUserAgentRoutes = []string{"/kubernetes/", "/v2/dockerhub/"}

func (transport *baseTransport) isAgentRouteAllowed(request *http.Request) (bool, error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return false, err
	}

	if tokenData.Role == portainer.AdministratorRole {
		return true, nil
	}

	return isStandardUserAgentRoute(request.URL.Path), nil
}

// isStandardUserAgentRoute matches the path the agent routes on, so it refuses dot
// and empty segments rather than matching their cleaned form.
func isStandardUserAgentRoute(requestPath string) bool {
	cleanedPath := path.Clean(requestPath)
	if requestPath != cleanedPath && requestPath != cleanedPath+"/" {
		return false
	}

	return requestPath == "/kubernetes" || slices.ContainsFunc(standardUserAgentRoutes, func(route string) bool {
		return strings.HasPrefix(requestPath, route)
	})
}

// #endregion

// #region DECORATE FUNCTIONS

func decorateAgentRequest(r *http.Request, dataStore dataservices.DataStore) error {
	requestPath := strings.TrimPrefix(r.URL.Path, "/v2")

	if strings.HasPrefix(requestPath, "/dockerhub") {
		return decorateAgentDockerHubRequest(r, dataStore)
	}

	return nil
}

func decorateAgentDockerHubRequest(r *http.Request, dataStore dataservices.DataStore) error {
	requestPath, registryIdString := path.Split(r.URL.Path)

	registryID, err := strconv.Atoi(registryIdString)
	if err != nil {
		return fmt.Errorf("missing registry id: %w", err)
	}

	r.URL.Path = strings.TrimSuffix(requestPath, "/")

	registry := &portainer.Registry{
		Type: portainer.DockerHubRegistry,
	}

	if registryID != 0 {
		registry, err = dataStore.Registry().Read(portainer.RegistryID(registryID))
		if err != nil {
			return fmt.Errorf("failed fetching registry: %w", err)
		}
	}

	if registry.Type != portainer.DockerHubRegistry {
		return errors.New("invalid registry type")
	}

	newBody, err := json.Marshal(registry)
	if err != nil {
		return fmt.Errorf("failed marshaling registry: %w", err)
	}

	r.Method = http.MethodPost
	r.Body = io.NopCloser(bytes.NewReader(newBody))
	r.ContentLength = int64(len(newBody))

	return nil
}

// #endregion
