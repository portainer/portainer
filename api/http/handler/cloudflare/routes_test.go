package cloudflare

import (
	"encoding/json"
	"testing"

	"github.com/portainer/portainer/api/cloudflare"

	"github.com/stretchr/testify/require"
)

func TestInsertRule(t *testing.T) {
	t.Parallel()

	newRule := cloudflare.IngressRule{Hostname: "app.example.com", Service: "http://app:80"}

	t.Run("adds a catch-all when missing", func(t *testing.T) {
		t.Parallel()

		rules := insertRule(nil, newRule)
		require.Len(t, rules, 2)
		require.Equal(t, "app.example.com", rules[0].Hostname)
		require.True(t, rules[1].IsCatchAll())
		require.Equal(t, catchAllService, rules[1].Service)
	})

	t.Run("inserts before the existing catch-all", func(t *testing.T) {
		t.Parallel()

		rules := []cloudflare.IngressRule{
			{Hostname: "other.example.com", Service: "http://other:80"},
			{Service: "http_status:503"},
		}

		rules = insertRule(rules, newRule)
		require.Len(t, rules, 3)
		require.Equal(t, "other.example.com", rules[0].Hostname)
		require.Equal(t, "app.example.com", rules[1].Hostname)
		require.Equal(t, "http_status:503", rules[2].Service)
	})
}

func TestTunnelConfigPreservesUnknownFields(t *testing.T) {
	t.Parallel()

	raw := `{"ingress":[{"hostname":"a.example.com","service":"http://a:80","originRequest":{"noTLSVerify":true}},{"service":"http_status:404"}],"warp-routing":{"enabled":true}}`

	var config cloudflare.TunnelConfig
	require.NoError(t, json.Unmarshal([]byte(raw), &config))
	require.Len(t, config.Ingress, 2)

	config.Ingress = insertRule(config.Ingress, cloudflare.IngressRule{Hostname: "b.example.com", Service: "http://b:80"})

	out, err := json.Marshal(config)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(out, &decoded))
	require.Equal(t, map[string]any{"enabled": true}, decoded["warp-routing"])

	ingress := decoded["ingress"].([]any)
	require.Len(t, ingress, 3)
	require.Equal(t, map[string]any{"noTLSVerify": true}, ingress[0].(map[string]any)["originRequest"])
	require.Equal(t, "b.example.com", ingress[1].(map[string]any)["hostname"])
	require.Equal(t, "http_status:404", ingress[2].(map[string]any)["service"])
}

func TestRouteCreatePayloadValidate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		payload   routeCreatePayload
		expectErr bool
	}{
		{"valid", routeCreatePayload{Subdomain: "App", Service: "http://app:8080"}, false},
		{"nested subdomain", routeCreatePayload{Subdomain: "a.b", Service: "https://app:443"}, false},
		{"invalid chars", routeCreatePayload{Subdomain: "a_b", Service: "http://app:80"}, true},
		{"leading hyphen", routeCreatePayload{Subdomain: "-a", Service: "http://app:80"}, true},
		{"missing host", routeCreatePayload{Subdomain: "a", Service: "http://"}, true},
		{"bad scheme", routeCreatePayload{Subdomain: "a", Service: "ftp://app:21"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.payload.Validate(nil)
			if tc.expectErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestIngressRuleNoTLSVerify(t *testing.T) {
	t.Parallel()

	var rule cloudflare.IngressRule
	require.NoError(t, json.Unmarshal([]byte(`{"hostname":"a.example.com","service":"https://a:443","originRequest":{"httpHostHeader":"a"}}`), &rule))
	require.False(t, rule.NoTLSVerify())

	rule.SetNoTLSVerify(true)
	require.True(t, rule.NoTLSVerify())

	out, err := json.Marshal(rule)
	require.NoError(t, err)
	require.JSONEq(t, `{"hostname":"a.example.com","service":"https://a:443","originRequest":{"httpHostHeader":"a","noTLSVerify":true}}`, string(out))

	rule.SetNoTLSVerify(false)
	out, err = json.Marshal(rule)
	require.NoError(t, err)
	require.JSONEq(t, `{"hostname":"a.example.com","service":"https://a:443","originRequest":{"httpHostHeader":"a"}}`, string(out))
}
