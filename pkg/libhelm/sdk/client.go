package sdk

import (
	"net/http"
	"net/url"

	"github.com/pkg/errors"
	"github.com/portainer/portainer/pkg/libhelm/options"
	"github.com/rs/zerolog/log"
	slogzerolog "github.com/samber/slog-zerolog/v2"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

// newRESTClientGetter creates a custom RESTClientGetter using the provided client config
type clientConfigGetter struct {
	clientConfig clientcmd.ClientConfig
	namespace    string
	bypassProxy  bool
}

// namespaceOrDefault returns "default" for an empty namespace. Actions that
// operate on a single release pass their namespace through this before calling
// initActionConfig, so an omitted namespace resolves to "default" rather than
// initializing the release storage cluster-wide.
func namespaceOrDefault(namespace string) string {
	if namespace == "" {
		return "default"
	}
	return namespace
}

// initActionConfig initializes the action configuration scoped to the given
// namespace, which may be empty: an empty namespace initializes the release
// storage cluster-wide, which is how `helm list --all-namespaces` sees
// releases in every namespace (action.List.AllNamespaces alone does not widen
// the storage scope).
//
// releaseStorage, when non-nil, backs the release storage driver instead of the
// client derived from k8sAccess. Only the read paths offer it; see
// options.ReleaseStorage.
func (hspm *HelmSDKPackageManager) initActionConfig(actionConfig *action.Configuration, namespace string, k8sAccess *options.KubernetesClusterAccess, releaseStorage options.ReleaseStorage) error {
	// Setup logging for Helm SDK using zerolog
	logger := log.With().Str("context", "HelmClient").Logger()
	logOptions := slogzerolog.Option{
		Logger: &(logger),
	}
	actionConfig.SetLogger(logOptions.NewZerologHandler())

	if k8sAccess == nil {
		// Use default kubeconfig
		settings := cli.New()
		clientGetter := settings.RESTClientGetter()
		if err := actionConfig.Init(clientGetter, namespace, "secret"); err != nil {
			return err
		}

		return useReleaseStorage(actionConfig, namespace, releaseStorage)
	}

	// Create client config
	configAPI := generateConfigAPI(namespace, k8sAccess)
	clientConfig := clientcmd.NewDefaultClientConfig(*configAPI, &clientcmd.ConfigOverrides{})

	// Create a custom RESTClientGetter that uses our in-memory config
	clientGetter, err := newRESTClientGetter(clientConfig, namespace, k8sAccess.BypassProxy)
	if err != nil {
		log.Error().
			Str("context", "HelmClient").
			Str("cluster_name", k8sAccess.ClusterName).
			Str("cluster_url", k8sAccess.ClusterServerURL).
			Str("user_name", k8sAccess.UserName).
			Err(err).
			Msg("failed to create client getter")
		return err
	}

	if err := actionConfig.Init(clientGetter, namespace, "secret"); err != nil {
		return err
	}

	return useReleaseStorage(actionConfig, namespace, releaseStorage)
}

// useReleaseStorage repoints the release storage driver at the supplied client,
// leaving actionConfig.KubeClient on the caller's own credentials so live cluster
// access still goes through Kubernetes RBAC. A nil client leaves the storage as
// actionConfig.Init built it.
func useReleaseStorage(actionConfig *action.Configuration, namespace string, releaseStorage options.ReleaseStorage) error {
	if releaseStorage == nil {
		return nil
	}

	secretsDriver := driver.NewSecrets(releaseStorage.Secrets(namespace))
	secretsDriver.SetLogger(actionConfig.Logger().Handler())
	actionConfig.Releases = storage.Init(secretsDriver)

	return nil
}

// generateConfigAPI generates a new kubeconfig configuration
func generateConfigAPI(namespace string, k8sAccess *options.KubernetesClusterAccess) *api.Config {
	// Create in-memory kubeconfig configuration
	configAPI := api.NewConfig()

	// Create cluster
	cluster := api.NewCluster()
	cluster.Server = k8sAccess.ClusterServerURL

	if k8sAccess.CertificateAuthorityFile != "" {
		// If we have a CA file, use it
		cluster.CertificateAuthority = k8sAccess.CertificateAuthorityFile
		cluster.TLSServerName = k8sAccess.TLSServerName
	} else {
		// Otherwise skip TLS verification
		cluster.InsecureSkipTLSVerify = true
	}

	// Create auth info with token
	authInfo := api.NewAuthInfo()
	authInfo.Token = k8sAccess.AuthToken

	// Create context
	context := api.NewContext()
	context.Cluster = k8sAccess.ClusterName
	context.AuthInfo = k8sAccess.UserName
	context.Namespace = namespace

	// Add to config
	configAPI.Clusters[k8sAccess.ClusterName] = cluster
	configAPI.AuthInfos[k8sAccess.UserName] = authInfo
	configAPI.Contexts[k8sAccess.ContextName] = context
	configAPI.CurrentContext = k8sAccess.ContextName

	return configAPI
}

func newRESTClientGetter(clientConfig clientcmd.ClientConfig, namespace string, bypassProxy bool) (*clientConfigGetter, error) {
	if clientConfig == nil {
		log.Error().
			Str("context", "HelmClient").
			Msg("client config is nil")

		return nil, errors.New("client config provided during the helm client initialization was nil. Check the kubernetes cluster access configuration")
	}

	return &clientConfigGetter{
		clientConfig: clientConfig,
		namespace:    namespace,
		bypassProxy:  bypassProxy,
	}, nil
}

func (c *clientConfigGetter) ToRESTConfig() (*rest.Config, error) {
	if c.clientConfig == nil {
		log.Error().
			Str("context", "HelmClient").
			Msg("client config is nil")

		return nil, errors.New("client config provided during the helm client initialization was nil. Check the kubernetes cluster access configuration")
	}

	config, err := c.clientConfig.ClientConfig()
	if err != nil || !c.bypassProxy {
		return config, err
	}

	config.Proxy = noProxy

	return config, nil
}

// noProxy sends every request directly, whatever HTTPS_PROXY says
func noProxy(*http.Request) (*url.URL, error) {
	return nil, nil
}

func (c *clientConfigGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	config, err := c.ToRESTConfig()
	if err != nil {
		return nil, err
	}

	// Create the discovery client
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return nil, err
	}

	// Wrap the discovery client with a cached discovery client
	return memory.NewMemCacheClient(discoveryClient), nil
}

func (c *clientConfigGetter) ToRESTMapper() (meta.RESTMapper, error) {
	discoveryClient, err := c.ToDiscoveryClient()
	if err != nil {
		return nil, err
	}

	// Create a REST mapper from the discovery client
	return restmapper.NewDeferredDiscoveryRESTMapper(discoveryClient), nil
}

func (c *clientConfigGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	return c.clientConfig
}
