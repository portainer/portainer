package registries

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/apikey"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/portainer/portainer/api/jwt"
	"github.com/portainer/portainer/pkg/fips"

	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	fips.InitFIPS(false)
}

func TestHideFields_AccessToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		hideAccesses bool
		wantExpiry   int64
	}{
		{name: "accesses visible", hideAccesses: false, wantExpiry: 1234},
		{name: "accesses hidden", hideAccesses: true, wantExpiry: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			registry := &portainer.Registry{
				Password:          "secret",
				AccessToken:       "token",
				AccessTokenExpiry: 1234,
			}

			hideFields(registry, tt.hideAccesses)

			assert.Empty(t, registry.Password)
			assert.Empty(t, registry.AccessToken)
			assert.Equal(t, tt.wantExpiry, registry.AccessTokenExpiry)
		})
	}
}

func TestHandler_pingRegistry_RequiresAdmin(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, true)

	admin := &portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	require.NoError(t, store.User().Create(admin))

	standard := &portainer.User{ID: 2, Username: "standard", Role: portainer.StandardUserRole}
	require.NoError(t, store.User().Create(standard))

	jwtService, err := jwt.NewService("1h", store)
	require.NoError(t, err)

	apiKeyService := apikey.NewAPIKeyService(store.APIKeyRepository(), store.User())
	h := NewHandler(security.NewRequestBouncer(t.Context(), store, jwtService, apiKeyService))
	h.DataStore = store

	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(registry.Close)

	payload, err := json.Marshal(registryPingPayload{
		Type:     portainer.CustomRegistry,
		URL:      strings.TrimPrefix(registry.URL, "http://"),
		Username: "user",
		Password: "pass",
	})
	require.NoError(t, err)

	tests := []struct {
		name       string
		user       *portainer.User
		wantStatus int
	}{
		{name: "admin can ping", user: admin, wantStatus: http.StatusOK},
		{name: "standard user is forbidden", user: standard, wantStatus: http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token, _, err := jwtService.GenerateToken(&portainer.TokenData{ID: tt.user.ID, Username: tt.user.Username, Role: tt.user.Role})
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/registries/ping", bytes.NewReader(payload))
			testhelpers.AddTestSecurityCookie(req, token)

			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)

			assert.Equal(t, tt.wantStatus, rr.Code)
		})
	}
}
