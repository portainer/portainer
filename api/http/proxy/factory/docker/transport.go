package docker

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/http/proxy/factory/dockerhub"
	"github.com/portainer/portainer/api/http/proxy/factory/utils"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/logs"
	"github.com/portainer/portainer/api/slicesx"
	"github.com/portainer/portainer/api/stacks/stackutils"
	"github.com/portainer/portainer/pkg/fips"
	httprequest "github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/ssrf"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/swarm"
	dockerclient "github.com/docker/docker/client"
	"github.com/rs/zerolog/log"
	"github.com/segmentio/encoding/json"
)

type (
	// Transport is a custom transport for Docker API reverse proxy. It allows
	// interception of requests and rewriting of responses.
	Transport struct {
		HTTPTransport        *http.Transport
		endpoint             *portainer.Endpoint
		dataStore            dataservices.DataStore
		signatureService     portainer.DigitalSignatureService
		reverseTunnelService portainer.ReverseTunnelService
		dockerClientFactory  *client.ClientFactory
		gitService           portainer.GitService
		snapshotService      portainer.SnapshotService
		dockerID             string
		mu                   sync.Mutex
	}

	// TransportParameters is used to create a new Transport
	TransportParameters struct {
		Endpoint             *portainer.Endpoint
		DataStore            dataservices.DataStore
		SignatureService     portainer.DigitalSignatureService
		ReverseTunnelService portainer.ReverseTunnelService
		DockerClientFactory  *client.ClientFactory
	}

	restrictedDockerOperationContext struct {
		isAdmin          bool
		userID           portainer.UserID
		userTeamIDs      []portainer.TeamID
		resourceControls []portainer.ResourceControl
	}

	operationExecutor struct {
		operationContext *restrictedDockerOperationContext
		labelBlackList   []portainer.Pair
	}

	restrictedOperationRequest func(*http.Response, *operationExecutor) error
	operationRequest           func(*http.Request) error
)

// NewTransport returns a pointer to a new Transport instance.
func NewTransport(parameters *TransportParameters, httpTransport *http.Transport, gitService portainer.GitService, snapshotService portainer.SnapshotService) (*Transport, error) {
	transport := &Transport{
		endpoint:             parameters.Endpoint,
		dataStore:            parameters.DataStore,
		signatureService:     parameters.SignatureService,
		reverseTunnelService: parameters.ReverseTunnelService,
		dockerClientFactory:  parameters.DockerClientFactory,
		HTTPTransport:        httpTransport,
		gitService:           gitService,
		snapshotService:      snapshotService,
	}

	return transport, nil
}

// RoundTrip is the implementation of the http.RoundTripper interface
func (transport *Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.ProxyDockerRequest(request)
}

var prefixProxyFuncMap = map[string]func(*Transport, *http.Request, string) (*http.Response, error){
	"browse":     (*Transport).proxyAgentBrowseRequest,
	"build":      (*Transport).proxyBuildRequest,
	"commit":     (*Transport).proxyCommitRequest,
	"configs":    (*Transport).proxyConfigRequest,
	"containers": (*Transport).proxyContainerRequest,
	"exec":       (*Transport).proxyExecRequest,
	"images":     (*Transport).proxyImageRequest,
	"key":        (*Transport).proxyAdministratorRequest,
	"libpod":     (*Transport).proxyAdministratorRequest,
	"networks":   (*Transport).proxyNetworkRequest,
	"nodes":      (*Transport).proxyNodeRequest,
	"secrets":    (*Transport).proxySecretRequest,
	"services":   (*Transport).proxyServiceRequest,
	"swarm":      (*Transport).proxySwarmRequest,
	"tasks":      (*Transport).proxyTaskRequest,
	"v1":         (*Transport).proxyAgentV1Request,
	"v2":         (*Transport).proxyAgentRequest,
	"volumes":    (*Transport).proxyVolumeRequest,
}

type route struct {
	method  string
	pattern *regexp.Regexp
}

var adminOnlyRoutes = []route{
	{http.MethodPost, regexp.MustCompile(`^/plugins/.+/enable$`)},
	{http.MethodPost, regexp.MustCompile(`^/plugins/.+/disable$`)},
	{http.MethodPost, regexp.MustCompile(`^/plugins/pull$`)},
	{http.MethodPost, regexp.MustCompile(`^/plugins/.+/push$`)},
	{http.MethodPost, regexp.MustCompile(`^/plugins/.+/upgrade$`)},
	{http.MethodPost, regexp.MustCompile(`^/plugins/.+/set$`)},
	{http.MethodPost, regexp.MustCompile(`^/plugins/create$`)},
	{http.MethodDelete, regexp.MustCompile(`^/plugins/.+$`)},
}

var agentWebsocketPrefixes = []string{"/websocket", "/v1/websocket", "/v2/websocket"}

