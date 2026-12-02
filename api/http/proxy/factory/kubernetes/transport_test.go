package kubernetes

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/jwt"
	"github.com/portainer/portainer/api/kubernetes/cli"
	"github.com/portainer/portainer/pkg/libhttp/ssrf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MockJWTService implements portainer.JWTService for testing
type MockJWTService struct {
	generateTokenFunc func(data *portainer.TokenData) (string, error)
}

func (m *MockJWTService) GenerateToken(data *portainer.TokenData) (string, time.Time, error) {
	if m.generateTokenFunc != nil {
		token, err := m.generateTokenFunc(data)

		return token, time.Now().Add(24 * time.Hour), err
	}

	return "mock-token", time.Now().Add(24 * time.Hour), nil
}

func (m *MockJWTService) GenerateTokenForKubeconfig(data *portainer.TokenData, endpointID portainer.EndpointID) (string, error) {
	if m.generateTokenFunc != nil {
		return m.generateTokenFunc(data)
	}

	return "mock-kubeconfig-token", nil
}

func (m *MockJWTService) GenerateTokensForKubeconfig(data *portainer.TokenData, endpointIDs []portainer.EndpointID) (map[portainer.EndpointID]string, error) {
	tokens := make(map[portainer.EndpointID]string, len(endpointIDs))
	for _, endpointID := range endpointIDs {
		token, err := m.GenerateTokenForKubeconfig(data, endpointID)
		if err != nil {
			return nil, err
		}

		tokens[endpointID] = token
	}

	return tokens, nil
}

func (m *MockJWTService) ParseAndVerifyToken(token string) (*portainer.ScopedTokenData, string, time.Time, error) {
	return &portainer.ScopedTokenData{
		TokenData: &portainer.TokenData{ID: 1, Username: "mock", Role: portainer.AdministratorRole},
		Scope:     portainer.DefaultTokenScope,
	}, "mock-id", time.Now().Add(24 * time.Hour), nil
}

func (m *MockJWTService) ParseAndVerifySessionToken(token string) (*portainer.TokenData, string, time.Time, error) {
	tokenData, jti, expiresAt, err := m.ParseAndVerifyToken(token)
	if err != nil {
		return nil, "", time.Time{}, err
	}

	return tokenData.TokenData, jti, expiresAt, nil
}

func (m *MockJWTService) SetUserSessionDuration(userSessionDuration time.Duration) {
	// Mock implementation - not used in tests
}

