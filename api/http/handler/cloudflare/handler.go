// Package cloudflare exposes the HTTP API used by the UI to publish containers
// on a subdomain through a Cloudflare Tunnel (Zero Trust).
package cloudflare

import (
	"errors"
	"net/http"
	"sync"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/cloudflare"
	"github.com/portainer/portainer/api/dataservices"
	dockerclient "github.com/portainer/portainer/api/docker/client"
	"github.com/portainer/portainer/api/http/security"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"

	"github.com/gorilla/mux"
	"github.com/rs/zerolog/log"
)

const (
	bucketName  = "cloudflare"
	settingsKey = "SETTINGS"
)

var errNotConfigured = errors.New("the Cloudflare integration is not configured")

// Settings holds the Cloudflare integration configuration.
type Settings struct {
	// API token with "Account > Cloudflare Tunnel > Edit" and "Zone > DNS > Edit" permissions
	APIToken string
	// Cloudflare account ID owning the tunnel
	AccountID string
	// ID of the remotely-managed tunnel
	TunnelID string
	// ID of the DNS zone where subdomains are created
	ZoneID string
	// Name of the DNS zone (e.g. example.com), resolved from ZoneID
	ZoneName string
	// Name of the cloudflared container. Always defaultConnectorName, kept for
	// compatibility with settings saved by earlier versions.
	CloudflaredContainer string
}

func (s *Settings) isConfigured() bool {
	return s.APIToken != "" && s.AccountID != "" && s.TunnelID != "" && s.ZoneID != "" && s.ZoneName != ""
}

// Handler is the HTTP handler used to handle Cloudflare operations.
type Handler struct {
	*mux.Router
	connection          portainer.Connection
	dataStore           dataservices.DataStore
	dockerClientFactory *dockerclient.ClientFactory
	// serializes read-modify-write cycles on the tunnel configuration
	mu sync.Mutex
	// overridable in tests
	newClient func(token string) *cloudflare.Client
}

// NewHandler returns a new Handler
func NewHandler(bouncer security.BouncerService, dataStore dataservices.DataStore, dockerClientFactory *dockerclient.ClientFactory) *Handler {
	h := &Handler{
		Router:              mux.NewRouter(),
		connection:          dataStore.Connection(),
		dataStore:           dataStore,
		dockerClientFactory: dockerClientFactory,
		newClient:           cloudflare.NewClient,
	}

	if err := h.connection.SetServiceName(bucketName); err != nil {
		log.Error().Err(err).Msg("unable to initialize the cloudflare bucket")
	}

	h.Handle("/cloudflare/settings",
		bouncer.AdminAccess(httperror.LoggerHandler(h.settingsInspect))).Methods(http.MethodGet)
	h.Handle("/cloudflare/settings",
		bouncer.AdminAccess(httperror.LoggerHandler(h.settingsUpdate))).Methods(http.MethodPut)
	h.Handle("/cloudflare/routes",
		bouncer.AdminAccess(httperror.LoggerHandler(h.routeList))).Methods(http.MethodGet)
	h.Handle("/cloudflare/routes",
		bouncer.AdminAccess(httperror.LoggerHandler(h.routeCreate))).Methods(http.MethodPost)
	h.Handle("/cloudflare/routes",
		bouncer.AdminAccess(httperror.LoggerHandler(h.routeUpdate))).Methods(http.MethodPut)
	h.Handle("/cloudflare/routes",
		bouncer.AdminAccess(httperror.LoggerHandler(h.routeDelete))).Methods(http.MethodDelete)
	h.Handle("/cloudflare/tunnel",
		bouncer.AdminAccess(httperror.LoggerHandler(h.tunnelStatus))).Methods(http.MethodGet)
	h.Handle("/cloudflare/connector",
		bouncer.AdminAccess(httperror.LoggerHandler(h.connectorStart))).Methods(http.MethodPost)

	return h
}

func (h *Handler) loadSettings() (*Settings, error) {
	var settings Settings

	err := h.connection.GetObject(bucketName, []byte(settingsKey), &settings)
	if err != nil && !dataservices.IsErrObjectNotFound(err) {
		return nil, err
	}

	return &settings, nil
}

func (h *Handler) saveSettings(settings *Settings) error {
	return h.connection.UpdateObject(bucketName, []byte(settingsKey), settings)
}

// configuredClient loads the settings and returns a client, or a 400 error if
// the integration is not configured yet.
func (h *Handler) configuredClient() (*Settings, *cloudflare.Client, *httperror.HandlerError) {
	settings, err := h.loadSettings()
	if err != nil {
		return nil, nil, httperror.InternalServerError("Unable to retrieve the Cloudflare settings", err)
	}

	if !settings.isConfigured() {
		return nil, nil, httperror.BadRequest("Configure the Cloudflare integration in Settings first", errNotConfigured)
	}

	return settings, h.newClient(settings.APIToken), nil
}