func isAgentWebsocketRoute(unversionedPath string) bool {
	return slices.ContainsFunc(agentWebsocketPrefixes, func(prefix string) bool {
		return strings.HasPrefix(unversionedPath, prefix)
	})
}

func isAdminOnlyRoute(method string, path string) bool {
	return slicesx.Some(adminOnlyRoutes, func(r route) bool {
		return method == r.method && r.pattern.MatchString(path)
	})
}

// ProxyDockerRequest intercepts a Docker API request and apply logic based
// on the requested operation.
func (transport *Transport) ProxyDockerRequest(request *http.Request) (*http.Response, error) {
	return transport.proxyDockerRequest(request, fips.FIPSMode())
}

func (transport *Transport) proxyDockerRequest(request *http.Request, fipsMode bool) (*http.Response, error) {
	// A percent-encoded path separator lets a request dodge the operation authorization.
	// Docker API paths never need encoded separators, so reject them outright.
	if httprequest.ContainsEncodedSeparator(request.URL.EscapedPath()) {
		return utils.WriteAccessDeniedResponse()
	}

	unversionedPath := httprequest.TrimDockerVersion(request.URL.Path)

	// The agent verifies this signature unless it is running in FIPS mode, where it
	// relies on mTLS instead. Skip sending it to match that behaviour.
	if (transport.endpoint.Type == portainer.AgentOnDockerEnvironment ||
		transport.endpoint.Type == portainer.EdgeAgentOnDockerEnvironment) &&
		!fipsMode {
		signature, err := transport.signatureService.CreateSignature(portainer.PortainerAgentSignatureMessage)
		if err != nil {
			return nil, err
		}

		request.Header.Set(portainer.PortainerAgentPublicKeyHeader, transport.signatureService.EncodedPublicKey())
		request.Header.Set(portainer.PortainerAgentSignatureHeader, signature)
	}

	if isAgentWebsocketRoute(unversionedPath) {
		return transport.administratorOperation(request)
	}

	// from    : /containers/{id}/json
	// trim to : containers/{id}/json
	// pick    : [ containers, {id}, json ][0]
	// prefix  : containers
	prefix := strings.Split(strings.TrimPrefix(unversionedPath, "/"), "/")[0]

	if proxyFunc := prefixProxyFuncMap[prefix]; proxyFunc != nil {
		return proxyFunc(transport, request, unversionedPath)
	}

	if isAdminOnlyRoute(request.Method, unversionedPath) {
		return transport.administratorOperation(request)
	}

	return transport.executeDockerRequest(request)
}

func (transport *Transport) executeDockerRequest(request *http.Request) (*http.Response, error) {
	response, err := transport.HTTPTransport.RoundTrip(request)

	if transport.endpoint.Type != portainer.EdgeAgentOnDockerEnvironment {
		return response, err
	}

	if err == nil {
		transport.reverseTunnelService.UpdateLastActivity(transport.endpoint.ID)
	}

	return response, err
}

// The agent serves these routes itself, matching each as a plain prefix of the
// path. It passes any other path under /v1 or /v2 to the engine unchanged, and
// Podman reads v1 and v2 as API versions, so the rest is the engine's own API.
var (
	agentV1Routes = []string{"/v1/agents", "/v1/browse", "/v1/host", "/v1/websocket"}
	agentV2Routes = []string{"/v2/agents", "/v2/browse", "/v2/dockerhub", "/v2/host", "/v2/kubernetes", "/v2/ping", "/v2/websocket"}
)

func hasAnyPrefix(requestPath string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool {
		return strings.HasPrefix(requestPath, prefix)
	})
}

func (transport *Transport) proxyAgentRequest(r *http.Request, unversionedPath string) (*http.Response, error) {
	if !hasAnyPrefix(unversionedPath, agentV2Routes) {
		return transport.administratorOperation(r)
	}

	requestPath := strings.TrimPrefix(unversionedPath, "/v2")

	switch {
	case strings.HasPrefix(requestPath, "/browse"):
		return transport.proxyAgentBrowseRequest(r, requestPath)
	case strings.HasPrefix(requestPath, "/dockerhub"):
		err := dockerhub.RewriteStatusRequest(r, transport.dataStore, nil, transport.endpoint.ID)
		if errors.Is(err, dockerhub.ErrRegistryAccessDenied) {
			return utils.WriteAccessDeniedResponse()
		} else if err != nil {
			return nil, err
		}
	}

	return transport.executeDockerRequest(r)
}

func (transport *Transport) proxyAdministratorRequest(r *http.Request, _ string) (*http.Response, error) {
	return transport.administratorOperation(r)
}

