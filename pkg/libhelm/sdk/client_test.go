package sdk

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/portainer/portainer/pkg/libhelm/options"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v4/pkg/action"
	sdkrelease "helm.sh/helm/v4/pkg/release"
	releasecommon "helm.sh/helm/v4/pkg/release/common"
	releasev1 "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage/driver"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

func Test_InitActionConfig(t *testing.T) {
	t.Parallel()
	hspm := NewHelmSDKPackageManager()

	t.Run("with nil k8sAccess should use default kubeconfig", func(t *testing.T) {
		actionConfig := new(action.Configuration)
		err := hspm.initActionConfig(actionConfig, "default", nil, nil)

		// The function should not fail by design, even when not running in a k8s environment
		require.NoError(t, err, "should not return error when not in k8s environment")
	})

	t.Run("with k8sAccess should create in-memory config", func(t *testing.T) {
		actionConfig := new(action.Configuration)
		k8sAccess := &options.KubernetesClusterAccess{
			ClusterServerURL: "https://kubernetes.default.svc",
			AuthToken:        "test-token",
		}

		// The function should not fail by design
		err := hspm.initActionConfig(actionConfig, "default", k8sAccess, nil)
		require.NoError(t, err, "should not return error when using in-memory config")
	})

	t.Run("with k8sAccess and CA file should create config with CA", func(t *testing.T) {
		actionConfig := new(action.Configuration)
		k8sAccess := &options.KubernetesClusterAccess{
			ClusterServerURL:         "https://kubernetes.default.svc",
			AuthToken:                "test-token",
			CertificateAuthorityFile: "/path/to/ca.crt",
		}

		// The function should not fail by design
		err := hspm.initActionConfig(actionConfig, "default", k8sAccess, nil)
		require.NoError(t, err, "should not return error when using in-memory config with CA")
	})

	t.Run("with release storage the driver reads through the supplied client", func(t *testing.T) {
		storageClient := fake.NewClientset()
		seedRelease(t, storageClient, "portainer", "demo")

		actionConfig := new(action.Configuration)
		k8sAccess := &options.KubernetesClusterAccess{
			ClusterServerURL: "https://kubernetes.default.svc",
			AuthToken:        "test-token",
		}
		require.NoError(t, hspm.initActionConfig(actionConfig, "portainer", k8sAccess, storageClient.CoreV1()))

		releases, err := actionConfig.Releases.List(func(sdkrelease.Releaser) bool { return true })
		require.NoError(t, err, "the storage driver should read through the supplied client")
		require.Len(t, releases, 1)

		found, err := releaserToV1Release(releases[0])
		require.NoError(t, err)
		assert.Equal(t, "demo", found.Name)
	})

	t.Run("without release storage the driver cannot see the supplied client's releases", func(t *testing.T) {
		storageClient := fake.NewClientset()
		seedRelease(t, storageClient, "portainer", "demo")

		actionConfig := new(action.Configuration)
		k8sAccess := &options.KubernetesClusterAccess{
			ClusterServerURL: "https://kubernetes.default.svc",
			AuthToken:        "test-token",
		}
		require.NoError(t, hspm.initActionConfig(actionConfig, "portainer", k8sAccess, nil))

		// The caller's credentials point at an unreachable cluster, so this either errors
		// or comes back empty. What matters is that the seeded release is not visible.
		releases, err := actionConfig.Releases.List(func(sdkrelease.Releaser) bool { return true })
		if err == nil {
			assert.Empty(t, releases)
		}
	})
}

// seedRelease writes a Helm release record through the secret driver itself, so the
// stored encoding is whatever the driver expects to read back.
func seedRelease(t *testing.T, client *fake.Clientset, namespace, name string) {
	t.Helper()

	seeded := driver.NewSecrets(client.CoreV1().Secrets(namespace))
	err := seeded.Create(fmt.Sprintf("sh.helm.release.v1.%s.v1", name), &releasev1.Release{
		Name:      name,
		Namespace: namespace,
		Version:   1,
		Info:      &releasev1.Info{Status: releasecommon.StatusDeployed},
	})
	require.NoError(t, err)
}

