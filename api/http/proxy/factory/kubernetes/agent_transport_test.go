package kubernetes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/pkg/agentidentity"
	"github.com/portainer/portainer/pkg/agentsign"
	"github.com/portainer/portainer/pkg/testhelpers"

	"github.com/stretchr/testify/require"
)

// recordingReverseTunnelService records calls to UpdateLastActivity so tests can
// assert whether the Edge keep-alive path fired.
type recordingReverseTunnelService struct {
	portainer.ReverseTunnelService
	updateLastActivityCalls []portainer.EndpointID
}

func (s *recordingReverseTunnelService) UpdateLastActivity(endpointID portainer.EndpointID) {
	s.updateLastActivityCalls = append(s.updateLastActivityCalls, endpointID)
}

// newTestAgentTransport builds an agentTransport directly rather than through
// NewAgentTransport, which wraps its round tripper in SSRF protections that
// reject the loopback address httptest serves on.
func newTestAgentTransport(t *testing.T, signatureService portainer.DigitalSignatureService) *agentTransport {
	t.Helper()

	endpoint := &portainer.Endpoint{ID: 1}

	return &agentTransport{
		signatureService: signatureService,
		baseTransport:    newBaseTransport(&http.Transport{}, newTestTokenManager(), endpoint, nil, nil, nil),
	}
}

const standardUserID portainer.UserID = 2

// newTestTokenManager caches a service account token for standardUserID, so a
// standard user's round trip does not need a Kubernetes client to create one.
func newTestTokenManager() *tokenManager {
	return &tokenManager{
		tokenCache: &tokenCache{userTokenCache: map[portainer.UserID]string{standardUserID: "standard-user-token"}},
	}
}

// newAdminRequest builds a request carrying admin token data, which
// getRoundTripToken needs before the transport reaches the signing step.
func newAdminRequest(t *testing.T, url string) *http.Request {
	t.Helper()

	return newRequestWithTokenData(t, url, &portainer.TokenData{
		ID:       1,
		Username: "admin",
		Role:     portainer.AdministratorRole,
	})
}

func newStandardUserRequest(t *testing.T, url string) *http.Request {
	t.Helper()

	return newRequestWithTokenData(t, url, &portainer.TokenData{
		ID:       standardUserID,
		Username: "standard",
		Role:     portainer.StandardUserRole,
	})
}

func newRequestWithTokenData(t *testing.T, url string, tokenData *portainer.TokenData) *http.Request {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, url, nil)
	request.RequestURI = ""

	return request.WithContext(security.StoreTokenData(request, tokenData))
}

func assertAgentSignatureHeaders(t *testing.T, headers http.Header, wantSigned bool) {
	t.Helper()

	if !wantSigned {
		require.Empty(t, headers.Get(portainer.PortainerAgentPublicKeyHeader))
		require.Empty(t, headers.Get(portainer.PortainerAgentSignatureHeader))

		return
	}

	require.NotEmpty(t, headers.Get(portainer.PortainerAgentPublicKeyHeader))
	require.NotEmpty(t, headers.Get(portainer.PortainerAgentSignatureHeader))
}

func TestAgentTransport_roundTrip_SignsOnlyOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		fipsMode   bool
		wantSigned bool
	}{
		{name: "signs the request outside FIPS mode", fipsMode: false, wantSigned: true},
		{name: "omits the signature in FIPS mode", fipsMode: true, wantSigned: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var capturedHeaders http.Header
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedHeaders = r.Header.Clone()
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			transport := newTestAgentTransport(t, testhelpers.NewSignatureService(t))
			request := newAdminRequest(t, server.URL+"/namespaces")

			resp, err := transport.roundTrip(request, test.fipsMode)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			assertAgentSignatureHeaders(t, capturedHeaders, test.wantSigned)
			// The agent identity is unrelated to the legacy signature and must be
			// sent in both modes.
			require.Equal(t, string(agentsign.ReasonAdmin), capturedHeaders.Get(agentsign.ReasonHeader))
		})
	}
}