// The agent's v1 API takes the volume from the path: /v1/browse/{volumeID}/{action}.
func (transport *Transport) proxyAgentV1Request(r *http.Request, unversionedPath string) (*http.Response, error) {
	if !hasAnyPrefix(unversionedPath, agentV1Routes) {
		return transport.administratorOperation(r)
	}

	browsePath, isBrowse := strings.CutPrefix(unversionedPath, "/v1/browse")
	if !isBrowse {
		return transport.executeDockerRequest(r)
	}

	volumeID, _, hasAction := strings.Cut(strings.TrimPrefix(browsePath, "/"), "/")
	if !hasAction {
		volumeID = ""
	}

	return transport.agentBrowseOperation(r, volumeID)
}

func (transport *Transport) proxyAgentBrowseRequest(r *http.Request, _ string) (*http.Response, error) {
	return transport.agentBrowseOperation(r, r.URL.Query().Get("volumeID"))
}

// agentBrowseOperation browses a volume, which needs access to it, or with no
// volume the host, which needs an administrator.
func (transport *Transport) agentBrowseOperation(r *http.Request, volumeID string) (*http.Response, error) {
	if volumeID == "" {
		return transport.administratorOperation(r)
	}

	resourceID, err := transport.getVolumeResourceID(volumeID)
	if err != nil {
		return nil, err
	}

	return transport.restrictedResourceOperation(r, resourceID, volumeID, portainer.VolumeResourceControl, true)
}

func (transport *Transport) proxyConfigRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/configs/create":
		return transport.decorateGenericResourceCreationOperation(request, configObjectIdentifier, portainer.ConfigResourceControl)

	case "/configs":
		return transport.rewriteOperation(request, transport.configListOperation)

	default:
		// Assume /configs/{id} or /configs/{id}/update
		configID, _, _ := strings.Cut(strings.TrimPrefix(requestPath, "/configs/"), "/")

		switch request.Method {
		case http.MethodGet:
			return transport.rewriteOperation(request, transport.configInspectOperation)
		case http.MethodDelete:
			return transport.executeGenericResourceDeletionOperation(request, configID, configID, portainer.ConfigResourceControl)
		}

		return transport.restrictedResourceOperation(request, configID, configID, portainer.ConfigResourceControl, false)
	}
}

func (transport *Transport) proxyContainerRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/containers/create":
		return transport.decorateContainerCreationOperation(request, containerObjectIdentifier, portainer.ContainerResourceControl)

	case "/containers/prune":
		return transport.administratorOperation(request)

	case "/containers/json":
		return transport.rewriteOperationWithLabelFiltering(request, transport.containerListOperation)

	default:
		// This section assumes /containers/{id} or /containers/{id}/{action}, where {id} may contain slashes
		containerPath, ok := strings.CutPrefix(requestPath, "/containers/")
		if !ok {
			return transport.executeDockerRequest(request)
		}

		if request.Method == http.MethodDelete {
			return transport.executeGenericResourceDeletionOperation(request, containerPath, containerPath, portainer.ContainerResourceControl)
		}

		if containerID, ok := strings.CutSuffix(containerPath, "/attach/ws"); ok {
			return transport.restrictedResourceOperation(request, containerID, containerID, portainer.ContainerResourceControl, false)
		}

		containerID, action := containerPath, ""
		if i := strings.LastIndex(containerPath, "/"); i >= 0 {
			containerID, action = containerPath[:i], containerPath[i+1:]
		}

		switch action {
		case "json":
			return transport.rewriteOperation(request, transport.containerInspectOperation)
		case "update":
			return transport.decorateContainerUpdateOperation(request, containerID)
		case "exec":
			if request.Method == http.MethodPost {
				return transport.decorateExecCreationOperation(request, containerID)
			}
		}

		return transport.restrictedResourceOperation(request, containerID, containerID, portainer.ContainerResourceControl, false)
	}
}

func (transport *Transport) proxyCommitRequest(request *http.Request, _ string) (*http.Response, error) {
	containerIDs := request.URL.Query()["container"]
	if len(containerIDs) != 1 || containerIDs[0] == "" {
		return utils.WriteAccessDeniedResponse()
	}

	return transport.restrictedResourceOperation(request, containerIDs[0], containerIDs[0], portainer.ContainerResourceControl, false)
}

func (transport *Transport) proxyExecRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	execID := path.Base(path.Dir(unversionedPath))

	canAccess, err := transport.CanAccessExecContainer(request, request.Header.Get(portainer.PortainerAgentTargetHeader), execID)
	if err != nil {
		return nil, err
	}

	if !canAccess {
		return utils.WriteAccessDeniedResponse()
	}

	return transport.executeDockerRequest(request)
}

