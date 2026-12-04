package csrf

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/require"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
})

func TestWithProtect_invalidTrustedOriginReturnsError(t *testing.T) {
	t.Parallel()

	_, err := WithProtect(okHandler, []string{"not-a-valid-origin"})
	require.Error(t, err)
}

func TestWithProtect_safeMethodsAlwaysAllowed(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		req := httptest.NewRequest(method, "/", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")

		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code, "method %s should be allowed", method)
	}
}

func TestWithProtect_allowsPostWithNoOriginHeadersAndNoAuthCookie(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_blocksUnsafeCookieRequestWithNoOriginHeaders(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req := httptest.NewRequest(method, "/", nil)
		req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		require.Equal(t, http.StatusForbidden, rr.Code, "method %s with auth cookie and no origin headers should be blocked", method)
	}
}

func TestWithProtect_allowsPostWithNonAuthCookieAndNoOriginHeaders(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: "some-other-cookie", Value: "some-value"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_allowsAPIKeyRequestWithCookieAndNoOriginHeaders(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})
	req.Header.Set(portainer.APIKeyHeader, "some-api-key")

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_allowsBearerRequestWithCookieAndNoOriginHeaders(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})
	req.Header.Set("Authorization", "Bearer some-token")

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_allowNoOriginEnvVarRestoresFailOpen(t *testing.T) {
	t.Setenv(portainer.CSRFAllowNoOriginEnvVar, "1")

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_allowsPostWithSameOriginSecFetchSite(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_allowsPostWithNoneSecFetchSite(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Sec-Fetch-Site", "none")

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_blocksCrossSiteSecFetchSite(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusForbidden, rr.Code)
}

func TestWithProtect_blocksSameSiteSecFetchSite(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Sec-Fetch-Site", "same-site")
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusForbidden, rr.Code)
}

func TestWithProtect_allowsPostWithMatchingOriginHeader(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Host = "portainer.example.com"
	req.Header.Set("Origin", "https://portainer.example.com")

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_blocksMismatchedOriginHeader(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Host = "portainer.example.com"
	req.Header.Set("Origin", "https://evil.example.com")
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusForbidden, rr.Code)
}

func TestWithProtect_allowsPostFromTrustedOrigin(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, []string{"https://trusted.example.com"})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Host = "portainer.example.com"
	req.Header.Set("Origin", "https://trusted.example.com")

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func upgradeRequest(path, host, origin string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")

	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	return req
}

func cookieUpgradeRequest(origin string) *http.Request {
	req := upgradeRequest("/api/websocket/exec", "portainer.corp.example", origin)
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	return req
}

func TestWithProtect_cookieUpgradeFromHTTPPageOnTheHTTPSHost(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	// Browsers that send the cookie here report same-site or cross-site, or
	// omit Sec-Fetch-Site.
	for _, secFetchSite := range []string{"same-site", "cross-site", ""} {
		req := cookieUpgradeRequest("http://portainer.corp.example")
		req.TLS = &tls.ConnectionState{}

		if secFetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", secFetchSite)
		}

		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		require.Equal(t, http.StatusForbidden, rr.Code, "Sec-Fetch-Site %q", secFetchSite)
	}
}

func TestWithProtect_cookieUpgradeBehindHostRewritingProxy(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	tests := []struct {
		name         string
		secFetchSite string
		want         int
	}{
		{"browser sends same-origin", "same-origin", http.StatusOK},
		{"browser sends no Sec-Fetch-Site", "", http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := cookieUpgradeRequest("https://portainer.public.example")
			req.Host = "portainer:9000"

			if tt.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tt.secFetchSite)
			}

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			require.Equal(t, tt.want, rr.Code)
		})
	}
}