func TestBaseTransport_AddTokenForExec(t *testing.T) {
	t.Parallel()
	// Setup test store and JWT service
	_, store := datastore.MustNewTestStore(t, true, false)

	// Create test users
	adminUser := &portainer.User{
		ID:       1,
		Username: "admin",
		Role:     portainer.AdministratorRole,
	}
	err := store.User().Create(adminUser)
	require.NoError(t, err)

	standardUser := &portainer.User{
		ID:       2,
		Username: "standard",
		Role:     portainer.StandardUserRole,
	}
	err = store.User().Create(standardUser)
	require.NoError(t, err)

	// Create JWT service
	jwtService, err := jwt.NewService("24h", store)
	require.NoError(t, err)

	// Create base transport
	transport := &baseTransport{
		jwtService: jwtService,
		endpoint:   &portainer.Endpoint{ID: 1},
	}

	tests := []struct {
		name           string
		tokenData      *portainer.TokenData
		setupRequest   func(*http.Request) *http.Request
		expectError    bool
		errorMsg       string
		expectPanic    bool
		verifyResponse func(*testing.T, *http.Request, *portainer.TokenData)
	}{
		{
			name: "admin user - successful token generation",
			tokenData: &portainer.TokenData{
				ID:       adminUser.ID,
				Username: adminUser.Username,
				Role:     adminUser.Role,
			},
			setupRequest: func(req *http.Request) *http.Request {
				return req.WithContext(security.StoreTokenData(req, &portainer.TokenData{
					ID:       adminUser.ID,
					Username: adminUser.Username,
					Role:     adminUser.Role,
				}))
			},
			expectError: false,
			verifyResponse: func(t *testing.T, req *http.Request, tokenData *portainer.TokenData) {
				authHeader := req.Header.Get("Authorization")
				assert.NotEmpty(t, authHeader)
				assert.True(t, strings.HasPrefix(authHeader, "Bearer "))

				token := authHeader[7:] // Remove "Bearer " prefix
				parsedTokenData, _, _, err := jwtService.ParseAndVerifyToken(token)
				require.NoError(t, err)
				assert.Equal(t, tokenData.ID, parsedTokenData.ID)
				assert.Equal(t, tokenData.Username, parsedTokenData.Username)
				assert.Equal(t, tokenData.Role, parsedTokenData.Role)
			},
		},
		{
			name: "standard user - successful token generation",
			tokenData: &portainer.TokenData{
				ID:       standardUser.ID,
				Username: standardUser.Username,
				Role:     standardUser.Role,
			},
			setupRequest: func(req *http.Request) *http.Request {
				return req.WithContext(security.StoreTokenData(req, &portainer.TokenData{
					ID:       standardUser.ID,
					Username: standardUser.Username,
					Role:     standardUser.Role,
				}))
			},
			expectError: false,
			verifyResponse: func(t *testing.T, req *http.Request, tokenData *portainer.TokenData) {
				authHeader := req.Header.Get("Authorization")
				assert.NotEmpty(t, authHeader)
				assert.True(t, strings.HasPrefix(authHeader, "Bearer "))

				token := authHeader[7:] // Remove "Bearer " prefix
				parsedTokenData, _, _, err := jwtService.ParseAndVerifyToken(token)
				require.NoError(t, err)
				assert.Equal(t, tokenData.ID, parsedTokenData.ID)
				assert.Equal(t, tokenData.Username, parsedTokenData.Username)
				assert.Equal(t, tokenData.Role, parsedTokenData.Role)
			},
		},
		{
			name:      "request without token data in context",
			tokenData: nil,
			setupRequest: func(req *http.Request) *http.Request {
				return req // Don't add token data to context
			},
			expectError: true,
			errorMsg:    "Unable to find JWT data in request context",
		},
		{
			name:      "request with nil token data",
			tokenData: nil,
			setupRequest: func(req *http.Request) *http.Request {
				return req.WithContext(security.StoreTokenData(req, nil))
			},
			expectPanic: true,
		},
		{
			name: "JWT service failure",
			tokenData: &portainer.TokenData{
				ID:       1,
				Username: "test",
				Role:     portainer.AdministratorRole,
			},
			setupRequest: func(req *http.Request) *http.Request {
				return req.WithContext(security.StoreTokenData(req, &portainer.TokenData{
					ID:       1,
					Username: "test",
					Role:     portainer.AdministratorRole,
				}))
			},
			expectPanic: true,
		},
		{
			name: "verify authorization header format",
			tokenData: &portainer.TokenData{
				ID:       adminUser.ID,
				Username: adminUser.Username,
				Role:     adminUser.Role,
			},
			setupRequest: func(req *http.Request) *http.Request {
				return req.WithContext(security.StoreTokenData(req, &portainer.TokenData{
					ID:       adminUser.ID,
					Username: adminUser.Username,
					Role:     adminUser.Role,
				}))
			},
			expectError: false,
			verifyResponse: func(t *testing.T, req *http.Request, tokenData *portainer.TokenData) {
				authHeader := req.Header.Get("Authorization")
				assert.NotEmpty(t, authHeader)
				assert.True(t, strings.HasPrefix(authHeader, "Bearer "))

				token := authHeader[7:] // Remove "Bearer " prefix
				assert.NotEmpty(t, token)
			},
		},
		{
			name: "verify header is overwritten on subsequent calls",
			tokenData: &portainer.TokenData{
				ID:       adminUser.ID,
				Username: adminUser.Username,
				Role:     adminUser.Role,
			},
			setupRequest: func(req *http.Request) *http.Request {
				req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{
					ID:       adminUser.ID,
					Username: adminUser.Username,
					Role:     adminUser.Role,
				}))
				// Set an existing Authorization header
				req.Header.Set("Authorization", "Bearer old-token")

				return req
			},
			expectError: false,
			verifyResponse: func(t *testing.T, req *http.Request, tokenData *portainer.TokenData) {
				authHeader := req.Header.Get("Authorization")
				assert.NotEqual(t, "Bearer old-token", authHeader)
				assert.True(t, strings.HasPrefix(authHeader, "Bearer "))

				token := authHeader[7:] // Remove "Bearer " prefix
				parsedTokenData, _, _, err := jwtService.ParseAndVerifyToken(token)
				require.NoError(t, err)
				assert.Equal(t, tokenData.ID, parsedTokenData.ID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create request
			request := httptest.NewRequest("GET", "/", nil)
			request = tt.setupRequest(request)

			// Determine which transport to use based on test case
			var testTransport *baseTransport
			if tt.name == "JWT service failure" {
				testTransport = &baseTransport{
					jwtService: nil,
					endpoint:   &portainer.Endpoint{ID: 1},
				}
			} else {
				testTransport = transport
			}

			// Call the function
			if tt.expectPanic {
				assert.Panics(t, func() {
					_ = testTransport.addTokenForExec(request)
				})
				return
			}

			err := testTransport.addTokenForExec(request)

			// Check results
			if tt.expectError {
				require.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				require.NoError(t, err)
				if tt.verifyResponse != nil {
					tt.verifyResponse(t, request, tt.tokenData)
				}
			}
		})
	}
}

