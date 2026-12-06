package agentsign

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	deployBody  = `{"namespace":"default","stackName":"web"}`
	shellTarget = "/websocket/pod?namespace=portainer&podName=portainer-pod-kubectl-shell-a"
)

func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	return key
}

func signedRequest(t *testing.T, key *ecdsa.PrivateKey, at time.Time) *http.Request {
	t.Helper()

	r := httptest.NewRequest(http.MethodPost, "/kubernetes/stack", strings.NewReader(deployBody))
	require.NoError(t, Sign(r, []byte(deployBody), ReasonAdmin, key, at))

	return r
}

func TestParseReason(t *testing.T) {
	t.Parallel()

	for _, reason := range []Reason{ReasonPortainer, ReasonAdmin, ReasonKubectlShell, ReasonNodeShell} {
		parsed, err := ParseReason(string(reason))
		require.NoError(t, err)
		assert.Equal(t, reason, parsed)
	}

	for _, s := range []string{"", "Admin", "root", "admin "} {
		_, err := ParseReason(s)
		assert.ErrorIs(t, err, ErrUnknownReason, "reason %q", s)
	}
}

func TestSign_RefusesUnknownReason(t *testing.T) {
	t.Parallel()

	r := httptest.NewRequest(http.MethodGet, shellTarget, nil)

	require.ErrorIs(t, Sign(r, nil, "root", newKey(t), time.Now()), ErrUnknownReason)
	assert.Empty(t, r.Header.Get(SignatureHeader))
	assert.Empty(t, r.Header.Get(ReasonHeader))
}

// The agent's node may keep the wrong time, so a signature made at any time
// verifies: the age of a signature is not checked against any clock.
func TestVerify_AcceptsAnySigningTime(t *testing.T) {
	t.Parallel()

	key := newKey(t)
	now := time.Now()
	const month = 30 * 24 * time.Hour

	for _, signedAt := range []time.Time{now, now.Add(-month), now.Add(month), time.Unix(0, 0)} {
		r := signedRequest(t, key, signedAt)

		reason, err := Verify(r, []byte(deployBody), &key.PublicKey)
		require.NoError(t, err, "signed at %s", signedAt)
		assert.Equal(t, ReasonAdmin, reason)
	}
}

func TestVerify_ReturnsTheSignedReason(t *testing.T) {
	t.Parallel()

	key := newKey(t)
	now := time.Now()

	for _, signed := range []Reason{ReasonPortainer, ReasonAdmin, ReasonKubectlShell, ReasonNodeShell} {
		r := httptest.NewRequest(http.MethodGet, shellTarget, nil)
		require.NoError(t, Sign(r, nil, signed, key, now))

		reason, err := Verify(r, nil, &key.PublicKey)
		require.NoError(t, err)
		assert.Equal(t, signed, reason)
	}
}

func TestVerify_Refuses(t *testing.T) {
	t.Parallel()

	key := newKey(t)
	now := time.Now()

	tests := []struct {
		name   string
		change func(r *http.Request) (body []byte, verifyKey *ecdsa.PublicKey)
	}{
		{"no signature", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Del(SignatureHeader)
			return []byte(deployBody), &key.PublicKey
		}},
		{"no timestamp", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Del(TimestampHeader)
			return []byte(deployBody), &key.PublicKey
		}},
		{"no reason", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Del(ReasonHeader)
			return []byte(deployBody), &key.PublicKey
		}},
		{"unknown reason", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Set(ReasonHeader, "root")
			return []byte(deployBody), &key.PublicKey
		}},
		{"another known reason", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Set(ReasonHeader, string(ReasonPortainer))
			return []byte(deployBody), &key.PublicKey
		}},
		{"malformed signature", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Set(SignatureHeader, "not base64!")
			return []byte(deployBody), &key.PublicKey
		}},
		{"different body", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			return []byte(`{"namespace":"kube-system","stackName":"web"}`), &key.PublicKey
		}},
		{"different path", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.URL.Path = "/kubernetes/api/v1/namespaces"
			return []byte(deployBody), &key.PublicKey
		}},
		{"query added", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.URL.RawQuery = "force=true"
			return []byte(deployBody), &key.PublicKey
		}},
		{"different method", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Method = http.MethodPut
			return []byte(deployBody), &key.PublicKey
		}},
		{"timestamp changed after signing", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			r.Header.Set(TimestampHeader, strconv.FormatInt(now.Unix()-1, 10))
			return []byte(deployBody), &key.PublicKey
		}},
		{"another key", func(r *http.Request) ([]byte, *ecdsa.PublicKey) {
			return []byte(deployBody), &newKey(t).PublicKey
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := signedRequest(t, key, now)
			body, verifyKey := tt.change(r)

			reason, err := Verify(r, body, verifyKey)
			require.ErrorIs(t, err, ErrInvalid)
			assert.Empty(t, reason)
		})
	}
}

func TestVerify_RefusesARetargetedShell(t *testing.T) {
	t.Parallel()

	key := newKey(t)
	now := time.Now()

	r := httptest.NewRequest(http.MethodGet, shellTarget, nil)
	require.NoError(t, Sign(r, nil, ReasonKubectlShell, key, now))

	r.URL.RawQuery = "namespace=kube-system&podName=etcd-control-plane"

	_, err := Verify(r, nil, &key.PublicKey)
	assert.ErrorIs(t, err, ErrInvalid)
}

const benchBodyBytes = 64 << 10

func BenchmarkSign(b *testing.B) {
	key := newKey(b)
	body := bytes.Repeat([]byte("a"), benchBodyBytes)
	r := httptest.NewRequest(http.MethodPost, "/kubernetes/api/v1/namespaces", nil)

	for b.Loop() {
		if err := Sign(r, body, ReasonPortainer, key, time.Now()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVerify(b *testing.B) {
	key := newKey(b)
	body := bytes.Repeat([]byte("a"), benchBodyBytes)
	r := httptest.NewRequest(http.MethodPost, "/kubernetes/api/v1/namespaces", nil)
	now := time.Now()
	if err := Sign(r, body, ReasonPortainer, key, now); err != nil {
		b.Fatal(err)
	}

	for b.Loop() {
		if _, err := Verify(r, body, &key.PublicKey); err != nil {
			b.Fatal(err)
		}
	}
}