func TestWithProtect_webSocketUpgrade(t *testing.T) {
	t.Parallel()

	const (
		host          = "portainer.corp.example:9443"
		trustedOrigin = "https://portainer.public.example"
	)

	cookie := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})
	}
	bearer := func(r *http.Request) { r.Header.Set("Authorization", "Bearer some-token") }
	apiKey := func(r *http.Request) { r.Header.Set(portainer.APIKeyHeader, "some-key") }

	tests := []struct {
		name   string
		path   string
		origin string
		auth   []func(*http.Request)
		want   int
	}{
		{"cookie, same origin", "/api/websocket/exec", "https://" + host, []func(*http.Request){cookie}, http.StatusOK},
		{"cookie, trusted origin", "/api/websocket/exec", trustedOrigin, []func(*http.Request){cookie}, http.StatusOK},
		{"cookie, sibling host", "/api/websocket/exec", "https://intranet.corp.example:9443", []func(*http.Request){cookie}, http.StatusForbidden},
		{"cookie, same host on another port", "/api/websocket/attach", "https://portainer.corp.example:8090", []func(*http.Request){cookie}, http.StatusForbidden},
		{"cookie, missing origin", "/api/websocket/pod", "", []func(*http.Request){cookie}, http.StatusForbidden},
		{"cookie, sibling host, docker proxy", "/api/endpoints/1/docker/containers/abc/attach/ws", "https://intranet.corp.example", []func(*http.Request){cookie}, http.StatusForbidden},
		{"cookie, sibling host, kubernetes proxy", "/api/endpoints/1/kubernetes/api/v1/namespaces/default/pods/p/exec", "https://intranet.corp.example", []func(*http.Request){cookie}, http.StatusForbidden},
		{"cookie and bearer, sibling host", "/api/websocket/exec", "https://intranet.corp.example", []func(*http.Request){cookie, bearer}, http.StatusForbidden},
		{"bearer, missing origin", "/api/websocket/exec", "", []func(*http.Request){bearer}, http.StatusOK},
		{"bearer, foreign origin", "/api/websocket/exec", "https://intranet.corp.example", []func(*http.Request){bearer}, http.StatusOK},
		{"api key, missing origin", "/api/websocket/exec", "", []func(*http.Request){apiKey}, http.StatusOK},
		{"api key and cookie, missing origin", "/api/websocket/exec", "", []func(*http.Request){apiKey, cookie}, http.StatusOK},
		{"no credential, missing origin", "/api/websocket/exec", "", nil, http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var seenOrigin string

			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenOrigin = r.Header.Get("Origin")

				w.WriteHeader(http.StatusOK)
			})

			handler, err := WithProtect(next, []string{trustedOrigin})
			require.NoError(t, err)

			req := upgradeRequest(tt.path, host, tt.origin)
			for _, auth := range tt.auth {
				auth(req)
			}

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			require.Equal(t, tt.want, rr.Code)

			if tt.want == http.StatusOK {
				require.Equal(t, tt.origin, seenOrigin)
			}
		})
	}
}

func TestWithProtect_webSocketUpgradeBehindProxyAddingDefaultPort(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, []string{"https://Portainer.Public.Example:443"})
	require.NoError(t, err)

	tests := []struct {
		name   string
		host   string
		origin string
		want   int
	}{
		{"host with :443", "portainer.corp.example:443", "https://portainer.corp.example", http.StatusOK},
		{"host with :80", "portainer.corp.example:80", "http://portainer.corp.example", http.StatusOK},
		{"trusted origin configured in upper case with :443", "backend:9000", "https://portainer.public.example", http.StatusOK},
		{"sibling host", "portainer.corp.example:443", "https://intranet.corp.example", http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := cookieUpgradeRequest(tt.origin)
			req.Host = tt.host

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			require.Equal(t, tt.want, rr.Code)
		})
	}
}

func TestWithProtect_dockerExtensionSkipsWebSocketOriginCheck(t *testing.T) {
	t.Setenv("DOCKER_EXTENSION", "1")

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, cookieUpgradeRequest("https://intranet.corp.example"))
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_allowNoOriginEnvVarDoesNotExemptWebSocketUpgrade(t *testing.T) {
	t.Setenv(portainer.CSRFAllowNoOriginEnvVar, "1")

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	for _, origin := range []string{"", "https://intranet.corp.example"} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, cookieUpgradeRequest(origin))
		require.Equal(t, http.StatusForbidden, rr.Code, "origin %q", origin)
	}
}

func TestWithProtect_cookieGetWithoutUpgradeIsNotOriginChecked(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/api/endpoints", nil)
	req.Header.Set("Origin", "https://intranet.corp.example")
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestWithProtect_enforcesCsrfForCookieAuth(t *testing.T) {
	t.Parallel()

	handler, err := WithProtect(okHandler, nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(&http.Cookie{Name: portainer.AuthCookieKey, Value: "some-token"})

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusForbidden, rr.Code)
}
