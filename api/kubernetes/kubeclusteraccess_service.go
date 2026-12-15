package kubernetes

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	portainer "github.com/portainer/portainer/api"

	"github.com/pkg/errors"
	"github.com/rs/zerolog/log"
)

// KubeClusterAccessService represents a service that is responsible for centralizing kube cluster access data
type KubeClusterAccessService interface {
	IsSecure() bool
	GetClusterDetails(hostURL string, endpointId portainer.EndpointID, isInternal bool) kubernetesClusterAccessData
}

// KubernetesClusterAccess represents core details which can be used to generate KubeConfig file/data
type kubernetesClusterAccessData struct {
	ClusterServerURL         string `example:"https://mycompany.k8s.com"`
	CertificateAuthorityFile string `example:"/data/tls/localhost.crt"`
	CertificateAuthorityData string `example:"MIIC5TCCAc2gAwIBAgIJAJ+...+xuhOaFXwQ=="`
	TLSServerName            string `example:"portainer.mycompany.com"`
}

type kubeClusterAccessService struct {
	baseURL                  string
	httpsBindAddr            string
	certificateAuthorityFile string
	certificateAuthorityData string
	tlsServerName            string
}

// wildcardHostLabel fills the wildcard of a certificate name such as *.example.com to get a name it verifies for.
const wildcardHostLabel = "portainer"

var (
	errTLSCertNotProvided   = errors.New("tls cert path not provided")
	errTLSCertFileMissing   = errors.New("missing tls cert file")
	errTLSCertIncorrectType = errors.New("incorrect tls cert type")
	errTLSCertValidation    = errors.New("failed to parse tls certificate")
)

// NewKubeClusterAccessService creates a new instance of a KubeClusterAccessService
func NewKubeClusterAccessService(baseURL, httpsBindAddr, tlsCertPath string) KubeClusterAccessService {
	service := &kubeClusterAccessService{
		baseURL:                  baseURL,
		httpsBindAddr:            httpsBindAddr,
		certificateAuthorityFile: tlsCertPath,
	}

	certificate, err := readCertificate(tlsCertPath)
	if err != nil {
		log.Warn().Err(err).Str("tls_cert_path", tlsCertPath).Msg("Unable to read the TLS certificate. Generated kubeconfigs and Helm can't verify Portainer's certificate")

		return service
	}

	service.certificateAuthorityData = base64.StdEncoding.EncodeToString(certificate.Raw)
	service.tlsServerName = tlsServerName(certificate)
	if service.tlsServerName == "" {
		log.Warn().Str("tls_cert_path", tlsCertPath).Msg("The TLS certificate has no DNS or IP subject alternative name. Helm can't verify Portainer's certificate on localhost")
	}

	return service
}

// readCertificate reads and parses the first certificate in the PEM file at tlsCertPath
func readCertificate(tlsCertPath string) (*x509.Certificate, error) {
	if tlsCertPath == "" {
		return nil, errTLSCertNotProvided
	}

	data, err := os.ReadFile(tlsCertPath)
	if err != nil {
		return nil, errors.Wrap(errTLSCertFileMissing, err.Error())
	}

	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errTLSCertIncorrectType
	}

	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errors.Wrap(errTLSCertValidation, err.Error())
	}

	return certificate, nil
}

// tlsServerName returns a name the certificate verifies for, preferring localhost, or empty if it names nothing usable.
func tlsServerName(certificate *x509.Certificate) string {
	candidates := []string{"localhost"}
	for _, name := range certificate.DNSNames {
		if domain, isWildcard := strings.CutPrefix(name, "*."); isWildcard {
			name = wildcardHostLabel + "." + domain
		}

		candidates = append(candidates, name)
	}

	for _, ip := range certificate.IPAddresses {
		candidates = append(candidates, ip.String())
	}

	for _, name := range candidates {
		if certificate.VerifyHostname(name) == nil {
			return name
		}
	}

	return ""
}

// IsSecure specifies whether generated KubeConfig structs from the service will not have `insecure-skip-tls-verify: true`
// this is based on the fact that we can successfully extract `certificateAuthorityData` from
// certificate file at `tlsCertPath`. If we can successfully extract `certificateAuthorityData`,
// then this will be used as `certificate-authority-data` attribute in a generated KubeConfig.
func (service *kubeClusterAccessService) IsSecure() bool {
	return service.certificateAuthorityData != ""
}

// GetClusterDetails returns K8s cluster access details for the specified environment(endpoint).
// The struct can be used to:
// - generate a kubeconfig file
// - pass down params to binaries
// - isInternal is used to determine whether the kubeclient is accessed internally (for example using the kube client for backend calls) or externally (for example downloading the kubeconfig file)
func (service *kubeClusterAccessService) GetClusterDetails(hostURL string, endpointID portainer.EndpointID, isInternal bool) kubernetesClusterAccessData {
	if hostURL == "localhost" {
		hostURL = ListenAddress(service.httpsBindAddr)
	}

	baseURL := service.baseURL
	// When the kubeclient call is internal, the baseURL should not be used.
	if isInternal {
		baseURL = ""
	}

	log.Debug().
		Str("host_URL", hostURL).
		Str("HTTPS_bind_address", service.httpsBindAddr).
		Str("base_URL", baseURL).
		Bool("is_internal", isInternal).
		Msg("kubeconfig")

	clusterServerURL, err := url.JoinPath("https://", hostURL, baseURL, "/api/endpoints/", strconv.Itoa(int(endpointID)), "/kubernetes")
	if err != nil {
		log.Error().Err(err).Msg("Failed to create Kubeconfig cluster URL")
	}

	return kubernetesClusterAccessData{
		ClusterServerURL:         clusterServerURL,
		CertificateAuthorityFile: service.certificateAuthorityFile,
		CertificateAuthorityData: service.certificateAuthorityData,
		TLSServerName:            service.tlsServerName,
	}
}

// ListenAddress returns the address Portainer can reach its own HTTPS server on: localhost when bound to every interface.
func ListenAddress(httpsBindAddr string) string {
	host, port, err := net.SplitHostPort(httpsBindAddr)
	if err != nil {
		return "localhost" + httpsBindAddr
	}

	if host == "" || net.ParseIP(host).IsUnspecified() {
		host = "localhost"
	}

	return net.JoinHostPort(host, port)
}
