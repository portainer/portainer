package chisel

import (
	"encoding/base64"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/filesystem"
	"github.com/portainer/portainer/pkg/libcrypto"

	chclient "github.com/jpillora/chisel/client"
	"github.com/stretchr/testify/require"
)

type testSettingsService struct {
	dataservices.SettingsService
}

func (s *testSettingsService) Settings() (*portainer.Settings, error) {
	return &portainer.Settings{
		EdgeAgentCheckinInterval: 1,
	}, nil
}

type testStore struct {
	dataservices.DataStore
}

func (s *testStore) Settings() dataservices.SettingsService {
	return &testSettingsService{}
}

func TestGetUnusedPort(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name            string
		existingTunnels map[portainer.EndpointID]*portainer.TunnelDetails
		expectedError   error
	}{
		{
			name: "simple case",
		},
		{
			name: "existing tunnels",
			existingTunnels: map[portainer.EndpointID]*portainer.TunnelDetails{
				portainer.EndpointID(1): {
					Port: 53072,
				},
				portainer.EndpointID(2): {
					Port: 63072,
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			store := &testStore{}
			s := NewService(store, nil, nil)
			s.activeTunnels = tc.existingTunnels
			port := s.getUnusedPort()

			if port < 49152 || port > 65535 {
				t.Fatalf("Expected port to be inbetween 49152 and 65535 but got %d", port)
			}

			for _, tun := range tc.existingTunnels {
				if tun.Port == port {
					t.Fatalf("returned port %d already has an existing tunnel", port)
				}
			}

			conn, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if err == nil {
				// Ignore error
				_ = conn.Close()
				t.Fatalf("expected port %d to be unused", port)
			} else if !strings.Contains(err.Error(), "connection refused") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCloseRevokesTheTunnelCredentials(t *testing.T) {
	t.Parallel()

	_, store := datastore.MustNewTestStore(t, false, true)
	fileService, err := filesystem.NewService(t.TempDir(), "")
	require.NoError(t, err)

	s := NewService(store, t.Context(), fileService)
	serverPort := freePort(t)
	require.NoError(t, s.StartTunnelServer("127.0.0.1", strconv.Itoa(serverPort), nil))

	endpoint := newEdgeEndpoint(1)

	require.NoError(t, s.Open(endpoint))
	closed := s.Config(endpoint.ID)
	s.close(endpoint.ID)

	require.NoError(t, s.Open(endpoint))
	open := s.Config(endpoint.ID)

	require.True(t, chiselConnects(t, s, serverPort, endpoint, open), "the open tunnel's credentials must work")
	require.False(t, chiselConnects(t, s, serverPort, endpoint, closed), "the closed tunnel's credentials must not")
}

func freePort(t *testing.T) int {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	return ln.Addr().(*net.TCPAddr).Port
}

// chiselConnects reports whether an agent with the tunnel's credentials gets
// its reverse port opened by the Chisel server.
func chiselConnects(t *testing.T, s *Service, serverPort int, endpoint *portainer.Endpoint, tun portainer.TunnelDetails) bool {
	t.Helper()

	encrypted, err := base64.RawStdEncoding.DecodeString(tun.Credentials)
	require.NoError(t, err)
	credentials, err := libcrypto.Decrypt(encrypted, []byte(endpoint.EdgeID))
	require.NoError(t, err)

	// A MaxRetryCount of 0 makes the client give up after one failed attempt.
	client, err := chclient.NewClient(&chclient.Config{
		Server:      fmt.Sprintf("http://127.0.0.1:%d", serverPort),
		Auth:        string(credentials),
		Fingerprint: s.serverFingerprint,
		Remotes:     []string{fmt.Sprintf("R:0.0.0.0:%d:127.0.0.1:1", tun.Port)},
	})
	require.NoError(t, err)
	require.NoError(t, client.Start(t.Context()))
	defer func() { _ = client.Close() }()

	gaveUp := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(gaveUp)
	}()

	tunnelAddr := fmt.Sprintf("127.0.0.1:%d", tun.Port)

	for {
		select {
		case <-gaveUp:
			return false
		case <-time.After(10 * time.Millisecond):
		}

		if conn, err := net.Dial("tcp", tunnelAddr); err == nil {
			_ = conn.Close()

			return true
		}
	}
}
