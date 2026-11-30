// Package cloudflare contains a minimal client for the Cloudflare API, limited
// to what Portainer needs to publish containers through a Cloudflare Tunnel:
// reading/updating the ingress rules of a remotely-managed tunnel and managing
// the CNAME records that point hostnames to that tunnel.
package cloudflare

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/segmentio/encoding/json"
)

const defaultBaseURL = "https://api.cloudflare.com/client/v4"

// Client is a Cloudflare API client authenticated with an API token.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient creates a new client using the given API token.
func NewClient(token string) *Client {
	return &Client{
		baseURL:    defaultBaseURL,
		token:      token,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type envelope struct {
	Success bool            `json:"success"`
	Errors  []apiError      `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}

		reader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("unable to reach the Cloudflare API: %w", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.Warn().Err(err).Msg("failed to close the Cloudflare API response body")
		}
	}()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("unexpected Cloudflare API response (HTTP %d)", resp.StatusCode)
	}

	if !env.Success {
		messages := make([]string, 0, len(env.Errors))
		for _, e := range env.Errors {
			messages = append(messages, fmt.Sprintf("%s (code %d)", e.Message, e.Code))
		}

		if len(messages) == 0 {
			messages = append(messages, fmt.Sprintf("HTTP %d", resp.StatusCode))
		}

		return errors.New("Cloudflare API error: " + strings.Join(messages, "; "))
	}

	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}

	return nil
}

// Zone is a Cloudflare DNS zone.
type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GetZone retrieves a zone by its ID.
func (c *Client) GetZone(ctx context.Context, zoneID string) (*Zone, error) {
	var zone Zone
	if err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID), nil, &zone); err != nil {
		return nil, err
	}

	return &zone, nil
}

// Tunnel is a Cloudflare Tunnel.
type Tunnel struct {
	ID string `json:"id"`
	// Name of the tunnel
	Name string `json:"name"`
	// inactive (never connected), healthy, degraded or down
	Status      string             `json:"status"`
	Connections []TunnelConnection `json:"connections"`
}

// TunnelConnection is an active connection between a connector and the Cloudflare edge.
type TunnelConnection struct {
	ColoName string `json:"colo_name"`
}

// CreateTunnel creates a remotely-managed tunnel (its configuration lives in Cloudflare).
func (c *Client) CreateTunnel(ctx context.Context, accountID, name string) (*Tunnel, error) {
	var tunnel Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel", url.PathEscape(accountID))
	body := map[string]string{"name": name, "config_src": "cloudflare"}
	if err := c.do(ctx, http.MethodPost, path, body, &tunnel); err != nil {
		return nil, err
	}

	return &tunnel, nil
}

// GetTunnelToken retrieves the token used by cloudflared to run the tunnel.
func (c *Client) GetTunnelToken(ctx context.Context, accountID, tunnelID string) (string, error) {
	var token string
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/token", url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, http.MethodGet, path, nil, &token); err != nil {
		return "", err
	}

	return token, nil
}

// GetTunnel retrieves a tunnel by its ID.
func (c *Client) GetTunnel(ctx context.Context, accountID, tunnelID string) (*Tunnel, error) {
	var tunnel Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s", url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, http.MethodGet, path, nil, &tunnel); err != nil {
		return nil, err
	}

	return &tunnel, nil
}

// TunnelConfig is the configuration of a remotely-managed tunnel. Fields that
// Portainer does not manage are kept as raw JSON so they are preserved when the
// configuration is written back.
type TunnelConfig struct {
	Ingress []IngressRule
	extra   map[string]json.RawMessage
}

// IngressRule is a single ingress rule. Unknown fields (path, originRequest...)
// are preserved.
type IngressRule struct {
	Hostname string
	Service  string
	extra    map[string]json.RawMessage
}

func (r IngressRule) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(r.extra)+2)
	for k, v := range r.extra {
		m[k] = v
	}

	if r.Hostname != "" {
		m["hostname"] = r.Hostname
	}

	m["service"] = r.Service

	return json.Marshal(m)
}

func (r *IngressRule) UnmarshalJSON(data []byte) error {
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}

	if v, ok := m["hostname"]; ok {
		if err := json.Unmarshal(v, &r.Hostname); err != nil {
			return err
		}

		delete(m, "hostname")
	}

	if v, ok := m["service"]; ok {
		if err := json.Unmarshal(v, &r.Service); err != nil {
			return err
		}

		delete(m, "service")
	}

	r.extra = m

	return nil
}

// NoTLSVerify reports whether the rule disables TLS verification of the origin
// (originRequest.noTLSVerify), needed for HTTPS origins with self-signed certificates.
func (r IngressRule) NoTLSVerify() bool {
	raw, ok := r.extra["originRequest"]
	if !ok {
		return false
	}

	var origin struct {
		NoTLSVerify bool `json:"noTLSVerify"`
	}
	if err := json.Unmarshal(raw, &origin); err != nil {
		return false
	}

	return origin.NoTLSVerify
}

// SetNoTLSVerify sets originRequest.noTLSVerify, keeping the other origin options.
func (r *IngressRule) SetNoTLSVerify(value bool) {
	origin := map[string]json.RawMessage{}
	if raw, ok := r.extra["originRequest"]; ok {
		_ = json.Unmarshal(raw, &origin)
	}

	if value {
		origin["noTLSVerify"] = json.RawMessage("true")
	} else {
		delete(origin, "noTLSVerify")
	}

	if r.extra == nil {
		r.extra = map[string]json.RawMessage{}
	}

	if len(origin) == 0 {
		delete(r.extra, "originRequest")
		return
	}

	data, err := json.Marshal(origin)
	if err != nil {
		return
	}

	r.extra["originRequest"] = data
}

// IsCatchAll reports whether the rule is a catch-all rule (no hostname and no path).
func (r IngressRule) IsCatchAll() bool {
	_, hasPath := r.extra["path"]
	return r.Hostname == "" && !hasPath
}

func (c TunnelConfig) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(c.extra)+1)
	for k, v := range c.extra {
		m[k] = v
	}

	ingress := c.Ingress
	if ingress == nil {
		ingress = []IngressRule{}
	}

	m["ingress"] = ingress

	return json.Marshal(m)
}

func (c *TunnelConfig) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}

	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}

	if v, ok := m["ingress"]; ok {
		if err := json.Unmarshal(v, &c.Ingress); err != nil {
			return err
		}

		delete(m, "ingress")
	}

	c.extra = m

	return nil
}

type tunnelConfigResult struct {
	Config TunnelConfig `json:"config"`
}

func tunnelConfigPath(accountID, tunnelID string) string {
	return fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", url.PathEscape(accountID), url.PathEscape(tunnelID))
}

// GetTunnelConfig retrieves the configuration of a remotely-managed tunnel.
func (c *Client) GetTunnelConfig(ctx context.Context, accountID, tunnelID string) (*TunnelConfig, error) {
	var result tunnelConfigResult
	if err := c.do(ctx, http.MethodGet, tunnelConfigPath(accountID, tunnelID), nil, &result); err != nil {
		return nil, err
	}

	return &result.Config, nil
}

// UpdateTunnelConfig replaces the configuration of a remotely-managed tunnel.
func (c *Client) UpdateTunnelConfig(ctx context.Context, accountID, tunnelID string, config *TunnelConfig) error {
	return c.do(ctx, http.MethodPut, tunnelConfigPath(accountID, tunnelID), tunnelConfigResult{Config: *config}, nil)
}

// DNSRecord is a Cloudflare DNS record.
type DNSRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	TTL     int    `json:"ttl,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// ListDNSRecordsByName lists the DNS records of a zone matching the exact name.
func (c *Client) ListDNSRecordsByName(ctx context.Context, zoneID, name string) ([]DNSRecord, error) {
	var records []DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records?name=%s", url.PathEscape(zoneID), url.QueryEscape(name))
	if err := c.do(ctx, http.MethodGet, path, nil, &records); err != nil {
		return nil, err
	}

	return records, nil
}

// CreateDNSRecord creates a DNS record in a zone.
func (c *Client) CreateDNSRecord(ctx context.Context, zoneID string, record DNSRecord) (*DNSRecord, error) {
	var created DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID))
	if err := c.do(ctx, http.MethodPost, path, record, &created); err != nil {
		return nil, err
	}

	return &created, nil
}

// DeleteDNSRecord deletes a DNS record from a zone.
func (c *Client) DeleteDNSRecord(ctx context.Context, zoneID, recordID string) error {
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// TunnelTarget returns the CNAME target used to route a hostname to a tunnel.
func TunnelTarget(tunnelID string) string {
	return tunnelID + ".cfargotunnel.com"
}
