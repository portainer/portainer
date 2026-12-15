package kubernetes

import (
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TLS certificate can be generated using:
// openssl req -x509 -out localhost.crt -keyout localhost.key -newkey rsa:2048 -nodes -sha25 -subj '/CN=localhost' -extensions EXT -config <( \
// printf "[dn]\nCN=localhost\n[req]\ndistinguished_name = dn\n[EXT]\nsubjectAltName=DNS:localhost\nkeyUsage=digitalSignature\nextendedKeyUsage=serverAuth")
const certData = `-----BEGIN CERTIFICATE-----
MIIC5TCCAc2gAwIBAgIJAJ+poiEBdsplMA0GCSqGSIb3DQEBCwUAMBQxEjAQBgNV
BAMMCWxvY2FsaG9zdDAeFw0yMTA4MDQwNDM0MTZaFw0yMTA5MDMwNDM0MTZaMBQx
EjAQBgNVBAMMCWxvY2FsaG9zdDCCASIwDQYJKoZIhvcNAQEBBQADggEPADCCAQoC
ggEBAKQ0HStP34FY/lSDIfMG9MV/lKNUkiLZcMXepbyhPit4ND/w9kOA4WTJ+oP0
B2IYklRvLkneZOfQiPweGAPwZl3CjwII6gL6NCkhcXXAJ4JQ9duL5Q6pL//95Ocv
X+qMTssyS1DcH88F6v+gifACLpvG86G9V0DeSGS2fqqfOJngrOCgum1DsWi3Xsew
B3A7GkPRjYmckU3t4iHgcMb+6lGQAxtnllSM9DpqGnjXRs4mnQHKgufaeW5nvHXi
oa5l0aHIhN6MQS99QwKwfml7UtWAYhSJksMrrTovB6rThYpp2ID/iU9MGfkpxubT
oA6scv8alFa8Bo+NEKo255dxsScCAwEAAaM6MDgwFAYDVR0RBA0wC4IJbG9jYWxo
b3N0MAsGA1UdDwQEAwIHgDATBgNVHSUEDDAKBggrBgEFBQcDATANBgkqhkiG9w0B
AQsFAAOCAQEALFBHW/r79KOj5bhoDtHs8h/ESAlD5DJI/kzc1RajA8AuWPsaagG/
S0Bqiq2ApMA6Tr3t9An8peaLCaUapWw59kyQcwwPXm9vxhEEfoBRtk8po8XblsUS
Q5Ku07ycSg5NBGEW2rCLsvjQFuQiAt8sW4jGCCN+ph/GQF9XC8ir+ssiqiMEkbm/
JaK7sTi5kZ/GsSK8bJ+9N/ztoFr89YYEWjjOuIS3HNMdBcuQXIel7siEFdNjbzMo
iuViiuhTPJkxKOzCmv52cxf15B0/+cgcImoX4zc9Z0NxKthBmIe00ojexE0ZBOFi
4PxB7Ou6y/c9OvJb7gJv3z08+xuhOaFXwQ==
-----END CERTIFICATE-----
`

// string within the `-----BEGIN CERTIFICATE-----` and `-----END CERTIFICATE-----` without linebreaks
const certDataString = "MIIC5TCCAc2gAwIBAgIJAJ+poiEBdsplMA0GCSqGSIb3DQEBCwUAMBQxEjAQBgNVBAMMCWxvY2FsaG9zdDAeFw0yMTA4MDQwNDM0MTZaFw0yMTA5MDMwNDM0MTZaMBQxEjAQBgNVBAMMCWxvY2FsaG9zdDCCASIwDQYJKoZIhvcNAQEBBQADggEPADCCAQoCggEBAKQ0HStP34FY/lSDIfMG9MV/lKNUkiLZcMXepbyhPit4ND/w9kOA4WTJ+oP0B2IYklRvLkneZOfQiPweGAPwZl3CjwII6gL6NCkhcXXAJ4JQ9duL5Q6pL//95OcvX+qMTssyS1DcH88F6v+gifACLpvG86G9V0DeSGS2fqqfOJngrOCgum1DsWi3XsewB3A7GkPRjYmckU3t4iHgcMb+6lGQAxtnllSM9DpqGnjXRs4mnQHKgufaeW5nvHXioa5l0aHIhN6MQS99QwKwfml7UtWAYhSJksMrrTovB6rThYpp2ID/iU9MGfkpxubToA6scv8alFa8Bo+NEKo255dxsScCAwEAAaM6MDgwFAYDVR0RBA0wC4IJbG9jYWxob3N0MAsGA1UdDwQEAwIHgDATBgNVHSUEDDAKBggrBgEFBQcDATANBgkqhkiG9w0BAQsFAAOCAQEALFBHW/r79KOj5bhoDtHs8h/ESAlD5DJI/kzc1RajA8AuWPsaagG/S0Bqiq2ApMA6Tr3t9An8peaLCaUapWw59kyQcwwPXm9vxhEEfoBRtk8po8XblsUSQ5Ku07ycSg5NBGEW2rCLsvjQFuQiAt8sW4jGCCN+ph/GQF9XC8ir+ssiqiMEkbm/JaK7sTi5kZ/GsSK8bJ+9N/ztoFr89YYEWjjOuIS3HNMdBcuQXIel7siEFdNjbzMoiuViiuhTPJkxKOzCmv52cxf15B0/+cgcImoX4zc9Z0NxKthBmIe00ojexE0ZBOFi4PxB7Ou6y/c9OvJb7gJv3z08+xuhOaFXwQ=="

func createTempFile(filename, content string, t *testing.T) string {
	tempPath := t.TempDir()
	filePath := fmt.Sprintf("%s/%s", tempPath, filename)

	err := os.WriteFile(filePath, []byte(content), 0644)
	require.NoError(t, err)

	return filePath
}

func Test_readCertificate(t *testing.T) {
	t.Parallel()
	is := assert.New(t)

	t.Run("readCertificate fails on tls cert not provided", func(t *testing.T) {
		_, err := readCertificate("")
		is.ErrorIs(err, errTLSCertNotProvided, "readCertificate should fail with %w", errTLSCertNotProvided)
	})

	t.Run("readCertificate fails on tls cert provided but missing file", func(t *testing.T) {
		_, err := readCertificate("/tmp/non-existent.crt")
		is.ErrorIs(err, errTLSCertFileMissing, "readCertificate should fail with %w", errTLSCertFileMissing)
	})

	t.Run("readCertificate fails on tls cert provided but invalid file data", func(t *testing.T) {
		filePath := createTempFile("invalid-cert.crt", "hello\ngo\n", t)
		_, err := readCertificate(filePath)
		is.ErrorIs(err, errTLSCertIncorrectType, "readCertificate should fail with %w", errTLSCertIncorrectType)
	})

	t.Run("readCertificate succeeds on valid tls cert provided", func(t *testing.T) {
		filePath := createTempFile("valid-cert.crt", certData, t)

		certificate, err := readCertificate(filePath)
		require.NoError(t, err, "readCertificate succeed with valid cert; err=%w", errTLSCertIncorrectType)

		is.Equal(certDataString, base64.StdEncoding.EncodeToString(certificate.Raw), "returned certificate should encode to %s", certDataString)
	})
}

func TestKubeClusterAccessService_IsSecure(t *testing.T) {
	t.Parallel()
	is := assert.New(t)

	t.Run("IsSecure should be false", func(t *testing.T) {
		kcs := NewKubeClusterAccessService("", "", "")
		is.False(kcs.IsSecure(), "should be false if TLS cert not provided")
	})

	t.Run("IsSecure should be false", func(t *testing.T) {
		filePath := createTempFile("valid-cert.crt", certData, t)

		kcs := NewKubeClusterAccessService("", "", filePath)
		is.True(kcs.IsSecure(), "should be true if valid TLS cert (path and content) provided")
	})
}

func TestKubeClusterAccessService_GetKubeConfigInternal(t *testing.T) {
	t.Parallel()
	is := assert.New(t)

	t.Run("GetClusterDetails contains host address", func(t *testing.T) {
		kcs := NewKubeClusterAccessService("/", "", "")
		clusterAccessDetails := kcs.GetClusterDetails("mysite.com", 1, true)
		is.Contains(clusterAccessDetails.ClusterServerURL, "https://mysite.com", "should contain host address")
	})

	t.Run("GetClusterDetails contains environment proxy url", func(t *testing.T) {
		kcs := NewKubeClusterAccessService("/", "", "")
		clusterAccessDetails := kcs.GetClusterDetails("mysite.com", 100, true)
		is.Contains(clusterAccessDetails.ClusterServerURL, "api/endpoints/100/kubernetes", "should contain environment proxy url")
	})

	t.Run("GetClusterDetails returns insecure cluster access config", func(t *testing.T) {
		kcs := NewKubeClusterAccessService("/", ":9443", "")
		clusterAccessDetails := kcs.GetClusterDetails("mysite.com", 1, true)

		wantClusterAccessDetails := kubernetesClusterAccessData{
			ClusterServerURL:         "https://mysite.com/api/endpoints/1/kubernetes",
			CertificateAuthorityFile: "",
			CertificateAuthorityData: "",
		}

		is.Equal(wantClusterAccessDetails, clusterAccessDetails)
	})

	t.Run("GetClusterDetails returns secure cluster access config", func(t *testing.T) {
		filePath := createTempFile("valid-cert.crt", certData, t)

		kcs := NewKubeClusterAccessService("/", "", filePath)
		clusterAccessDetails := kcs.GetClusterDetails("localhost", 1, true)

		wantClusterAccessDetails := kubernetesClusterAccessData{
			ClusterServerURL:         "https://localhost/api/endpoints/1/kubernetes",
			CertificateAuthorityFile: filePath,
			CertificateAuthorityData: certDataString,
			TLSServerName:            "localhost",
		}

		is.Equal(wantClusterAccessDetails, clusterAccessDetails)
	})
}

func TestKubeClusterAccessService_GetClusterDetails_internalURLFollowsHTTPSBindAddress(t *testing.T) {
	t.Parallel()

	for bindAddr, want := range map[string]string{
		":9443":          "https://localhost:9443/api/endpoints/1/kubernetes",
		"0.0.0.0:9443":   "https://localhost:9443/api/endpoints/1/kubernetes",
		"[::]:9443":      "https://localhost:9443/api/endpoints/1/kubernetes",
		"127.0.0.1:9443": "https://127.0.0.1:9443/api/endpoints/1/kubernetes",
		"10.0.0.5:8443":  "https://10.0.0.5:8443/api/endpoints/1/kubernetes",
		"":               "https://localhost/api/endpoints/1/kubernetes",
	} {
		kcs := NewKubeClusterAccessService("", bindAddr, "")
		assert.Equal(t, want, kcs.GetClusterDetails("localhost", 1, true).ClusterServerURL, "bind address %q", bindAddr)
	}
}

func Test_tlsServerName(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		certificate *x509.Certificate
		want        string
	}{
		{name: "self-signed names localhost", certificate: &x509.Certificate{DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4zero}}, want: "localhost"},
		{name: "custom DNS name", certificate: &x509.Certificate{DNSNames: []string{"portainer.example.com"}}, want: "portainer.example.com"},
		{name: "wildcard", certificate: &x509.Certificate{DNSNames: []string{"*.portainer.io", "portainer.io"}}, want: "portainer.portainer.io"},
		{name: "IP only", certificate: &x509.Certificate{IPAddresses: []net.IP{net.ParseIP("192.168.100.101")}}, want: "192.168.100.101"},
		{name: "no usable name", certificate: &x509.Certificate{}, want: ""},
	} {
		assert.Equal(t, tc.want, tlsServerName(tc.certificate), tc.name)
	}
}
