package jwt

import (
	"testing"
	"testing/synctest"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateSignedToken(t *testing.T) {
	t.Parallel()
	dataStore := testhelpers.NewDatastore(testhelpers.WithSettingsService(&portainer.Settings{}))
	svc, err := NewService("24h", dataStore)
	require.NoError(t, err, "failed to create a copy of service")

	token := &portainer.TokenData{
		Username: "Joe",
		ID:       1,
		Role:     1,
	}
	expiresAt := time.Now().Add(1 * time.Hour)

	generatedToken, err := svc.generateSignedToken(token, expiresAt, portainer.DefaultTokenScope, portainer.UnscopedToken)
	require.NoError(t, err, "failed to generate a signed token")

	parsedToken, err := jwt.ParseWithClaims(generatedToken, &claims{}, func(token *jwt.Token) (any, error) {
		return svc.secrets[portainer.DefaultTokenScope], nil
	})
	require.NoError(t, err, "failed to parse generated token")
	require.Equal(t, jwt.SigningMethodHS384, parsedToken.Method)

	tokenClaims, ok := parsedToken.Claims.(*claims)
	assert.True(t, ok, "failed to claims out of generated ticket")

	assert.Equal(t, token.Username, tokenClaims.Username)
	assert.Equal(t, int(token.ID), tokenClaims.UserID)
	assert.Equal(t, int(token.Role), tokenClaims.Role)
	assert.Equal(t, jwt.NewNumericDate(expiresAt), tokenClaims.ExpiresAt)
}

func TestGenerateSignedToken_InvalidScope(t *testing.T) {
	t.Parallel()
	dataStore := testhelpers.NewDatastore(testhelpers.WithSettingsService(&portainer.Settings{}))
	svc, err := NewService("24h", dataStore)
	require.NoError(t, err, "failed to create a copy of service")

	token := &portainer.TokenData{
		Username: "Joe",
		ID:       1,
		Role:     1,
	}
	expiresAt := time.Now().Add(1 * time.Hour)

	_, err = svc.generateSignedToken(token, expiresAt, "testing", portainer.UnscopedToken)
	require.Error(t, err)
	assert.Equal(t, "invalid scope: testing", err.Error())
}

func TestGenerationAndParsing(t *testing.T) {
	t.Parallel()
	_, store := datastore.MustNewTestStore(t, true, false)

	err := store.User().Create(&portainer.User{ID: 1})
	require.NoError(t, err)

	service, err := NewService("1h", store)
	require.NoError(t, err)

	expectedToken := &portainer.TokenData{
		Username: "User",
		ID:       1,
		Role:     1,
	}

	tokenString, _, err := service.GenerateToken(expectedToken)
	require.NoError(t, err)

	expectedToken.Token = tokenString

	token, _, _, err := service.ParseAndVerifyToken(tokenString)
	require.NoError(t, err)
	require.Equal(t, expectedToken, token.TokenData)
	require.Equal(t, portainer.DefaultTokenScope, token.Scope)
}

func TestExpiration(t *testing.T) {
	t.Parallel()
	synctest.Test(t, testExpiration)
}

func testExpiration(t *testing.T) {
	_, store := datastore.MustNewTestStore(t, true, false)

	err := store.User().Create(&portainer.User{ID: 1})
	require.NoError(t, err)

	service, err := NewService("1h", store)
	require.NoError(t, err)

	expectedToken := &portainer.TokenData{
		Username: "User",
		ID:       1,
		Role:     1,
	}

	service.SetUserSessionDuration(time.Second)

	tokenString, _, err := service.GenerateToken(expectedToken)
	require.NoError(t, err)

	expectedToken.Token = tokenString

	time.Sleep(2 * time.Second)

	_, _, _, err = service.ParseAndVerifyToken(tokenString)
	require.Error(t, err)
}