func Test_ClientConfigGetter(t *testing.T) {
	t.Parallel()
	is := assert.New(t)

	// Create a mock client config
	configAPI := api.NewConfig()

	// Create cluster
	cluster := api.NewCluster()
	cluster.Server = "https://kubernetes.default.svc"
	cluster.InsecureSkipTLSVerify = true

	// Create auth info
	authInfo := api.NewAuthInfo()
	authInfo.Token = "test-token"

	// Create context
	context := api.NewContext()
	context.Cluster = "test-cluster"
	context.AuthInfo = "test-user"
	context.Namespace = "default"

	// Add to config
	configAPI.Clusters["test-cluster"] = cluster
	configAPI.AuthInfos["test-user"] = authInfo
	configAPI.Contexts["test-context"] = context
	configAPI.CurrentContext = "test-context"

	clientConfig := clientcmd.NewDefaultClientConfig(*configAPI, &clientcmd.ConfigOverrides{})

	// Create client config getter
	clientGetter, err := newRESTClientGetter(clientConfig, "default", false)
	require.NoError(t, err, "should not return error when creating client getter")

	// Test ToRESTConfig
	restConfig, err := clientGetter.ToRESTConfig()
	require.NoError(t, err, "should not return error when creating REST config")
	is.NotNil(restConfig, "should return non-nil REST config")
	is.Equal("https://kubernetes.default.svc", restConfig.Host, "host should be https://kubernetes.default.svc")
	is.Equal("test-token", restConfig.BearerToken, "bearer token should be test-token")

	// Test ToDiscoveryClient
	discoveryClient, err := clientGetter.ToDiscoveryClient()
	require.NoError(t, err, "should not return error when creating discovery client")
	is.NotNil(discoveryClient, "should return non-nil discovery client")

	// Test ToRESTMapper
	restMapper, err := clientGetter.ToRESTMapper()
	require.NoError(t, err, "should not return error when creating REST mapper")
	is.NotNil(restMapper, "should return non-nil REST mapper")

	// Test ToRawKubeConfigLoader
	config := clientGetter.ToRawKubeConfigLoader()
	is.NotNil(config, "should return non-nil config loader")
}

func Test_generateConfigAPI_TLS(t *testing.T) {
	t.Parallel()

	verified := generateConfigAPI("default", &options.KubernetesClusterAccess{
		ClusterName:              "portainer-cluster",
		CertificateAuthorityFile: "/data/certs/cert.pem",
		TLSServerName:            "portainer.example.com",
	}).Clusters["portainer-cluster"]
	assert.Equal(t, "/data/certs/cert.pem", verified.CertificateAuthority)
	assert.Equal(t, "portainer.example.com", verified.TLSServerName)
	assert.False(t, verified.InsecureSkipTLSVerify)

	unverified := generateConfigAPI("default", &options.KubernetesClusterAccess{ClusterName: "portainer-cluster"}).Clusters["portainer-cluster"]
	assert.True(t, unverified.InsecureSkipTLSVerify)
	assert.Empty(t, unverified.TLSServerName)
}

func Test_ParseValues(t *testing.T) {
	t.Parallel()
	is := assert.New(t)

	t.Run("should parse valid YAML values", func(t *testing.T) {
		yamlData := []byte(`
service:
  type: ClusterIP
  port: 80
resources:
  limits:
    cpu: 100m
    memory: 128Mi
`)
		values, err := parseValues(yamlData)
		require.NoError(t, err, "should parse valid YAML without error")
		is.NotNil(values, "should return non-nil values")

		// Verify structure
		service, ok := values["service"].(map[string]any)
		is.True(ok, "service should be a map")
		is.Equal("ClusterIP", service["type"], "service type should be ClusterIP")
		is.Equal(80, int(service["port"].(float64)), "service port should be 80")

		resources, ok := values["resources"].(map[string]any)
		is.True(ok, "resources should be a map")
		limits, ok := resources["limits"].(map[string]any)
		is.True(ok, "limits should be a map")
		is.Equal("100m", limits["cpu"], "cpu limit should be 100m")
		is.Equal("128Mi", limits["memory"], "memory limit should be 128Mi")
	})

	t.Run("should handle invalid YAML", func(t *testing.T) {
		yamlData := []byte(`
service:
  type: ClusterIP
  port: 80
  invalid yaml
`)
		_, err := parseValues(yamlData)
		require.Error(t, err, "should return error for invalid YAML")
	})

	t.Run("should handle empty YAML", func(t *testing.T) {
		yamlData := []byte(``)
		values, err := parseValues(yamlData)
		require.NoError(t, err, "should not return error for empty YAML")
		is.NotNil(values, "should return non-nil values for empty YAML")
		is.Empty(values, "should return empty map for empty YAML")
	})
}

func Test_initActionConfig_bypassProxy(t *testing.T) {
	t.Parallel()

	restConfig := func(bypassProxy bool) *rest.Config {
		actionConfig := new(action.Configuration)
		require.NoError(t, NewHelmSDKPackageManager().initActionConfig(actionConfig, "default", &options.KubernetesClusterAccess{
			ClusterName:      "portainer-cluster",
			ContextName:      "portainer-ctx",
			UserName:         "portainer-user",
			ClusterServerURL: "https://10.0.0.5:9443/api/endpoints/1/kubernetes",
			AuthToken:        "test-token",
			BypassProxy:      bypassProxy,
		}, nil))

		config, err := actionConfig.RESTClientGetter.ToRESTConfig()
		require.NoError(t, err)

		return config
	}

	require.Nil(t, restConfig(false).Proxy, "a nil Proxy makes client-go follow HTTPS_PROXY")

	proxyURL, err := restConfig(true).Proxy(httptest.NewRequest(http.MethodGet, "https://10.0.0.5:9443/version", nil))
	require.NoError(t, err)
	require.Nil(t, proxyURL, "the loopback connects directly")
}