func TestBaseTransport_AddTokenForExec_Integration(t *testing.T) {
	t.Parallel()
	// Create a test HTTP server to capture requests
	var capturedRequest *http.Request
	var capturedHeaders http.Header

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedRequest = r
		capturedHeaders = r.Header.Clone()
		_, _ = w.Write([]byte("success"))
	}))
	defer testServer.Close()

	// Create mock JWT service
	mockJWTService := &MockJWTService{
		generateTokenFunc: func(data *portainer.TokenData) (string, error) {
			return "mock-token-" + data.Username, nil
		},
	}

	// Create base transport
	transport := &baseTransport{
		httpTransport: &http.Transport{},
		jwtService:    mockJWTService,
		endpoint:      &portainer.Endpoint{ID: 1},
	}

	tests := []struct {
		name          string
		tokenData     *portainer.TokenData
		requestPath   string
		expectedToken string
	}{
		{
			name: "admin user exec request",
			tokenData: &portainer.TokenData{
				ID:       1,
				Username: "admin",
				Role:     portainer.AdministratorRole,
			},
			requestPath:   "/api/endpoints/1/kubernetes/api/v1/namespaces/default/pods/test-pod/exec",
			expectedToken: "mock-token-admin",
		},
		{
			name: "standard user exec request",
			tokenData: &portainer.TokenData{
				ID:       2,
				Username: "standard",
				Role:     portainer.StandardUserRole,
			},
			requestPath:   "/api/endpoints/1/kubernetes/api/v1/namespaces/default/pods/test-pod/exec",
			expectedToken: "mock-token-standard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset captured data
			capturedRequest = nil
			capturedHeaders = nil

			// Create request to the test server
			request, err := http.NewRequest("POST", testServer.URL+tt.requestPath, strings.NewReader(""))
			require.NoError(t, err)

			// Add token data to request context
			request = request.WithContext(security.StoreTokenData(request, tt.tokenData))

			// Call proxyPodsRequest which triggers addTokenForExec for POST /exec requests
			resp, err := transport.proxyPodsRequest(request, "default")
			require.NoError(t, err)
			defer func() {
				err := resp.Body.Close()
				require.NoError(t, err)
			}()

			// Verify the response
			assert.Equal(t, http.StatusOK, resp.StatusCode)

			// Verify the request was captured
			assert.NotNil(t, capturedRequest)
			assert.Equal(t, "POST", capturedRequest.Method)
			assert.Equal(t, tt.requestPath, capturedRequest.URL.Path)

			// Verify the authorization header was set correctly
			capturedAuthHeader := capturedHeaders.Get("Authorization")
			assert.NotEmpty(t, capturedAuthHeader)
			assert.True(t, strings.HasPrefix(capturedAuthHeader, "Bearer "))
			assert.Equal(t, "Bearer "+tt.expectedToken, capturedAuthHeader)
		})
	}
}