// An administrator has no service account token on an agent, so the agent acts
// as itself for a signed admin reason. Any other user acts as their own service
// account, and a user with no token never reaches the agent.
func TestAgentTransport_roundTrip_SendsOneIdentity(t *testing.T) {
	t.Parallel()

	const userID = 2

	tests := []struct {
		name       string
		role       portainer.UserRole
		userToken  string
		wantToken  string
		wantReason string
		wantErr    error
	}{
		{name: "administrator", role: portainer.AdministratorRole, wantReason: string(agentsign.ReasonAdmin)},
		{name: "standard user", role: portainer.StandardUserRole, userToken: "user-sa-token", wantToken: "user-sa-token"},
		{name: "standard user without a token", role: portainer.StandardUserRole, wantErr: agentidentity.ErrEmptyToken},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var capturedHeaders http.Header
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedHeaders = r.Header.Clone()
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			tokenCache := NewTokenCacheManager().GetOrCreateTokenCache(1)
			tokenCache.userTokenCache[userID] = test.userToken

			transport := &agentTransport{
				signatureService: testhelpers.NewSignatureService(t),
				baseTransport:    newBaseTransport(&http.Transport{}, &tokenManager{tokenCache: tokenCache}, &portainer.Endpoint{ID: 1}, nil, nil, nil),
			}

			request := httptest.NewRequest(http.MethodGet, server.URL+"/kubernetes/api/v1/namespaces", nil)
			request.RequestURI = ""
			request.Header.Set(agentsign.ReasonHeader, string(agentsign.ReasonPortainer))
			request = request.WithContext(security.StoreTokenData(request, &portainer.TokenData{ID: userID, Role: test.role}))

			resp, err := transport.roundTrip(request, false)
			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)
				require.Nil(t, capturedHeaders, "the request must not reach the agent")

				return
			}

			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			require.Equal(t, test.wantToken, capturedHeaders.Get(portainer.PortainerAgentKubernetesSATokenHeader))
			require.Equal(t, test.wantReason, capturedHeaders.Get(agentsign.ReasonHeader))
		})
	}
}

// In FIPS mode the signature must never be computed, not merely dropped after the
// fact, so a signature service that always fails must not break the round trip.
func TestAgentTransport_roundTrip_FIPSModeNeverCreatesSignature(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := newTestAgentTransport(t, testhelpers.NewFailingSignatureService())
	request := newAdminRequest(t, server.URL+"/namespaces")

	resp, err := transport.roundTrip(request, true)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
}

func TestAgentTransport_roundTrip_SignatureFailurePropagatesOutsideFIPSMode(t *testing.T) {
	t.Parallel()

	transport := newTestAgentTransport(t, testhelpers.NewFailingSignatureService())
	request := newAdminRequest(t, "http://example.com/namespaces")

	resp, err := transport.roundTrip(request, false)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}

	require.ErrorContains(t, err, "signature failure")
}

func TestAgentTransport_roundTrip_LimitsStandardUsersToKubernetesRoutes(t *testing.T) {
	t.Parallel()

	transport := newTestAgentTransport(t, testhelpers.NewSignatureService(t))

	assertAgentRouteAccess(t, func(request *http.Request) (*http.Response, error) {
		return transport.roundTrip(request, false)
	})
}

func TestAgentTransport_roundTrip_DockerHubStatusChecksRegistryAccess(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, true, false)
	endpoint := &portainer.Endpoint{
		ID:                 1,
		Type:               portainer.AgentOnKubernetesEnvironment,
		UserAccessPolicies: portainer.UserAccessPolicies{standardUserID: portainer.AccessPolicy{}},
	}
	// The store assigns user IDs in order, so the admin takes ID 1 and the
	// standard user gets the ID newTestTokenManager caches a token for.
	require.NoError(t, store.User().Create(&portainer.User{Username: "admin", Role: portainer.AdministratorRole}))
	standard := &portainer.User{Username: "standard", Role: portainer.StandardUserRole}
	require.NoError(t, store.User().Create(standard))
	require.Equal(t, standardUserID, standard.ID)
	require.NoError(t, store.Endpoint().Create(endpoint))

	granted := &portainer.Registry{
		Type: portainer.DockerHubRegistry,
		Name: "granted-registry",
		RegistryAccesses: portainer.RegistryAccesses{
			endpoint.ID: portainer.RegistryAccessPolicies{
				UserAccessPolicies: portainer.UserAccessPolicies{standardUserID: portainer.AccessPolicy{}},
			},
		},
	}
	require.NoError(t, store.Registry().Create(granted))

	notGranted := &portainer.Registry{Type: portainer.DockerHubRegistry, Name: "someone-elses-registry"}
	require.NoError(t, store.Registry().Create(notGranted))

	tests := []struct {
		name          string
		registryID    portainer.RegistryID
		wantForwarded bool
	}{
		{name: "a user granted the registry reaches the agent", registryID: granted.ID, wantForwarded: true},
		{name: "a user without access to the registry is denied", registryID: notGranted.ID},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var forwarded atomic.Bool
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwarded.Store(true)
				w.WriteHeader(http.StatusOK)
			}))
			defer agent.Close()

			transport := &agentTransport{
				signatureService: testhelpers.NewSignatureService(t),
				baseTransport:    newBaseTransport(&http.Transport{}, newTestTokenManager(), endpoint, nil, store, nil),
			}

			resp, err := transport.roundTrip(newStandardUserRequest(t, fmt.Sprintf("%s/v2/dockerhub/%d", agent.URL, test.registryID)), false)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			require.Equal(t, test.wantForwarded, forwarded.Load(), "registry credentials reach the agent only for a granted registry")
			if !test.wantForwarded {
				require.Equal(t, http.StatusForbidden, resp.StatusCode)
			}
		})
	}
}