// CanAccessExecContainer reports whether the user that issued the request can access the container
// that owns the given exec instance
func (transport *Transport) CanAccessExecContainer(request *http.Request, nodeName string, execID string) (bool, error) {
	client, err := transport.dockerClientFactory.CreateClient(transport.endpoint, nodeName, nil)
	if err != nil {
		return false, err
	}
	defer logs.CloseAndLogErr(client)

	execInspect, err := client.ContainerExecInspect(request.Context(), execID)
	if err != nil {
		return false, err
	}

	return transport.canAccessResource(request, nodeName, execInspect.ContainerID, execInspect.ContainerID, portainer.ContainerResourceControl, false)
}

// ResolveAccessibleContainerID resolves the given container reference to its full ID when the user
// that issued the request can access that container, and returns an empty ID otherwise
func (transport *Transport) ResolveAccessibleContainerID(request *http.Request, nodeName string, containerID string) (string, error) {
	client, err := transport.dockerClientFactory.CreateClient(transport.endpoint, nodeName, nil)
	if err != nil {
		return "", err
	}
	defer logs.CloseAndLogErr(client)

	container, err := client.ContainerInspect(request.Context(), containerID)
	if err != nil {
		return "", err
	}

	canAccess, err := transport.canAccessResource(request, nodeName, container.ID, container.ID, portainer.ContainerResourceControl, false)
	if err != nil || !canAccess {
		return "", err
	}

	return container.ID, nil
}

func (transport *Transport) proxyServiceRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/services/create":
		return transport.decorateServiceCreationOperation(request)

	case "/services":
		return transport.rewriteOperation(request, transport.serviceListOperation)

	default:
		// This section assumes /services/**
		if match, _ := path.Match("/services/*/*", requestPath); match {
			// Handle /services/{id}/{action} requests
			serviceID := path.Base(path.Dir(requestPath))
			action := path.Base(requestPath)

			if action == "update" {
				return transport.decorateServiceUpdateOperation(request, serviceID)
			}

			return transport.restrictedResourceOperation(request, serviceID, serviceID, portainer.ServiceResourceControl, false)
		} else if match, _ := path.Match("/services/*", requestPath); match {
			// Handle /services/{id} requests
			serviceID := path.Base(requestPath)

			switch request.Method {
			case http.MethodGet:
				return transport.rewriteOperation(request, transport.serviceInspectOperation)
			case http.MethodDelete:
				return transport.executeGenericResourceDeletionOperation(request, serviceID, serviceID, portainer.ServiceResourceControl)
			}

			return transport.restrictedResourceOperation(request, serviceID, serviceID, portainer.ServiceResourceControl, false)
		}

		return transport.executeDockerRequest(request)
	}
}

func (transport *Transport) proxyVolumeRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/volumes/create":
		return transport.decorateVolumeResourceCreationOperation(request, portainer.VolumeResourceControl)

	case "/volumes/prune":
		return transport.administratorOperation(request)

	case "/volumes":
		return transport.rewriteOperation(request, transport.volumeListOperation)

	default:
		// Assume /volumes/{name}
		return transport.restrictedVolumeOperation(requestPath, request)
	}
}

func (transport *Transport) proxyNetworkRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/networks/create":
		return transport.decorateGenericResourceCreationOperation(request, networkObjectIdentifier, portainer.NetworkResourceControl)

	case "/networks":
		return transport.rewriteOperation(request, transport.networkListOperation)

	case "/networks/prune":
		return transport.administratorOperation(request)
	}

	// Assume /networks/{id} or /networks/{id}/{action}, where {id} may contain slashes
	networkID := strings.TrimPrefix(requestPath, "/networks/")

	switch request.Method {
	case http.MethodPost:
		if id, ok := strings.CutSuffix(networkID, "/connect"); ok {
			return transport.networkConnectionOperation(request, id)
		}

		if id, ok := strings.CutSuffix(networkID, "/disconnect"); ok {
			return transport.networkConnectionOperation(request, id)
		}

	case http.MethodGet:
		return transport.rewriteOperation(request, transport.networkInspectOperation)

	case http.MethodDelete:
		return transport.executeGenericResourceDeletionOperation(request, networkID, networkID, portainer.NetworkResourceControl)
	}

	return transport.restrictedResourceOperation(request, networkID, networkID, portainer.NetworkResourceControl, false)
}

func (transport *Transport) proxySecretRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/secrets/create":
		return transport.decorateGenericResourceCreationOperation(request, secretObjectIdentifier, portainer.SecretResourceControl)

	case "/secrets":
		return transport.rewriteOperation(request, transport.secretListOperation)

	default:
		// Assume /secrets/{id} or /secrets/{id}/update
		secretID, _, _ := strings.Cut(strings.TrimPrefix(requestPath, "/secrets/"), "/")

		switch request.Method {
		case http.MethodGet:
			return transport.rewriteOperation(request, transport.secretInspectOperation)
		case http.MethodDelete:
			return transport.executeGenericResourceDeletionOperation(request, secretID, secretID, portainer.SecretResourceControl)
		}

		return transport.restrictedResourceOperation(request, secretID, secretID, portainer.SecretResourceControl, false)
	}
}