type serviceAccountRecordingKubeClient struct {
	portainer.KubeClient
	setupUserIDs []int
}

func (kcl *serviceAccountRecordingKubeClient) SetupUserServiceAccount(userID int, teamIDs []int, restrictDefaultNamespace bool) error {
	kcl.setupUserIDs = append(kcl.setupUserIDs, userID)

	return nil
}

// Writes to portainer-config only refresh the cached clients and user service accounts once
// Kubernetes accepted them, so a denied write cannot force a refresh
func TestProxyPortainerConfigUpdate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		upstreamStatus  int
		expectRefreshed bool
	}{
		{name: "accepted", upstreamStatus: http.StatusOK, expectRefreshed: true},
		{name: "forbidden", upstreamStatus: http.StatusForbidden, expectRefreshed: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, store := datastore.MustNewTestStore(t, true, false)

			endpoint := &portainer.Endpoint{
				ID:                 1,
				UserAccessPolicies: portainer.UserAccessPolicies{2: {}},
			}
			require.NoError(t, store.UpdateTx(func(tx dataservices.DataStoreTx) error {
				return tx.Endpoint().Create(endpoint)
			}))

			factory, err := cli.NewClientFactory(nil, nil, nil, "test", "", "")
			require.NoError(t, err)
			factory.SetProxyKubeClient("1", "2", &cli.KubeClient{})

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.upstreamStatus)
			}))
			defer upstream.Close()

			request, err := http.NewRequest(http.MethodPut, upstream.URL+"/api/v1/namespaces/portainer/configmaps/portainer-config", nil)
			require.NoError(t, err)
			request.RequestURI = "/api/endpoints/1/kubernetes/api/v1/namespaces/portainer/configmaps/portainer-config"

			kcl := &serviceAccountRecordingKubeClient{}
			transport := &baseTransport{
				httpTransport:    &http.Transport{},
				tokenManager:     &tokenManager{kubecli: kcl, dataStore: store},
				endpoint:         endpoint,
				k8sClientFactory: factory,
				dataStore:        store,
			}

			resp, err := transport.proxyKubernetesRequest(request)
			require.NoError(t, err)
			require.Equal(t, tt.upstreamStatus, resp.StatusCode)
			require.NoError(t, resp.Body.Close())

			_, cached := factory.GetProxyKubeClient("1", "2")
			assert.Equal(t, !tt.expectRefreshed, cached, "client cache should only be cleared after an accepted write")
			assert.Equal(t, tt.expectRefreshed, len(kcl.setupUserIDs) > 0, "service accounts should only be rebuilt after an accepted write")
		})
	}
}

func TestBaseTransportSendRequestWaitsForTheTunnel(t *testing.T) {
	t.Parallel()

	f := func(tunnelUp, reopensOnNewPort, canWait bool, body io.Reader, waitErr error, wantWaits int, wantErr bool) {
		t.Helper()

		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)

		addr := server.Listener.Addr().String()

		// Until the tunnel is up nothing listens on its port, so dialing it is refused
		bringTunnelUp := func() (string, error) {
			listenAddr := addr
			if reopensOnNewPort {
				listenAddr = "127.0.0.1:0"
			}

			listener, err := net.Listen("tcp", listenAddr)
			if err != nil {
				return "", err
			}

			server.Listener = listener
			server.Start()

			return listener.Addr().String(), nil
		}

		if tunnelUp {
			server.Start()
		} else {
			err := server.Listener.Close()
			require.NoError(t, err)
		}

		waits := 0
		transport := &baseTransport{httpTransport: ssrf.NewTransport(nil)}
		if canWait {
			transport.waitForTunnel = func() (string, error) {
				waits++
				if waitErr != nil {
					return "", waitErr
				}

				return bringTunnelUp()
			}
		}

		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/version", body)
		require.NoError(t, err)

		response, err := transport.sendRequest(request)
		require.Equal(t, wantWaits, waits)

		if wantErr {
			require.Error(t, err)

			return
		}

		require.NoError(t, err)
		require.Equal(t, http.StatusOK, response.StatusCode)

		err = response.Body.Close()
		require.NoError(t, err)
	}

	// The tunnel is up: the request goes through without waiting
	f(true, false, true, nil, nil, 0, false)

	// The tunnel is down: a request without a body waits for it and is retried
	f(false, false, true, nil, nil, 1, false)

	// The tunnel reopens on another port: the retry goes to the new port
	f(false, true, true, nil, nil, 1, false)

	// The tunnel is down: a request with a body is not retried, as its body may already be consumed
	f(false, false, true, strings.NewReader("{}"), nil, 0, true)

	// The tunnel is down and waiting for it fails: the error is returned
	f(false, false, true, nil, errors.New("unable to open the tunnel"), 1, true)

	// Transports that don't go through a tunnel never wait
	f(false, false, false, nil, nil, 0, true)
}

