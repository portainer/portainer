package crypto

import (
	"bytes"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
)

func TestCreateSignature(t *testing.T) {
	t.Parallel()
	var s = NewECDSAService("secret")

	privKey, pubKey, err := s.GenerateKeyPair()
	require.NoError(t, err)
	require.NotEmpty(t, privKey)
	require.NotEmpty(t, pubKey)

	m := "test message"
	r, err := s.CreateSignature(m)
	require.NoError(t, err)
	require.NotEqual(t, r, m)
	require.NotEmpty(t, r)
}

func TestNewAgentSignatureService_WarnsWithoutSecret(t *testing.T) {
	tests := []struct {
		name     string
		secret   string
		fipsMode bool
		wantWarn bool
	}{
		{
			name:     "with a secret nothing is logged",
			secret:   "secret",
			wantWarn: false,
		},
		{
			name:     "without a secret a warning is logged",
			secret:   "",
			wantWarn: true,
		},
		{
			name:     "without a secret in FIPS mode nothing is logged",
			secret:   "",
			fipsMode: true,
			wantWarn: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := &bytes.Buffer{}
			previous := log.Logger
			log.Logger = zerolog.New(logs)
			t.Cleanup(func() { log.Logger = previous })

			newAgentSignatureService(tc.secret, tc.fipsMode)

			if !tc.wantWarn {
				require.Empty(t, logs.String())

				return
			}

			require.Contains(t, logs.String(), `"level":"warn"`)
			require.Contains(t, logs.String(), "AGENT_SECRET is not set")
		})
	}
}
