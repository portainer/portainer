package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/portainer/portainer/api/cloudflare"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"

	"github.com/rs/zerolog/log"
)

const catchAllService = "http_status:404"

var (
	subdomainRegex   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	allowedSchemes   = []string{"http", "https", "tcp", "ssh", "rdp"}
	errRouteNotFound = errors.New("route not found")
)

// Route is a hostname published through the tunnel.
type Route struct {
	Hostname string
	Service  string
	// Skip TLS verification of an HTTPS origin (self-signed certificates)
	NoTLSVerify bool
}

// @id CloudflareRouteList
// @summary List the hostnames published through the Cloudflare Tunnel
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @produce json
// @success 200 {array} Route "Success"
// @failure 400 "Integration not configured"
// @failure 500 "Server error"
// @router /cloudflare/routes [get]
func (h *Handler) routeList(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	settings, client, herr := h.configuredClient()
	if herr != nil {
		return herr
	}

	config, err := client.GetTunnelConfig(r.Context(), settings.AccountID, settings.TunnelID)
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the tunnel configuration", err)
	}

	routes := []Route{}
	for _, rule := range config.Ingress {
		if rule.Hostname == "" {
			continue
		}

		routes = append(routes, Route{Hostname: rule.Hostname, Service: rule.Service, NoTLSVerify: rule.NoTLSVerify()})
	}

	return response.JSON(w, routes)
}

type routeCreatePayload struct {
	// Subdomain to create under the configured zone, e.g. "app" for app.example.com
	Subdomain string
	// Origin service reachable from the cloudflared container, e.g. http://my-container:8080
	Service string
	// Skip TLS verification of an HTTPS origin (self-signed certificates)
	NoTLSVerify bool
}

func (p *routeCreatePayload) Validate(r *http.Request) error {
	p.Subdomain = strings.ToLower(strings.Trim(strings.TrimSpace(p.Subdomain), "."))
	p.Service = strings.TrimSpace(p.Service)

	if !subdomainRegex.MatchString(p.Subdomain) {
		return errors.New("invalid subdomain: use lowercase letters, digits and hyphens only")
	}

	return validateService(p.Service)
}

func validateService(service string) error {
	u, err := url.Parse(service)
	if err != nil || u.Host == "" {
		return errors.New("invalid service: expected something like http://container-name:8080")
	}

	if !slices.Contains(allowedSchemes, u.Scheme) {
		return fmt.Errorf("invalid service scheme %q, allowed: %s", u.Scheme, strings.Join(allowedSchemes, ", "))
	}

	return nil
}

// @id CloudflareRouteCreate
// @summary Publish a service on a subdomain through the Cloudflare Tunnel
// @description Adds an ingress rule to the tunnel and creates the proxied CNAME record.
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param body body routeCreatePayload true "Route"
// @success 200 {object} Route "Success"
// @failure 400 "Invalid request"
// @failure 409 "Hostname already in use"
// @failure 500 "Server error"
// @router /cloudflare/routes [post]
func (h *Handler) routeCreate(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	var payload routeCreatePayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return httperror.BadRequest("Invalid request payload", err)
	}

	settings, client, herr := h.configuredClient()
	if herr != nil {
		return herr
	}

	ctx := r.Context()
	hostname := payload.Subdomain + "." + settings.ZoneName
	target := cloudflare.TunnelTarget(settings.TunnelID)

	h.mu.Lock()
	defer h.mu.Unlock()

	// Refuse to hijack a hostname that already points somewhere else
	records, err := client.ListDNSRecordsByName(ctx, settings.ZoneID, hostname)
	if err != nil {
		return httperror.BadRequest(`Unable to read the DNS records of the zone. Check that the API token has a Zone policy for this domain with "DNS: Edit"`, err)
	}

	dnsExists := false
	for _, record := range records {
		if record.Type == "CNAME" && strings.EqualFold(record.Content, target) {
			dnsExists = true
			continue
		}

		return httperror.Conflict(
			fmt.Sprintf("A %s record already exists for %s", record.Type, hostname),
			fmt.Errorf("conflicting DNS record %s", record.ID),
		)
	}

	config, err := client.GetTunnelConfig(ctx, settings.AccountID, settings.TunnelID)
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the tunnel configuration", err)
	}

	for _, rule := range config.Ingress {
		if strings.EqualFold(rule.Hostname, hostname) {
			return httperror.Conflict(
				fmt.Sprintf("%s is already routed to %s", hostname, rule.Service),
				errors.New("hostname already in use"),
			)
		}
	}

	previous := slices.Clone(config.Ingress)
	rule := cloudflare.IngressRule{Hostname: hostname, Service: payload.Service}
	rule.SetNoTLSVerify(payload.NoTLSVerify)
	config.Ingress = insertRule(config.Ingress, rule)

	if err := client.UpdateTunnelConfig(ctx, settings.AccountID, settings.TunnelID, config); err != nil {
		return httperror.InternalServerError("Unable to update the tunnel configuration", err)
	}

	if !dnsExists {
		_, err := client.CreateDNSRecord(ctx, settings.ZoneID, cloudflare.DNSRecord{
			Type:    "CNAME",
			Name:    hostname,
			Content: target,
			Proxied: true,
			Comment: "Managed by Portainer",
		})
		if err != nil {
			h.rollbackIngress(ctx, client, settings, config, previous)
			return httperror.InternalServerError("Unable to create the DNS record", err)
		}
	}

	return response.JSON(w, Route{Hostname: hostname, Service: payload.Service, NoTLSVerify: payload.NoTLSVerify})
}

