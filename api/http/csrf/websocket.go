package csrf

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

var (
	errMissingOrigin = errors.New("websocket upgrade request has no Origin header")
	errForeignOrigin = errors.New("websocket upgrade request has a cross-origin Origin header")
	errInvalidOrigin = errors.New("websocket upgrade request has an unparsable Origin header")
)

var defaultPorts = map[string]string{"http": "80", "https": "443"}

// TrustedOrigins is the configured trusted origins, normalized for
// CheckWebSocketOrigin.
type TrustedOrigins map[string]bool

// NewTrustedOrigins builds a TrustedOrigins from the configured list.
func NewTrustedOrigins(origins []string) TrustedOrigins {
	trusted := make(TrustedOrigins, len(origins))

	for _, origin := range origins {
		scheme, host, ok := splitOrigin(origin)
		if !ok {
			continue
		}

		trusted[originKey(scheme, host)] = true
	}

	return trusted
}

// CheckWebSocketOrigin allows an upgrade whose Origin is trusted. Otherwise it
// follows Sec-Fetch-Site when the browser sends it, and compares the Origin
// host with r.Host when it does not: some browsers omit Sec-Fetch-Site on
// WebSocket handshakes. A missing Origin is refused. Case and a default port
// are ignored.
func (trusted TrustedOrigins) CheckWebSocketOrigin(r *http.Request) error {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return errMissingOrigin
	}

	scheme, host, ok := splitOrigin(origin)
	if !ok {
		return errInvalidOrigin
	}

	if trusted[originKey(scheme, host)] {
		return nil
	}

	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		if site == "same-origin" {
			return nil
		}

		return errForeignOrigin
	}

	// Some browsers send SameSite cookies from http to https on the same host.
	if r.TLS != nil && scheme != "https" {
		return errForeignOrigin
	}

	if host == normalizeHost(r.Host, scheme) {
		return nil
	}

	return errForeignOrigin
}

func originKey(scheme, host string) string {
	return scheme + "://" + host
}

// splitOrigin returns the lowercase scheme and normalized host of origin.
func splitOrigin(origin string) (scheme, host string, ok bool) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", false
	}

	scheme = strings.ToLower(u.Scheme)

	return scheme, normalizeHost(u.Host, scheme), true
}

// normalizeHost lowercases host and drops the port when it is scheme's default.
func normalizeHost(host, scheme string) string {
	host = strings.ToLower(host)

	port, ok := defaultPorts[scheme]
	if !ok {
		return host
	}

	return strings.TrimSuffix(host, ":"+port)
}
