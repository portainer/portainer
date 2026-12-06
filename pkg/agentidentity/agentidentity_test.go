package agentidentity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/portainer/portainer/pkg/agentsign"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type keySigner struct {
	key *ecdsa.PrivateKey
}

func (s keySigner) SignRequest(r *http.Request, body []byte, reason agentsign.Reason) error {
	return agentsign.Sign(r, body, reason, s.key, time.Now())
}

func newKeySigner(t *testing.T) keySigner {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	return keySigner{key: key}
}

func TestUser_RejectsAnEmptyToken(t *testing.T) {
	t.Parallel()

	_, err := User("")
	require.ErrorIs(t, err, ErrEmptyToken)
}

func TestSet_PrivilegedSignsTheReasonAndClearsTheToken(t *testing.T) {
	t.Parallel()

	signer := newKeySigner(t)
	body := []byte(`{"kind":"Pod"}`)

	r := httptest.NewRequest(http.MethodPost, "/kubernetes/api/v1/pods?dryRun=All", nil)
	r.Header.Set(tokenHeader, "caller-supplied-token")

	require.NoError(t, Set(r, body, Privileged(agentsign.ReasonAdmin), signer))

	assert.Empty(t, r.Header.Values(tokenHeader))

	reason, err := agentsign.Verify(r, body, &signer.key.PublicKey)
	require.NoError(t, err)
	assert.Equal(t, agentsign.ReasonAdmin, reason)
}

func TestSet_UserSetsTheTokenAndClearsTheReason(t *testing.T) {
	t.Parallel()

	user, err := User("user-token")
	require.NoError(t, err)

	r := httptest.NewRequest(http.MethodGet, "/kubernetes/api/v1/pods", nil)
	r.Header.Set(agentsign.ReasonHeader, string(agentsign.ReasonAdmin))

	require.NoError(t, Set(r, nil, user, newKeySigner(t)))

	assert.Equal(t, "user-token", r.Header.Get(tokenHeader))
	assert.Empty(t, r.Header.Values(agentsign.ReasonHeader))
}

func TestSet_RejectsTheZeroIdentity(t *testing.T) {
	t.Parallel()

	r := httptest.NewRequest(http.MethodGet, "/kubernetes/api/v1/pods", nil)

	require.Error(t, Set(r, nil, Identity{}, newKeySigner(t)))
	assert.Empty(t, r.Header.Values(tokenHeader))
	assert.Empty(t, r.Header.Values(agentsign.ReasonHeader))
}

// A privileged request is signed over the body the agent receives, and the
// body still reaches the agent.
func TestTransport_SignsThePrivilegedBodyItSends(t *testing.T) {
	t.Parallel()

	signer := newKeySigner(t)
	const body = "namespace manifest"

	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, body, string(received))

		reason, err := agentsign.Verify(r, received, &signer.key.PublicKey)
		assert.NoError(t, err)
		assert.Equal(t, agentsign.ReasonPortainer, reason)
	}))
	defer agent.Close()

	client := &http.Client{Transport: NewTransport(Privileged(agentsign.ReasonPortainer), signer, http.DefaultTransport)}

	for name, newBody := range map[string]func() io.Reader{
		"with GetBody":    func() io.Reader { return strings.NewReader(body) },
		"without GetBody": func() io.Reader { return io.NopCloser(strings.NewReader(body)) },
	} {
		t.Run(name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, agent.URL+"/kubernetes/api/v1/namespaces?fieldManager=a%2Fb", newBody())
			require.NoError(t, err)

			resp, err := client.Do(request)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
		})
	}
}

func TestStripPrivilegedReason_RemovesTheClientsReason(t *testing.T) {
	t.Parallel()

	var forwarded http.Header
	handler := StripPrivilegedReason(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		forwarded = r.Header.Clone()
	}))

	r := httptest.NewRequest(http.MethodGet, "/api/endpoints/1/kubernetes/api/v1/pods", nil)
	r.Header.Set(agentsign.ReasonHeader, string(agentsign.ReasonAdmin))
	r.Header.Set("X-Other", "kept")

	handler.ServeHTTP(httptest.NewRecorder(), r)

	assert.Empty(t, forwarded.Values(agentsign.ReasonHeader))
	assert.Equal(t, "kept", forwarded.Get("X-Other"))
}
