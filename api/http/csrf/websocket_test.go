package csrf

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func originRequest(host, origin, secFetchSite string, overTLS bool) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = host

	if origin != "" {
		r.Header.Set("Origin", origin)
	}

	if secFetchSite != "" {
		r.Header.Set("Sec-Fetch-Site", secFetchSite)
	}

	if overTLS {
		r.TLS = &tls.ConnectionState{}
	}

	return r
}

func TestCheckWebSocketOrigin(t *testing.T) {
	t.Parallel()

	trusted := NewTrustedOrigins([]string{
		"http://partner.example",
		"https://Upper.Example",
		"https://default-port.example:443",
		"http://default-port.example:80",
		"https://custom-port.example:8443",
	})

	tests := []struct {
		name    string
		origin  string
		host    string
		wantErr error
	}{
		{"same origin", "http://portainer.example", "portainer.example", nil},
		{"same origin, different case", "http://Portainer.Example", "portainer.example", nil},
		{"same origin, upper-case host header", "https://portainer.example", "PORTAINER.example", nil},
		{"https origin, host with :443", "https://portainer.example", "portainer.example:443", nil},
		{"http origin, host with :80", "http://portainer.example", "portainer.example:80", nil},
		{"origin with :443, host without port", "https://portainer.example:443", "portainer.example", nil},
		{"https origin, host with :80", "https://portainer.example", "portainer.example:80", errForeignOrigin},
		{"http origin, host with :443", "http://portainer.example", "portainer.example:443", errForeignOrigin},
		{"ipv6, host with :443", "https://[::1]", "[::1]:443", nil},
		{"ipv6 ending in the default port", "https://[::443]", "[::443]", nil},
		{"ipv6 ending in the default port, other address", "https://[::443]", "[:", errForeignOrigin},
		{"missing origin", "", "portainer.example", errMissingOrigin},
		{"trusted origin, different host", "http://partner.example", "portainer.example", nil},
		{"trusted origin configured in upper case", "https://upper.example", "portainer.example", nil},
		{"trusted origin configured with :443", "https://default-port.example", "portainer.example", nil},
		{"trusted origin configured with :80", "http://default-port.example", "portainer.example", nil},
		{"trusted origin, other scheme", "https://partner.example", "portainer.example", errForeignOrigin},
		{"trusted origin, other port", "https://custom-port.example", "portainer.example", errForeignOrigin},
		{"trusted origin with custom port", "https://custom-port.example:8443", "portainer.example", nil},
		{"untrusted foreign origin", "http://evil.example", "portainer.example", errForeignOrigin},
		{"same host, other port", "http://portainer.example:8081", "portainer.example", errForeignOrigin},
		{"unparsable origin", "http://[::1", "portainer.example", errInvalidOrigin},
		{"origin with no host", "null", "portainer.example", errInvalidOrigin},
		{"origin with no scheme", "portainer.example", "portainer.example", errInvalidOrigin},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := originRequest(tt.host, tt.origin, "", false)

			require.ErrorIs(t, trusted.CheckWebSocketOrigin(r), tt.wantErr)
		})
	}
}

func TestCheckWebSocketOrigin_secFetchSiteAndScheme(t *testing.T) {
	t.Parallel()

	trusted := NewTrustedOrigins([]string{"https://partner.example"})

	tests := []struct {
		name         string
		origin       string
		host         string
		secFetchSite string
		tls          bool
		wantErr      error
	}{
		{"http page on the https host, no Sec-Fetch-Site", "http://portainer.example", "portainer.example", "", true, errForeignOrigin},
		{"http page on the https host, same-site", "http://portainer.example", "portainer.example", "same-site", true, errForeignOrigin},
		{"http page on the https host, cross-site", "http://portainer.example", "portainer.example", "cross-site", true, errForeignOrigin},
		{"http page on the host behind a TLS-terminating proxy, same-site", "http://portainer.example", "portainer.example", "same-site", false, errForeignOrigin},
		{"https page over TLS, no Sec-Fetch-Site", "https://portainer.example", "portainer.example", "", true, nil},
		{"https page over TLS, same-origin", "https://portainer.example", "portainer.example", "same-origin", true, nil},
		{"matching host, same-site", "https://portainer.example", "portainer.example", "same-site", true, errForeignOrigin},
		{"matching host, cross-site", "https://portainer.example", "portainer.example", "cross-site", true, errForeignOrigin},
		{"matching host, none", "https://portainer.example", "portainer.example", "none", true, errForeignOrigin},
		{"rewritten host, same-origin", "https://portainer.example", "portainer:9000", "same-origin", false, nil},
		{"rewritten host, no Sec-Fetch-Site", "https://portainer.example", "portainer:9000", "", false, errForeignOrigin},
		{"sibling host, same-site", "https://intranet.example", "portainer.example", "same-site", true, errForeignOrigin},
		{"trusted origin, cross-site", "https://partner.example", "portainer.example", "cross-site", true, nil},
		{"trusted origin, same-site", "https://partner.example", "portainer.example", "same-site", true, nil},
		{"trusted origin over http is another origin", "http://partner.example", "portainer.example", "cross-site", true, errForeignOrigin},
		{"missing origin, same-origin", "", "portainer.example", "same-origin", true, errMissingOrigin},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := originRequest(tt.host, tt.origin, tt.secFetchSite, tt.tls)

			require.ErrorIs(t, trusted.CheckWebSocketOrigin(r), tt.wantErr)
		})
	}
}
