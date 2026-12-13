package dockerhub

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"

	"github.com/stretchr/testify/require"
)

func TestRewriteStatusRequest(t *testing.T) {
	t.Parallel()

	admin := &portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	granted := &portainer.User{ID: 2, Username: "granted", Role: portainer.StandardUserRole}
	outsider := &portainer.User{ID: 3, Username: "outsider", Role: portainer.StandardUserRole}

	endpoint := &portainer.Endpoint{
		ID:   1,
		Type: portainer.AgentOnDockerEnvironment,
		UserAccessPolicies: portainer.UserAccessPolicies{
			granted.ID:  portainer.AccessPolicy{},
			outsider.ID: portainer.AccessPolicy{},
		},
	}

	dockerHub := &portainer.Registry{
		ID:             1,
		Type:           portainer.DockerHubRegistry,
		Authentication: true,
		Username:       "hub-user",
		Password:       "hub-password",
		AccessToken:    "hub-access-token",
		RegistryAccesses: portainer.RegistryAccesses{
			endpoint.ID: portainer.RegistryAccessPolicies{
				UserAccessPolicies: portainer.UserAccessPolicies{granted.ID: portainer.AccessPolicy{}},
			},
		},
	}

	quay := &portainer.Registry{
		ID:   2,
		Type: portainer.QuayRegistry,
		RegistryAccesses: portainer.RegistryAccesses{
			endpoint.ID: portainer.RegistryAccessPolicies{
				UserAccessPolicies: portainer.UserAccessPolicies{granted.ID: portainer.AccessPolicy{}},
			},
		},
	}

	_, store := datastore.MustNewTestStore(t, true, false)
	for _, user := range []*portainer.User{admin, granted, outsider} {
		require.NoError(t, store.User().Create(user))
	}
	require.NoError(t, store.Endpoint().Create(endpoint))
	require.NoError(t, store.Registry().Create(dockerHub))
	require.NoError(t, store.Registry().Create(quay))

	credentialsBody := `{"authentication":true,"username":"hub-user","password":"hub-password"}`
	anonymousBody := `{"authentication":false,"username":"","password":""}`

	tests := []struct {
		name       string
		user       *portainer.User
		registryID portainer.RegistryID
		wantErr    error
		wantBody   string
	}{
		{name: "anyone checks the anonymous DockerHub limits", user: outsider, registryID: 0, wantBody: anonymousBody},
		{name: "a user granted the registry sends only its credentials", user: granted, registryID: dockerHub.ID, wantBody: credentialsBody},
		{name: "an admin uses any registry", user: admin, registryID: dockerHub.ID, wantBody: credentialsBody},
		{name: "a user without access to the registry is denied", user: outsider, registryID: dockerHub.ID, wantErr: ErrRegistryAccessDenied},
		{name: "an unknown registry is denied", user: granted, registryID: 99, wantErr: ErrRegistryAccessDenied},
		{name: "a registry that is not DockerHub is refused", user: granted, registryID: quay.ID, wantErr: ErrInvalidRegistryType},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v2/dockerhub/%d", test.registryID), nil)
			request = request.WithContext(security.StoreTokenData(request, &portainer.TokenData{
				ID:       test.user.ID,
				Username: test.user.Username,
				Role:     test.user.Role,
			}))

			err := RewriteStatusRequest(request, store, nil, endpoint.ID)
			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)
				return
			}
			require.NoError(t, err)

			require.Equal(t, http.MethodPost, request.Method)
			require.Equal(t, "/v2/dockerhub", request.URL.Path)

			body, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			require.JSONEq(t, test.wantBody, string(body))
			require.Equal(t, int64(len(body)), request.ContentLength)
		})
	}
}

func TestRewriteStatusRequest_MissingRegistryID(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodGet, "/v2/dockerhub/", nil)

	require.Error(t, RewriteStatusRequest(request, nil, nil, 1))
}

// failingUserStore fails every user lookup, as a database outage would.
type failingUserStore struct {
	dataservices.DataStore
}

func (failingUserStore) User() dataservices.UserService {
	return failingUserService{}
}

// failingUserService implements only Read, the one method the access check calls.
type failingUserService struct {
	dataservices.UserService
}

func (failingUserService) Read(portainer.UserID) (*portainer.User, error) {
	return nil, errors.New("database unavailable")
}

func TestRewriteStatusRequest_ServerErrorIsNotAccessDenied(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, false)
	registry := &portainer.Registry{Type: portainer.DockerHubRegistry}
	require.NoError(t, store.Registry().Create(registry))

	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v2/dockerhub/%d", registry.ID), nil)
	request = request.WithContext(security.StoreTokenData(request, &portainer.TokenData{ID: 2, Username: "user", Role: portainer.StandardUserRole}))

	err := RewriteStatusRequest(request, failingUserStore{DataStore: store}, nil, 1)

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRegistryAccessDenied, "a server error must not be reported as access denied")
}