func (transport *Transport) proxyNodeRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	// Assume /nodes/{id}
	if path.Base(requestPath) != "nodes" {
		return transport.administratorOperation(request)
	}

	return transport.executeDockerRequest(request)
}

func (transport *Transport) proxySwarmRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/swarm":
		return transport.rewriteOperation(request, swarmInspectOperation)
	default:
		// Assume /swarm/{action}
		return transport.administratorOperation(request)
	}
}

func (transport *Transport) proxyTaskRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/tasks":
		return transport.rewriteOperation(request, transport.taskListOperation)
	default:
		// Assume /tasks/{id}
		return transport.executeDockerRequest(request)
	}
}

func (transport *Transport) proxyBuildRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	if unversionedPath == "/build/prune" {
		return transport.administratorOperation(request)
	}

	if err := transport.authorizeBuildNetworks(request); err != nil {
		if errors.Is(err, ErrNetworkAccessForbidden) {
			return utils.WriteAccessDeniedResponse()
		}

		return nil, err
	}

	if err := transport.updateDefaultGitBranch(request); err != nil {
		return nil, err
	}

	return transport.interceptAndRewriteRequest(request, buildOperation)
}

func (transport *Transport) authorizeBuildNetworks(request *http.Request) error {
	networkModes, err := BuildNetworkModes(request)
	if err != nil {
		return err
	}

	networkNames := stackutils.ReferencedNetworkNames(networkModes)
	if len(networkNames) == 0 {
		return nil
	}

	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return err
	}

	if tokenData.Role == portainer.AdministratorRole {
		return nil
	}

	getClient := func() (*dockerclient.Client, error) {
		return transport.dockerClientFactory.CreateClient(transport.endpoint, request.Header.Get(portainer.PortainerAgentTargetHeader), nil)
	}

	return transport.authorizeReferencedNetworks(tokenData.ID, networkNames, getClient)
}

func (transport *Transport) updateDefaultGitBranch(request *http.Request) error {
	remote := request.URL.Query().Get("remote")
	if !strings.HasSuffix(remote, ".git") {
		return nil
	}

	repositoryURL := remote[:len(remote)-4]

	if err := ssrf.CheckURL(request.Context(), repositoryURL); err != nil {
		return err
	}

	latestCommitID, err := transport.gitService.LatestCommitID(
		request.Context(),
		repositoryURL,
		"",
		"",
		"",
		false,
	)
	if err != nil {
		return err
	}

	newRemote := fmt.Sprintf("%s#%s", remote, latestCommitID)

	q := request.URL.Query()
	q.Set("remote", newRemote)
	request.URL.RawQuery = q.Encode()

	return nil
}

func (transport *Transport) proxyImageRequest(request *http.Request, unversionedPath string) (*http.Response, error) {
	requestPath := unversionedPath

	switch requestPath {
	case "/images/create":
		return transport.replaceRegistryAuthenticationHeader(request, request.URL.Query().Get("fromImage"))
	case "/images/prune":
		return transport.administratorOperation(request)
	default:
		if path.Base(requestPath) == "push" && request.Method == http.MethodPost {
			image := strings.TrimSuffix(strings.TrimPrefix(requestPath, "/images/"), "/push")

			return transport.replaceRegistryAuthenticationHeader(request, image)
		}

		return transport.executeDockerRequest(request)
	}
}

func (transport *Transport) replaceRegistryAuthenticationHeader(request *http.Request, image string) (*http.Response, error) {
	if err := transport.decorateRegistryAuthenticationHeader(request, image); err != nil {
		return nil, err
	}

	return transport.decorateGenericResourceCreationOperation(request, serviceObjectIdentifier, portainer.ServiceResourceControl)
}

func (transport *Transport) decorateRegistryAuthenticationHeader(request *http.Request, image string) error {
	accessContext, err := transport.createRegistryAccessContext(request)
	if err != nil {
		return err
	}

	originalHeader := request.Header.Get("X-Registry-Auth")

	if originalHeader == "" {
		return nil
	}

	decodedHeaderData, err := base64.StdEncoding.DecodeString(originalHeader)
	if err != nil {
		return err
	}

	var originalHeaderData portainerRegistryAuthenticationHeader
	if err := json.Unmarshal(decodedHeaderData, &originalHeaderData); err != nil {
		return err
	}

	// Delete header and exist function without error if Front End
	// passes empty json. This is to restore original behavior which
	// never originally passed this header
	if string(decodedHeaderData) == "{}" {
		request.Header.Del("X-Registry-Auth")

		return nil
	}

	// Only set X-Registry-Auth if registryId is defined
	if originalHeaderData.RegistryId == nil {
		return nil
	}

	authenticationHeader, err := createRegistryAuthenticationHeader(transport.dataStore, *originalHeaderData.RegistryId, image, accessContext)
	if err != nil {
		return err
	}

	headerData, err := json.Marshal(authenticationHeader)
	if err != nil {
		return err
	}

	request.Header.Set("X-Registry-Auth", base64.URLEncoding.EncodeToString(headerData))

	return nil
}

