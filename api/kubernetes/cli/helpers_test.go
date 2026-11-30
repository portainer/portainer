package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var slowKubeAPIListKinds = map[string]string{
	"pods":                     "PodList",
	"services":                 "ServiceList",
	"replicasets":              "ReplicaSetList",
	"deployments":              "DeploymentList",
	"statefulsets":             "StatefulSetList",
	"daemonsets":               "DaemonSetList",
	"horizontalpodautoscalers": "HorizontalPodAutoscalerList",
}

// slowKubeAPI is a minimal Kubernetes API that answers every list after a delay and records how
// many requests it served at once. The fake clientset can't be used to observe overlap, because
// it runs every call under a single lock
type slowKubeAPI struct {
	t         *testing.T
	delay     time.Duration
	active    atomic.Int32
	maxActive atomic.Int32
}

func newSlowKubeAPIClient(t *testing.T, delay time.Duration) (*slowKubeAPI, kubernetes.Interface) {
	t.Helper()

	api := &slowKubeAPI{t: t, delay: delay}

	server := httptest.NewServer(api)
	t.Cleanup(server.Close)

	cli, err := kubernetes.NewForConfig(&rest.Config{
		Host:          server.URL,
		QPS:           defaultKubeClientQPS,
		Burst:         defaultKubeClientBurst,
		ContentConfig: rest.ContentConfig{ContentType: "application/json"},
	})
	require.NoError(t, err)

	return api, cli
}

// ServeHTTP runs on the server's goroutines, so it reports failures with assert
func (api *slowKubeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := api.active.Add(1)
	defer api.active.Add(-1)

	for {
		m := api.maxActive.Load()
		if n <= m || api.maxActive.CompareAndSwap(m, n) {
			break
		}
	}

	time.Sleep(api.delay)

	segments := strings.Split(strings.Trim(r.URL.Path, "/"), "/")

	apiVersion := "v1"
	if segments[0] == "apis" && len(segments) > 2 {
		apiVersion = segments[1] + "/" + segments[2]
	}

	w.Header().Set("Content-Type", "application/json")

	listKind, isList := slowKubeAPIListKinds[segments[len(segments)-1]]
	if !assert.True(api.t, isList, "unexpected request %s %s", r.Method, r.URL.Path) {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	_, err := w.Write([]byte(`{"kind":"` + listKind + `","apiVersion":"` + apiVersion + `","items":[]}`))
	assert.NoError(api.t, err)
}