func (h *Handler) rollbackIngress(ctx context.Context, client *cloudflare.Client, settings *Settings, config *cloudflare.TunnelConfig, previous []cloudflare.IngressRule) {
	config.Ingress = previous
	if err := client.UpdateTunnelConfig(ctx, settings.AccountID, settings.TunnelID, config); err != nil {
		log.Error().Err(err).Msg("unable to roll back the tunnel configuration")
	}
}

// insertRule adds the rule before the first catch-all rule, making sure the
// list ends with a catch-all as required by cloudflared.
func insertRule(rules []cloudflare.IngressRule, rule cloudflare.IngressRule) []cloudflare.IngressRule {
	idx := slices.IndexFunc(rules, func(r cloudflare.IngressRule) bool { return r.IsCatchAll() })
	if idx == -1 {
		return append(rules, rule, cloudflare.IngressRule{Service: catchAllService})
	}

	return slices.Insert(rules, idx, rule)
}

// @id CloudflareRouteDelete
// @summary Remove a hostname from the Cloudflare Tunnel
// @description Removes the ingress rule and the CNAME record pointing to the tunnel.
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @param hostname query string true "Hostname to remove"
// @success 204 "Success"
// @failure 400 "Invalid request"
// @failure 404 "Route not found"
// @failure 500 "Server error"
// @router /cloudflare/routes [delete]
func (h *Handler) routeDelete(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	hostname, err := request.RetrieveQueryParameter(r, "hostname", false)
	if err != nil {
		return httperror.BadRequest("Invalid query parameter: hostname", err)
	}

	settings, client, herr := h.configuredClient()
	if herr != nil {
		return herr
	}

	ctx := r.Context()

	h.mu.Lock()
	defer h.mu.Unlock()

	config, err := client.GetTunnelConfig(ctx, settings.AccountID, settings.TunnelID)
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the tunnel configuration", err)
	}

	remaining := slices.DeleteFunc(slices.Clone(config.Ingress), func(rule cloudflare.IngressRule) bool {
		return strings.EqualFold(rule.Hostname, hostname)
	})

	if len(remaining) == len(config.Ingress) {
		return httperror.NotFound("No route found for this hostname", errRouteNotFound)
	}

	config.Ingress = remaining
	if err := client.UpdateTunnelConfig(ctx, settings.AccountID, settings.TunnelID, config); err != nil {
		return httperror.InternalServerError("Unable to update the tunnel configuration", err)
	}

	// Only remove the CNAME records that point to our tunnel
	target := cloudflare.TunnelTarget(settings.TunnelID)
	records, err := client.ListDNSRecordsByName(ctx, settings.ZoneID, hostname)
	if err != nil {
		return httperror.InternalServerError("Route removed, but unable to list its DNS records", err)
	}

	for _, record := range records {
		if record.Type != "CNAME" || !strings.EqualFold(record.Content, target) {
			continue
		}

		if err := client.DeleteDNSRecord(ctx, settings.ZoneID, record.ID); err != nil {
			return httperror.InternalServerError("Route removed, but unable to delete its DNS record", err)
		}
	}

	return response.Empty(w)
}

type routeUpdatePayload struct {
	// Hostname of the route to update
	Hostname string
	// New origin service
	Service string
	// Skip TLS verification of an HTTPS origin (self-signed certificates)
	NoTLSVerify bool
}

func (p *routeUpdatePayload) Validate(r *http.Request) error {
	p.Hostname = strings.ToLower(strings.TrimSpace(p.Hostname))
	p.Service = strings.TrimSpace(p.Service)

	if p.Hostname == "" {
		return errors.New("hostname is required")
	}

	return validateService(p.Service)
}

// @id CloudflareRouteUpdate
// @summary Change the origin service of a published hostname
// @description The DNS record is kept, only the tunnel ingress rule changes.
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param body body routeUpdatePayload true "Route"
// @success 200 {object} Route "Success"
// @failure 400 "Invalid request"
// @failure 404 "Route not found"
// @failure 500 "Server error"
// @router /cloudflare/routes [put]
func (h *Handler) routeUpdate(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	var payload routeUpdatePayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return httperror.BadRequest("Invalid request payload", err)
	}

	settings, client, herr := h.configuredClient()
	if herr != nil {
		return herr
	}

	ctx := r.Context()

	h.mu.Lock()
	defer h.mu.Unlock()

	config, err := client.GetTunnelConfig(ctx, settings.AccountID, settings.TunnelID)
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the tunnel configuration", err)
	}

	idx := slices.IndexFunc(config.Ingress, func(rule cloudflare.IngressRule) bool {
		return strings.EqualFold(rule.Hostname, payload.Hostname)
	})
	if idx == -1 {
		return httperror.NotFound("No route found for this hostname", errRouteNotFound)
	}

	config.Ingress[idx].Service = payload.Service
	config.Ingress[idx].SetNoTLSVerify(payload.NoTLSVerify)

	if err := client.UpdateTunnelConfig(ctx, settings.AccountID, settings.TunnelID, config); err != nil {
		return httperror.InternalServerError("Unable to update the tunnel configuration", err)
	}

	return response.JSON(w, Route{
		Hostname:    config.Ingress[idx].Hostname,
		Service:     payload.Service,
		NoTLSVerify: payload.NoTLSVerify,
	})
}