func (transport *Transport) restrictedResourceOperation(request *http.Request, resourceID string, dockerResourceID string, resourceType portainer.ResourceControlType, volumeBrowseRestrictionCheck bool) (*http.Response, error) {
	canAccess, err := transport.canAccessResource(request, request.Header.Get(portainer.PortainerAgentTargetHeader), resourceID, dockerResourceID, resourceType, volumeBrowseRestrictionCheck)
	if err != nil {
		return nil, err
	}

	if !canAccess {
		return utils.WriteAccessDeniedResponse()
	}

	return transport.executeDockerRequest(request)
}

func (transport *Transport) canAccessResource(request *http.Request, nodeName string, resourceID string, dockerResourceID string, resourceType portainer.ResourceControlType, volumeBrowseRestrictionCheck bool) (bool, error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return false, err
	}

	if tokenData.Role == portainer.AdministratorRole {
		return true, nil
	}

	if volumeBrowseRestrictionCheck {
		securitySettings, err := transport.fetchEndpointSecuritySettings()
		if err != nil {
			return false, err
		}

		if !securitySettings.AllowVolumeBrowserForRegularUsers {
			return false, nil
		}
	}

	teamMemberships, err := transport.dataStore.TeamMembership().TeamMembershipsByUserID(tokenData.ID)
	if err != nil {
		return false, err
	}

	userTeamIDs := authorization.TeamIDs(teamMemberships)

	resourceControls, err := transport.dataStore.ResourceControl().ReadAll()
	if err != nil {
		return false, err
	}

	getClient := func() (*dockerclient.Client, error) {
		return transport.dockerClientFactory.CreateClient(transport.endpoint, nodeName, nil)
	}

	return transport.userCanAccessResource(tokenData.ID, userTeamIDs, resourceControls, getClient, resourceID, dockerResourceID, resourceType)
}

func (transport *Transport) userCanAccessResources(userID portainer.UserID, resourceIDs []string, resourceType portainer.ResourceControlType, getClient func() (*dockerclient.Client, error)) (bool, error) {
	if len(resourceIDs) == 0 {
		return true, nil
	}

	teamMemberships, err := transport.dataStore.TeamMembership().TeamMembershipsByUserID(userID)
	if err != nil {
		return false, err
	}

	userTeamIDs := authorization.TeamIDs(teamMemberships)

	resourceControls, err := transport.dataStore.ResourceControl().ReadAll()
	if err != nil {
		return false, err
	}

	for _, resourceID := range resourceIDs {
		canAccess, err := transport.userCanAccessResource(userID, userTeamIDs, resourceControls, getClient, resourceID, "", resourceType)
		if err != nil {
			return false, err
		}

		if !canAccess {
			return false, nil
		}
	}

	return true, nil
}

func (transport *Transport) userCanAccessResource(userID portainer.UserID, userTeamIDs []portainer.TeamID, resourceControls []portainer.ResourceControl, getClient func() (*dockerclient.Client, error), resourceID string, dockerResourceID string, resourceType portainer.ResourceControlType) (bool, error) {
	resourceControl := authorization.GetResourceControlByResourceIDAndType(resourceID, resourceType, resourceControls)
	if resourceControl != nil {
		return authorization.UserCanAccessResource(userID, userTeamIDs, resourceControl), nil
	}

	client, err := getClient()
	if err != nil {
		return false, err
	}
	defer logs.CloseAndLogErr(client)

	// the resourceID may be the resource name (as it's a valid proxy call to use the name and not the UUID)
	// so get the real resource ID and retry with it
	resourceID, err = getDockerResourceUUID(client, resourceType, resourceID)
	if err != nil {
		return false, err
	}

	resourceControl = authorization.GetResourceControlByResourceIDAndType(resourceID, resourceType, resourceControls)
	if resourceControl != nil {
		return authorization.UserCanAccessResource(userID, userTeamIDs, resourceControl), nil
	}

	// If we still can't find the RC by provided ID or "real" (docker-extracted) ID
	// it means this resource was created outside of portainer,
	// is part of a Docker service or part of a Docker Swarm/Compose stack.
	if dockerResourceID == "" {
		dockerResourceID = resourceID
	}
	inheritedResourceControl, err := transport.getInheritedResourceControlFromServiceOrStack(client, dockerResourceID, resourceType, resourceControls)
	if err != nil {
		return false, err
	}

	return inheritedResourceControl != nil && authorization.UserCanAccessResource(userID, userTeamIDs, inheritedResourceControl), nil
}

