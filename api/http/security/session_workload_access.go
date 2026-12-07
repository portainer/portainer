package security

import (
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"

	portainer "github.com/portainer/portainer/api"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"

	"github.com/gorilla/websocket"
)

// The Kubernetes subresources that hand back a workload's own response or a stream into it
var namespacedWorkloadSubresources = map[string][]string{
	"services": {"proxy"},
	"pods":     {"proxy", "exec", "attach", "portforward"},
}

// MWDenySessionWorkloadAccess refuses requests that carry the Portainer session cookie and either open
// a WebSocket or target a Kubernetes workload's proxy, exec, attach or port-forward subresource, on any
// environment proxy route. Any page can make the browser send the cookie, so only token clients such as
// kubectl get this access. The Portainer UI opens its WebSockets on /api/websocket instead.
func MWDenySessionWorkloadAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasSessionCookie(r) && (websocket.IsWebSocketUpgrade(r) || isKubernetesWorkloadAccess(r.URL.Path)) {
			httperror.WriteError(w, http.StatusForbidden, "Workload proxy, exec, attach, port-forward and WebSocket streams need a kubeconfig or an API key, not a browser session", errors.New("workload access with the session cookie refused"))

			return
		}

		next.ServeHTTP(w, r)
	})
}

func hasSessionCookie(r *http.Request) bool {
	_, err := r.Cookie(portainer.AuthCookieKey)

	return err == nil
}

// The core API can sit anywhere in the path, and a route prefix matched without a trailing slash can
// absorb its "api" segment: /{id}/kubernetes/api/v1, /{id}/docker/kubernetes/api/v1, /{id}/kubernetesapi/v1
func isKubernetesWorkloadAccess(urlPath string) bool {
	segments := strings.Split(path.Clean(urlPath), "/")
	for i, segment := range segments {
		if segment == "v1" && isWorkloadSubresource(segments[i+1:]) {
			return true
		}
	}

	return false
}

// Matches namespaces/<namespace>/<resource>/<name>/<subresource> and nodes/<name>/proxy
func isWorkloadSubresource(segments []string) bool {
	if len(segments) >= 5 && segments[0] == "namespaces" {
		resource, subresource := segments[2], segments[4]

		return slices.Contains(namespacedWorkloadSubresources[resource], subresource)
	}

	if len(segments) >= 3 && segments[0] == "nodes" {
		return segments[2] == "proxy"
	}

	return false
}
