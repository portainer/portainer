package proxy

import (
	"errors"
	"net/http"
	"strconv"
	"sync"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/http/proxy/factory"
	"github.com/portainer/portainer/api/http/proxy/factory/kubernetes"
	"github.com/portainer/portainer/api/kubernetes/cli"
)

var ErrProxyFactoryNotInitialized = errors.New("proxy factory not initialized")

// Manager represents a service used to manage proxies to environments (endpoints) and extensions.
type Manager struct {
	proxyFactory     *factory.ProxyFactory
	endpointProxies  sync.Map
	k8sClientFactory *cli.ClientFactory
}

// NewManager initializes a new proxy Service
func NewManager(kubernetesClientFactory *cli.ClientFactory) *Manager {
	return &Manager{
		k8sClientFactory: kubernetesClientFactory,
	}
}

func (manager *Manager) NewProxyFactory(dataStore dataservices.DataStore, signatureService portainer.DigitalSignatureService, tunnelService portainer.ReverseTunnelService, clientFactory *dockerclient.ClientFactory, kubernetesClientFactory *cli.ClientFactory, kubernetesTokenCacheManager *kubernetes.TokenCacheManager, gitService portainer.GitService, snapshotService portainer.SnapshotService, jwtService portainer.JWTService) {
	manager.proxyFactory = factory.NewProxyFactory(dataStore, signatureService, tunnelService, clientFactory, kubernetesClientFactory, kubernetesTokenCacheManager, gitService, snapshotService, jwtService)
}

// CreateAndRegisterEndpointProxy creates a new HTTP reverse proxy based on environment(endpoint) properties and adds it to the registered proxies.
// It can also be used to create a new HTTP reverse proxy and replace an already registered proxy.
func (manager *Manager) CreateAndRegisterEndpointProxy(endpoint *portainer.Endpoint) (http.Handler, error) {
	if manager.proxyFactory == nil {
		return nil, ErrProxyFactoryNotInitialized
	}

	proxy, err := manager.proxyFactory.NewEndpointProxy(endpoint)
	if err != nil {
		return nil, err
	}

	manager.endpointProxies.Store(strconv.Itoa(int(endpoint.ID)), proxy)

	return proxy, nil
}

// CreateAgentProxyServer creates a new HTTP reverse proxy based on environment(endpoint) properties and and adds it to the registered proxies.
// It can also be used to create a new HTTP reverse proxy and replace an already registered proxy.
func (manager *Manager) CreateAgentProxyServer(endpoint *portainer.Endpoint) (*factory.ProxyServer, error) {
	if manager.proxyFactory == nil {
		return nil, ErrProxyFactoryNotInitialized
	}

	return manager.proxyFactory.NewAgentProxy(endpoint)
}

// CreateKubernetesDeployerAgentProxyServer creates a new local HTTP reverse
// proxy that sends the given, already-resolved Kubernetes ServiceAccount token
// to the agent, so the agent proxies the request as that identity instead of
// falling back to its own credentials.
func (manager *Manager) CreateKubernetesDeployerAgentProxyServer(endpoint *portainer.Endpoint, token string) (*factory.ProxyServer, error) {
	if manager.proxyFactory == nil {
		return nil, ErrProxyFactoryNotInitialized
	}

	return manager.proxyFactory.NewKubernetesDeployerAgentProxy(endpoint, token)
}

// GetEndpointProxy returns the proxy associated to a key
func (manager *Manager) GetEndpointProxy(endpoint *portainer.Endpoint) http.Handler {
	proxy, ok := manager.endpointProxies.Load(strconv.Itoa(int(endpoint.ID)))
	if !ok {
		return nil
	}

	return proxy.(http.Handler)
}

// DeleteEndpointProxy deletes the proxy associated to a key
// and cleans the k8s environment(endpoint) client cache. DeleteEndpointProxy
// is currently only called for edge connection clean up and when endpoint is updated
func (manager *Manager) DeleteEndpointProxy(endpointID portainer.EndpointID) {
	manager.endpointProxies.Delete(strconv.Itoa(int(endpointID)))

	if manager.k8sClientFactory != nil {
		manager.k8sClientFactory.RemoveKubeClient(endpointID)
	}
}

// CreateGitlabProxy creates a new HTTP reverse proxy that can be used to send requests to the Gitlab API
func (manager *Manager) CreateGitlabProxy(url string) (http.Handler, error) {
	if manager.proxyFactory == nil {
		return nil, ErrProxyFactoryNotInitialized
	}

	return manager.proxyFactory.NewGitlabProxy(url)
}