func getDockerResourceUUID(client *dockerclient.Client, resourceType portainer.ResourceControlType, resourceId string) (string, error) {
	switch resourceType {
	case portainer.NetworkResourceControl:
		network, err := client.NetworkInspect(context.Background(), resourceId, network.InspectOptions{})
		if err != nil {
			return "", err
		}
		return network.ID, nil

	case portainer.ContainerResourceControl:
		container, err := client.ContainerInspect(context.Background(), resourceId)
		if err != nil {
			return "", err
		}
		return container.ID, nil

	case portainer.VolumeResourceControl:
		// volumes don't have an UUID and their UACresourceID has a particular construct that makes them unique
		// e.g. fmt.Sprintf("%s_%s", volumeName, dockerID)
		// see transport.getVolumeResourceID() / FetchDockerID()
		// FetchDockerID fetches info.Swarm.Cluster.ID if environment(endpoint) is swarm and info.ID otherwise
		// So: return empty ID but without error
		return "", nil

	case portainer.ServiceResourceControl:
		service, _, err := client.ServiceInspectWithRaw(context.Background(), resourceId, swarm.ServiceInspectOptions{})
		if err != nil {
			return "", err
		}
		return service.ID, nil

	case portainer.ConfigResourceControl:
		config, _, err := client.ConfigInspectWithRaw(context.Background(), resourceId)
		if err != nil {
			return "", err
		}
		return config.ID, nil

	case portainer.SecretResourceControl:
		secret, _, err := client.SecretInspectWithRaw(context.Background(), resourceId)
		if err != nil {
			return "", err
		}
		return secret.ID, nil

	}
	return "", fmt.Errorf("Unknown resource type %v", resourceType)
}

// rewriteOperationWithLabelFiltering will create a new operation context with data that will be used
// to decorate the original request's response as well as retrieve all the black listed labels
// to filter the resources.
func (transport *Transport) rewriteOperationWithLabelFiltering(request *http.Request, operation restrictedOperationRequest) (*http.Response, error) {
	operationContext, err := transport.createOperationContext(request)
	if err != nil {
		return nil, err
	}

	settings, err := transport.dataStore.Settings().Settings()
	if err != nil {
		return nil, err
	}

	executor := &operationExecutor{
		operationContext: operationContext,
		labelBlackList:   settings.BlackListedLabels,
	}

	return transport.executeRequestAndRewriteResponse(request, operation, executor)
}

// rewriteOperation will create a new operation context with data that will be used
// to decorate the original request's response.
func (transport *Transport) rewriteOperation(request *http.Request, operation restrictedOperationRequest) (*http.Response, error) {
	operationContext, err := transport.createOperationContext(request)
	if err != nil {
		return nil, err
	}

	executor := &operationExecutor{
		operationContext: operationContext,
	}

	return transport.executeRequestAndRewriteResponse(request, operation, executor)
}

func (transport *Transport) interceptAndRewriteRequest(request *http.Request, operation operationRequest) (*http.Response, error) {
	if err := operation(request); err != nil {
		return nil, err
	}

	return transport.executeDockerRequest(request)
}

// decorateGenericResourceCreationResponse extracts the response as a JSON object, extracts the resource identifier from that object based
// on the resourceIdentifierAttribute parameter then generate a new resource control associated to that resource
// with a random token and rewrites the response by decorating the original response with a ResourceControl object.
// The generic Docker API response format is JSON object:
// https://docs.docker.com/engine/api/v1.37/#operation/ContainerCreate
// https://docs.docker.com/engine/api/v1.37/#operation/NetworkCreate
// https://docs.docker.com/engine/api/v1.37/#operation/VolumeCreate
// https://docs.docker.com/engine/api/v1.37/#operation/ServiceCreate
// https://docs.docker.com/engine/api/v1.37/#operation/SecretCreate
// https://docs.docker.com/engine/api/v1.37/#operation/ConfigCreate
func (transport *Transport) decorateGenericResourceCreationResponse(response *http.Response, resourceIdentifierAttribute string, resourceType portainer.ResourceControlType, userID portainer.UserID) error {
	responseObject, err := utils.GetResponseAsJSONObject(response)
	if err != nil {
		return err
	}

	if responseObject[resourceIdentifierAttribute] == nil {
		log.Error().Msg("missing identifier in Docker resource creation response")

		return errors.New("missing identifier in Docker resource creation response")
	}

	resourceID := responseObject[resourceIdentifierAttribute].(string)

	resourceControl, err := transport.createPrivateResourceControl(resourceID, resourceType, userID)
	if err != nil {
		return err
	}

	responseObject = decorateObject(responseObject, resourceControl)

	setDockerCreationLocation(response, resourceID)

	return utils.RewriteResponse(response, responseObject, http.StatusCreated)
}

