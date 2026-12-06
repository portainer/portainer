package exec

import (
	"context"
	"fmt"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/proxy"
	"github.com/portainer/portainer/api/http/proxy/factory"
	"github.com/portainer/portainer/api/http/proxy/factory/kubernetes"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/agentidentity"
	"github.com/portainer/portainer/pkg/agentsign"
	"github.com/portainer/portainer/pkg/libkubectl"

	"github.com/pkg/errors"
)

// KubernetesDeployer represents a service to deploy resources inside a Kubernetes environment(endpoint).
type KubernetesDeployer struct {
	dataStore                   dataservices.DataStore
	reverseTunnelService        portainer.ReverseTunnelService
	signatureService            portainer.DigitalSignatureService
	kubernetesClientFactory     *cli.ClientFactory
	kubernetesTokenCacheManager *kubernetes.TokenCacheManager
	proxyManager                *proxy.Manager
}

// NewKubernetesDeployer initializes a new KubernetesDeployer service.
func NewKubernetesDeployer(kubernetesTokenCacheManager *kubernetes.TokenCacheManager, kubernetesClientFactory *cli.ClientFactory, datastore dataservices.DataStore, reverseTunnelService portainer.ReverseTunnelService, signatureService portainer.DigitalSignatureService, proxyManager *proxy.Manager) *KubernetesDeployer {
	return &KubernetesDeployer{
		dataStore:                   datastore,
		reverseTunnelService:        reverseTunnelService,
		signatureService:            signatureService,
		kubernetesClientFactory:     kubernetesClientFactory,
		kubernetesTokenCacheManager: kubernetesTokenCacheManager,
		proxyManager:                proxyManager,
	}
}

// getToken returns the service account token a deploy by userID acts with, and
// the identity an agent acts as for it. An agent has no administrator token, so
// an administrator gets "" and the agent's own identity.
func (deployer *KubernetesDeployer) getToken(userID portainer.UserID, endpoint *portainer.Endpoint, setLocalAdminToken bool) (string, agentidentity.Identity, error) {
	kubeCLI, err := deployer.kubernetesClientFactory.GetPrivilegedKubeClient(endpoint)
	if err != nil {
		return "", agentidentity.Identity{}, err
	}

	tokenCache := deployer.kubernetesTokenCacheManager.GetOrCreateTokenCache(endpoint.ID)

	tokenManager, err := kubernetes.NewTokenManager(kubeCLI, deployer.dataStore, tokenCache, setLocalAdminToken)
	if err != nil {
		return "", agentidentity.Identity{}, err
	}

	user, err := deployer.dataStore.User().Read(userID)
	if err != nil {
		return "", agentidentity.Identity{}, errors.Wrap(err, "failed to fetch the user")
	}

	if user.Role == portainer.AdministratorRole {
		return tokenManager.GetAdminServiceAccountToken(), agentidentity.Privileged(agentsign.ReasonAdmin), nil
	}

	token, err := tokenManager.GetUserServiceAccountToken(int(user.ID), endpoint.ID)
	if err != nil {
		return "", agentidentity.Identity{}, err
	}

	identity, err := agentidentity.User(token)
	if err != nil {
		return "", agentidentity.Identity{}, errors.Wrap(err, "can not get a valid user service account token")
	}

	return token, identity, nil
}

// Deploy upserts Kubernetes resources defined in manifest(s)
func (deployer *KubernetesDeployer) Deploy(ctx context.Context, userID portainer.UserID, endpoint *portainer.Endpoint, resources []string, namespace string) (string, error) {
	return deployer.command(ctx, "apply", userID, endpoint, resources, namespace)
}

// Remove deletes Kubernetes resources defined in manifest(s)
func (deployer *KubernetesDeployer) Remove(ctx context.Context, userID portainer.UserID, endpoint *portainer.Endpoint, resources []string, namespace string) (string, error) {
	return deployer.command(ctx, "delete", userID, endpoint, resources, namespace)
}

func (deployer *KubernetesDeployer) command(ctx context.Context, operation string, userID portainer.UserID, endpoint *portainer.Endpoint, resources []string, namespace string) (string, error) {
	token, identity, err := deployer.getToken(userID, endpoint, endpoint.Type == portainer.KubernetesLocalEnvironment)
	if err != nil {
		return "", errors.Wrap(err, "failed generating a user token")
	}

	serverURL := libkubectl.InClusterServerURL
	if endpoint.Type == portainer.AgentOnKubernetesEnvironment || endpoint.Type == portainer.EdgeAgentOnKubernetesEnvironment {
		url, proxy, err := deployer.getAgentURL(endpoint, identity)
		if err != nil {
			return "", errors.WithMessage(err, "failed generating endpoint URL")
		}
		defer proxy.Close()

		serverURL = url
	}

	clientAccess, insecure := libkubectl.NewClientAccess(serverURL, token)
	client, err := libkubectl.NewClient(clientAccess, namespace, "", insecure)
	if err != nil {
		return "", errors.Wrap(err, "failed to create kubectl client")
	}

	operations := map[string]func(context.Context, []string) (string, error){
		"apply":  client.ApplyDynamic,
		"delete": client.DeleteDynamic,
	}

	operationFunc, ok := operations[operation]
	if !ok {
		return "", errors.Errorf("unsupported operation: %s", operation)
	}

	output, err := operationFunc(ctx, resources)
	if err != nil {
		return "", errors.Wrapf(err, "failed to execute kubectl %s command", operation)
	}

	return output, nil
}

func (deployer *KubernetesDeployer) getAgentURL(endpoint *portainer.Endpoint, identity agentidentity.Identity) (string, *factory.ProxyServer, error) {
	proxy, err := deployer.proxyManager.CreateKubernetesDeployerAgentProxyServer(endpoint, identity)
	if err != nil {
		return "", nil, err
	}

	return fmt.Sprintf("http://127.0.0.1:%d/kubernetes", proxy.Port), proxy, nil
}
