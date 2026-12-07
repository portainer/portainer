package security

import (
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/assert"
)

func TestIsKubernetesWorkloadAccess(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path string
		want bool
	}{
		{"/1/kubernetes/api/v1/namespaces/default/services/http:web:80/proxy/", true},
		{"/1/kubernetes/api/v1/namespaces/default/services/web/proxy", true},
		{"/1/kubernetes/api/v1/namespaces/default/pods/web-0/proxy/index.html", true},
		{"/1/kubernetes/api/v1/namespaces/default/pods/web-0/exec", true},
		{"/1/kubernetes/api/v1/namespaces/default/pods/web-0/attach", true},
		{"/1/kubernetes/api/v1/namespaces/default/pods/web-0/portforward", true},
		{"/1/kubernetes/api/v1/nodes/node-1/proxy/stats/summary", true},
		{"/1/agent/kubernetes/api/v1/namespaces/default/services/web/proxy/", true},
		{"/1/docker/api/v1/namespaces/default/services/web/proxy/", true},
		{"/1/docker/kubernetes/api/v1/namespaces/default/pods/web-0/exec", true},
		{"/1/azure/api/v1/nodes/node-1/proxy/", true},
		{"/1/kubernetes/api/v1/namespaces/default/services/web/x/../proxy/", true},
		{"/1/kubernetes/api/v1//namespaces/default/pods/web-0//exec", true},
		{"/1/kubernetesapi/v1/namespaces/default/services/web/proxy/agent/", true},
		{"/1/dockerapi/v1/namespaces/default/pods/web-0/exec", true},
		{"/1/agent/kubernetesapi/v1/nodes/node-1/proxy/", true},
		{"/1/kubernetes/api/v1/namespaces", false},
		{"/1/kubernetes/api/v1/namespaces/default/pods/web-0", false},
		{"/1/kubernetes/api/v1/namespaces/default/pods/web-0/log", false},
		{"/1/kubernetes/api/v1/namespaces/default/pods/proxy", false},
		{"/1/kubernetes/api/v1/namespaces/nodes/services/proxy", false},
		{"/1/kubernetes/apis/apps/v1/namespaces/default/deployments/web", false},
		{"/1/docker/containers/abc/exec", false},
		{"/1/docker/services/abc/update", false},
		{"/1/docker/nodes/node-1", false},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.want, isKubernetesWorkloadAccess(tt.path), tt.path)
	}
}

// A browser page can make the session's browser send the cookie but cannot add a token, so
// only token clients such as kubectl may reach a workload's proxy, exec, attach, port-forward
// or any WebSocket stream
func TestMWDenySessionWorkloadAccess(t *testing.T) {
	t.Parallel()

	const workloadPath = "/1/kubernetes/api/v1/namespaces/default/services/http:web:80/proxy/"

	webSocketUpgrade := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket"}

	tests := []struct {
		name       string
		path       string
		cookie     bool
		headers    map[string]string
		wantStatus int
	}{
		{name: "session workload access is refused", path: workloadPath, cookie: true, wantStatus: http.StatusForbidden},
		{name: "session with a browser-added Authorization header is refused", path: workloadPath, cookie: true, headers: map[string]string{"Authorization": "Basic dXNlcjpwYXNz"}, wantStatus: http.StatusForbidden},
		{name: "session request to another Kubernetes path passes", path: "/1/kubernetes/api/v1/namespaces", cookie: true, wantStatus: http.StatusOK},
		{name: "bearer token workload access passes", path: workloadPath, headers: map[string]string{"Authorization": "Bearer token"}, wantStatus: http.StatusOK},
		{name: "API key workload access passes", path: workloadPath, headers: map[string]string{portainer.APIKeyHeader: "key"}, wantStatus: http.StatusOK},
		{name: "session WebSocket to the agent's pod exec is refused", path: "/1/agent/kubernetes/websocket/pod?podName=web-0&command=sh", cookie: true, headers: webSocketUpgrade, wantStatus: http.StatusForbidden},
		{name: "session WebSocket watch is refused", path: "/1/kubernetes/api/v1/secrets?watch=true", cookie: true, headers: webSocketUpgrade, wantStatus: http.StatusForbidden},
		{name: "bearer token WebSocket passes", path: "/1/kubernetes/api/v1/secrets?watch=true", headers: map[string]string{"Authorization": "Bearer token", "Connection": "Upgrade", "Upgrade": "websocket"}, wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reached := false
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				reached = true
			})

			r := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.cookie {
				r.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "session"})
			}

			for name, value := range tt.headers {
				r.Header.Set(name, value)
			}

			rw := httptest.NewRecorder()
			MWDenySessionWorkloadAccess(next).ServeHTTP(rw, r)

			assert.Equal(t, tt.wantStatus, rw.Code)
			assert.Equal(t, tt.wantStatus == http.StatusOK, reached, "the proxy is reached only when the request is allowed")
		})
	}
}