// agentRouteAccessTests are the paths a Kubernetes agent environment's proxy can
// forward once the environment prefix is stripped. A standard user may reach
// only the Kubernetes API and the DockerHub rate-limit check; every other agent
// route acts as the agent itself.
var agentRouteAccessTests = []struct {
	name          string
	admin         bool
	path          string
	wantForwarded bool
}{
	{name: "standard user reaches the Kubernetes API", path: "/kubernetes/api/v1/namespaces", wantForwarded: true},
	{name: "standard user reaches the Kubernetes API root", path: "/kubernetes", wantForwarded: true},
	{name: "standard user reaches the Kubernetes API root with a trailing slash", path: "/kubernetes/", wantForwarded: true},
	{name: "standard user reaches the DockerHub rate limits", path: "/v2/dockerhub/0", wantForwarded: true},
	{name: "standard user cannot read the agent's service account token", path: "/browse/get?path=/var/run/secrets/kubernetes.io/serviceaccount/token"},
	{name: "standard user cannot write files in the agent", path: "/browse/put"},
	{name: "standard user cannot browse through the v1 API", path: "/v1/browse/volume/ls?path=/"},
	{name: "standard user cannot browse through the v2 API", path: "/v2/browse/ls?path=/"},
	{name: "standard user cannot read host info", path: "/host/info"},
	{name: "standard user cannot read the Edge key", path: "/key"},
	{name: "standard user cannot list agents", path: "/agents"},
	{name: "standard user cannot read diagnostics", path: "/diagnostics"},
	{name: "standard user cannot open agent websockets", path: "/websocket/pod"},
	{name: "standard user cannot deploy through the agent's stack API", path: "/v2/kubernetes/stack"},
	{name: "standard user cannot reach the KubeSolo API", path: "/kubesolo/upgrade"},
	{name: "standard user cannot reach the agent's Docker API", path: "/containers/json"},
	{name: "standard user cannot escape the Kubernetes API with dot segments", path: "/kubernetes/../browse/get?path=/etc/hostname"},
	{name: "standard user cannot reach an agent route whose cleaned path is the Kubernetes API", path: "/browse/../kubernetes/api/v1/namespaces"},
	{name: "admin reaches the Kubernetes API", admin: true, path: "/kubernetes/api/v1/namespaces", wantForwarded: true},
	{name: "admin reaches agent routes", admin: true, path: "/browse/ls?path=/", wantForwarded: true},
}

// assertAgentRouteAccess sends every agentRouteAccessTests path through
// roundTrip and checks it reaches the agent only when the caller may use it.
// The subtests share roundTrip's transport, so they run one at a time.
func assertAgentRouteAccess(t *testing.T, roundTrip func(*http.Request) (*http.Response, error)) {
	t.Helper()

	for _, test := range agentRouteAccessTests {
		t.Run(test.name, func(t *testing.T) {
			var forwarded atomic.Bool
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwarded.Store(true)
				w.WriteHeader(http.StatusOK)
			}))
			defer agent.Close()

			request := newStandardUserRequest(t, agent.URL+test.path)
			if test.admin {
				request = newAdminRequest(t, agent.URL+test.path)
			}

			resp, err := roundTrip(request)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())

			require.Equal(t, test.wantForwarded, forwarded.Load())
			if !test.wantForwarded {
				require.Equal(t, http.StatusForbidden, resp.StatusCode)
			}
		})
	}
}