func setDockerCreationLocation(response *http.Response, resourceID string) {
	if response.Header == nil {
		response.Header = make(http.Header)
	}

	// Keep this reference relative so the client resolves it against the original
	// Portainer proxy URL. The request URL has already been stripped and rewritten
	// for the upstream Docker endpoint by the time this response is decorated.
	response.Header.Set("Location", resourceID)
}

func (transport *Transport) decorateGenericResourceCreationOperation(request *http.Request, resourceIdentifierAttribute string, resourceType portainer.ResourceControlType) (*http.Response, error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return nil, err
	}

	response, err := transport.executeDockerRequest(request)
	if err != nil {
		return response, err
	}

	if response.StatusCode == http.StatusCreated || response.StatusCode == http.StatusOK {
		err = transport.decorateGenericResourceCreationResponse(response, resourceIdentifierAttribute, resourceType, tokenData.ID)
	}

	return response, err
}

func (transport *Transport) executeGenericResourceDeletionOperation(request *http.Request, resourceIdentifierAttribute string, volumeName string, resourceType portainer.ResourceControlType) (*http.Response, error) {
	response, err := transport.restrictedResourceOperation(request, resourceIdentifierAttribute, volumeName, resourceType, false)
	if err != nil {
		return response, err
	}

	if response.StatusCode != http.StatusNoContent && response.StatusCode != http.StatusOK {
		return response, nil
	}

	resourceControl, err := transport.dataStore.ResourceControl().ResourceControlByResourceIDAndType(resourceIdentifierAttribute, resourceType)
	if dataservices.IsErrObjectNotFound(err) {
		return response, nil
	} else if err != nil {
		return response, err
	}

	if resourceControl != nil {
		err = transport.dataStore.ResourceControl().Delete(resourceControl.ID)
	}

	return response, err
}

func (transport *Transport) executeRequestAndRewriteResponse(request *http.Request, operation restrictedOperationRequest, executor *operationExecutor) (*http.Response, error) {
	response, err := transport.executeDockerRequest(request)
	if err != nil {
		return response, err
	}

	if response.StatusCode == http.StatusOK {
		err = operation(response, executor)
	}

	return response, err
}

// administratorOperation ensures that the user has administrator privileges
// before executing the original request.
func (transport *Transport) administratorOperation(request *http.Request) (*http.Response, error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return nil, err
	}

	if tokenData.Role != portainer.AdministratorRole {
		return utils.WriteAccessDeniedResponse()
	}

	return transport.executeDockerRequest(request)
}

func (transport *Transport) createRegistryAccessContext(request *http.Request) (*registryAccessContext, error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return nil, err
	}

	accessContext := &registryAccessContext{
		isAdmin:    true,
		endpointID: transport.endpoint.ID,
	}

	user, err := transport.dataStore.User().Read(tokenData.ID)
	if err != nil {
		return nil, err
	}
	accessContext.user = user

	registries, err := transport.dataStore.Registry().ReadAll()
	if err != nil {
		return nil, err
	}
	accessContext.registries = registries

	if user.Role == portainer.AdministratorRole {
		return accessContext, nil
	}

	accessContext.isAdmin = false

	teamMemberships, err := transport.dataStore.TeamMembership().TeamMembershipsByUserID(tokenData.ID)
	if err != nil {
		return nil, err
	}

	accessContext.teamMemberships = teamMemberships

	return accessContext, nil
}

func (transport *Transport) createOperationContext(request *http.Request) (*restrictedDockerOperationContext, error) {
	var err error
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return nil, err
	}

	resourceControls, err := transport.dataStore.ResourceControl().ReadAll()
	if err != nil {
		return nil, err
	}

	operationContext := &restrictedDockerOperationContext{
		isAdmin:          true,
		userID:           tokenData.ID,
		resourceControls: resourceControls,
	}

	if tokenData.Role == portainer.AdministratorRole {
		return operationContext, nil
	}

	operationContext.isAdmin = false

	teamMemberships, err := transport.dataStore.TeamMembership().TeamMembershipsByUserID(tokenData.ID)
	if err != nil {
		return nil, err
	}

	operationContext.userTeamIDs = authorization.TeamIDs(teamMemberships)

	return operationContext, nil
}

func (transport *Transport) isAdminOrEndpointAdmin(request *http.Request) (bool, error) {
	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return false, err
	}

	return tokenData.Role == portainer.AdministratorRole, nil
}

func (transport *Transport) fetchEndpointSecuritySettings() (*portainer.EndpointSecuritySettings, error) {
	endpoint, err := transport.dataStore.Endpoint().Endpoint(transport.endpoint.ID)
	if err != nil {
		return nil, err
	}

	return &endpoint.SecuritySettings, nil
}
