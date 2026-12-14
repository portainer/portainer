package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/jwt"

	"github.com/stretchr/testify/require"
)

type stubOAuthService struct {
	username string
}

func (s stubOAuthService) Authenticate(ctx context.Context, code string, configuration *portainer.OAuthSettings) (string, error) {
	return s.username, nil
}

func TestValidateOAuth_UsernameMatching(t *testing.T) {
	t.Parallel()

	f := func(existingUsername, oauthUsername string, autoCreateUsers bool, expectedStatus int, expectedUsername string) {
		t.Helper()

		_, dataStore := datastore.MustNewTestStore(t, true, false)

		settings, err := dataStore.Settings().Settings()
		require.NoError(t, err)
		settings.AuthenticationMethod = portainer.AuthenticationOAuth
		settings.OAuthSettings.OAuthAutoCreateUsers = autoCreateUsers
		require.NoError(t, dataStore.Settings().UpdateSettings(settings))

		require.NoError(t, dataStore.User().Create(&portainer.User{Username: "admin", Role: portainer.AdministratorRole}))

		existing := &portainer.User{Username: existingUsername, Role: portainer.AdministratorRole}
		require.NoError(t, dataStore.User().Create(existing))

		jwtService, err := jwt.NewService("1h", dataStore)
		require.NoError(t, err)

		handler := &Handler{
			DataStore:    dataStore,
			OAuthService: stubOAuthService{username: oauthUsername},
			JWTService:   jwtService,
		}

		req := httptest.NewRequest(http.MethodPost, "/auth/oauth/validate", strings.NewReader(`{"Code":"code"}`))
		req.Header.Set("Content-Type", "application/json")

		handlerErr := handler.validateOAuth(httptest.NewRecorder(), req)
		if expectedStatus != http.StatusOK {
			require.NotNil(t, handlerErr)
			require.Equal(t, expectedStatus, handlerErr.StatusCode)

			return
		}
		require.Nil(t, handlerErr)

		signedIn, err := dataStore.User().UserByUsername(oauthUsername)
		require.NoError(t, err)
		require.Equal(t, expectedUsername, signedIn.Username)

		stored, err := dataStore.User().Read(existing.ID)
		require.NoError(t, err)
		require.Equal(t, existingUsername, stored.Username)
	}

	// ASCII case differences still sign in as the existing user
	f("secure", "SECURE", false, http.StatusOK, "secure")

	// A name stored lowercase still signs in when the IdP sends it with an accented capital
	f("\u00E9ric", "\u00C9ric", false, http.StatusOK, "\u00E9ric")

	// A long s look-alike is a different identity and is not provisioned
	f("secure", "\u017Fecure", false, http.StatusForbidden, "")

	// A kelvin sign look-alike is created as its own user, not stored under the existing name
	f("kate", "\u212Aate", true, http.StatusOK, "\u212Aate")
}
