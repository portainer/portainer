package cloudflare

import (
	"errors"
	"net/http"
	"strings"

	"github.com/portainer/portainer/api/cloudflare"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"
)

type settingsResponse struct {
	AccountID            string
	TunnelID             string
	ZoneID               string
	ZoneName             string
	CloudflaredContainer string
	// Whether an API token is stored (the token itself is never returned)
	HasToken bool
	// Whether every required field is set
	Configured bool
	// Name of the tunnel, filled when the settings are saved
	TunnelName string `json:",omitempty"`
}

func toResponse(s *Settings) settingsResponse {
	return settingsResponse{
		AccountID:            s.AccountID,
		TunnelID:             s.TunnelID,
		ZoneID:               s.ZoneID,
		ZoneName:             s.ZoneName,
		CloudflaredContainer: defaultConnectorName,
		HasToken:             s.APIToken != "",
		Configured:           s.isConfigured(),
	}
}

// @id CloudflareSettingsInspect
// @summary Inspect the Cloudflare integration settings
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @produce json
// @success 200 {object} settingsResponse "Success"
// @failure 500 "Server error"
// @router /cloudflare/settings [get]
func (h *Handler) settingsInspect(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	settings, err := h.loadSettings()
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the Cloudflare settings", err)
	}

	return response.JSON(w, toResponse(settings))
}

type settingsUpdatePayload struct {
	// Leave empty to keep the stored token
	APIToken  string
	AccountID string
	// Leave empty to let Portainer create a new remotely-managed tunnel
	TunnelID string
	// Name of the tunnel created when TunnelID is empty (default: portainer)
	TunnelName string
	ZoneID     string
}

func (p *settingsUpdatePayload) Validate(r *http.Request) error {
	p.APIToken = strings.TrimSpace(p.APIToken)
	p.AccountID = strings.TrimSpace(p.AccountID)
	p.TunnelID = strings.TrimSpace(p.TunnelID)
	p.TunnelName = strings.TrimSpace(p.TunnelName)
	p.ZoneID = strings.TrimSpace(p.ZoneID)

	if p.AccountID == "" || p.ZoneID == "" {
		return errors.New("AccountID and ZoneID are required")
	}

	if p.TunnelName == "" {
		p.TunnelName = defaultTunnelName
	}

	return nil
}

// @id CloudflareSettingsUpdate
// @summary Update the Cloudflare integration settings
// @description The token, tunnel and zone are validated against the Cloudflare API before being saved.
// @description **Access policy**: administrator
// @tags cloudflare
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param body body settingsUpdatePayload true "Cloudflare settings"
// @success 200 {object} settingsResponse "Success"
// @failure 400 "Invalid request or rejected by Cloudflare"
// @failure 500 "Server error"
// @router /cloudflare/settings [put]
func (h *Handler) settingsUpdate(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	var payload settingsUpdatePayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return httperror.BadRequest("Invalid request payload", err)
	}

	settings, err := h.loadSettings()
	if err != nil {
		return httperror.InternalServerError("Unable to retrieve the Cloudflare settings", err)
	}

	token := settings.APIToken
	if payload.APIToken != "" {
		token = payload.APIToken
	}

	if token == "" {
		return httperror.BadRequest("An API token is required", errors.New("missing API token"))
	}

	client := h.newClient(token)

	zone, err := client.GetZone(r.Context(), payload.ZoneID)
	if err != nil {
		return httperror.BadRequest("Unable to access the DNS zone with this token", err)
	}

	// Reading the zone only needs "Zone: Read": make sure the token can also
	// manage its DNS records, otherwise publishing would fail later
	if _, err := client.ListDNSRecordsByName(r.Context(), zone.ID, zone.Name); err != nil {
		return httperror.BadRequest(`The token cannot manage the DNS records of this zone. Add a Zone policy for this domain with "DNS: Edit"`, err)
	}

	var tunnel *cloudflare.Tunnel
	if payload.TunnelID == "" {
		tunnel, err = client.CreateTunnel(r.Context(), payload.AccountID, payload.TunnelName)
		if err != nil {
			return httperror.BadRequest("Unable to create the tunnel with this token", err)
		}
	} else {
		tunnel, err = client.GetTunnel(r.Context(), payload.AccountID, payload.TunnelID)
		if err != nil {
			return httperror.BadRequest("Unable to access the tunnel with this token", err)
		}

		if _, err := client.GetTunnelConfig(r.Context(), payload.AccountID, tunnel.ID); err != nil {
			return httperror.BadRequest("Unable to read the tunnel configuration. Make sure the tunnel is remotely managed (created from the dashboard or by Portainer)", err)
		}
	}

	newSettings := &Settings{
		APIToken:             token,
		AccountID:            payload.AccountID,
		TunnelID:             tunnel.ID,
		ZoneID:               zone.ID,
		ZoneName:             zone.Name,
		CloudflaredContainer: defaultConnectorName,
	}

	if err := h.saveSettings(newSettings); err != nil {
		return httperror.InternalServerError("Unable to persist the Cloudflare settings", err)
	}

	resp := toResponse(newSettings)
	resp.TunnelName = tunnel.Name

	return response.JSON(w, resp)
}
