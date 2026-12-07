package endpoints

import (
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"

	"github.com/gorilla/mux"
	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEndpointRegistriesList_RequiresEnvironmentAccess(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, true)

	admin := &portainer.User{Username: "admin", Role: portainer.AdministratorRole}
	err := store.User().Create(admin)
	require.NoError(t, err)

	member := &portainer.User{Username: "member", Role: portainer.StandardUserRole}
	err = store.User().Create(member)
	require.NoError(t, err)

	outsider := &portainer.User{Username: "outsider", Role: portainer.StandardUserRole}
	err = store.User().Create(outsider)
	require.NoError(t, err)

	endpoint := &portainer.Endpoint{
		ID:                 1,
		GroupID:            1,
		Type:               portainer.AgentOnKubernetesEnvironment,
		UserAccessPolicies: portainer.UserAccessPolicies{member.ID: {}},
	}
	err = store.Endpoint().Create(endpoint)
	require.NoError(t, err)

	registry := &portainer.Registry{
		Name: "registry",
		RegistryAccesses: portainer.RegistryAccesses{
			endpoint.ID: {Namespaces: []string{"default"}},
		},
	}
	err = store.Registry().Create(registry)
	require.NoError(t, err)

	handler := NewHandler(security.NewRequestBouncer(t.Context(), store, nil, nil))
	handler.DataStore = store

	f := func(user *portainer.User, url string, wantStatus int) {
		t.Helper()

		r := httptest.NewRequest(http.MethodGet, url, nil)
		r = mux.SetURLVars(r, map[string]string{"id": "1"})
		r = r.WithContext(security.StoreTokenData(r, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}))
		r = r.WithContext(security.StoreRestrictedRequestContext(r, &security.RestrictedRequestContext{
			IsAdmin: user.Role == portainer.AdministratorRole,
			UserID:  user.ID,
			User:    user,
		}))

		rr := httptest.NewRecorder()
		handlerErr := handler.endpointRegistriesList(rr, r)
		if wantStatus != http.StatusOK {
			require.NotNil(t, handlerErr)
			require.Equal(t, wantStatus, handlerErr.StatusCode)

			return
		}

		require.Nil(t, handlerErr)
		require.Equal(t, http.StatusOK, rr.Code)

		var registries []portainer.Registry
		err := json.Unmarshal(rr.Body.Bytes(), &registries)
		require.NoError(t, err)
		require.Len(t, registries, 1)
	}

	// A user without access to the environment cannot list the default namespace registries
	f(outsider, "/endpoints/1/registries?namespace=default", http.StatusForbidden)

	// A user without access to the environment gets a 403 rather than a 500 without a namespace
	f(outsider, "/endpoints/1/registries", http.StatusForbidden)

	// An environment member still sees the default namespace registries
	f(member, "/endpoints/1/registries?namespace=default", http.StatusOK)

	// An admin still sees the default namespace registries
	f(admin, "/endpoints/1/registries?namespace=default", http.StatusOK)

	// An admin still sees every registry without a namespace
	f(admin, "/endpoints/1/registries", http.StatusOK)
}

func TestHideRegistryFields_AccessToken(t *testing.T) {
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

			hideRegistryFields(registry, tt.hideAccesses)

			assert.Empty(t, registry.Password)
			assert.Empty(t, registry.AccessToken)
			assert.Equal(t, tt.wantExpiry, registry.AccessTokenExpiry)
		})
	}
}
