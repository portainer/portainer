package libcrypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"
	"time"

	"github.com/portainer/portainer/api/filesystem"

	"github.com/stretchr/testify/require"
)

func TestGenerateCertsForHost(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	certPath := filesystem.JoinPaths(dir, "cert.pem")
	keyPath := filesystem.JoinPaths(dir, "key.pem")

	err := GenerateCertsForHost("localhost", "127.0.0.1", certPath, keyPath, time.Now().AddDate(1, 0, 0))
	require.NoError(t, err)

	certPEM, err := os.ReadFile(certPath)
	require.NoError(t, err)

	keyPEM, err := os.ReadFile(keyPath)
	require.NoError(t, err)

	_, err = tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)

	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)

	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	require.Equal(t, x509.KeyUsageDigitalSignature, cert.KeyUsage)

	pubKey, ok := cert.PublicKey.(*ecdsa.PublicKey)
	require.True(t, ok)
	require.Equal(t, elliptic.P384(), pubKey.Curve)
}
