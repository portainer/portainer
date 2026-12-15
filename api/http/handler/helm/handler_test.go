package helm

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/filesystem"
	"github.com/portainer/portainer/api/http/middlewares"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/kubernetes"
	"github.com/portainer/portainer/pkg/fips"
	"github.com/portainer/portainer/pkg/libcrypto"
	"github.com/portainer/portainer/pkg/libhelm/options"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func Test_getHelmClusterAccess_callsPortainerOnLocalhost(t *testing.T) {
	fips.InitFIPS(false)

	certPath := filesystem.JoinPaths(t.TempDir(), "cert.pem")
	require.NoError(t, libcrypto.GenerateCertsForHost("localhost", "0.0.0.0", certPath, filesystem.JoinPaths(t.TempDir(), "key.pem"), time.Now().Add(time.Hour)))

	for _, tc := range []struct {
		name              string
		certPath          string
		wantCAFile        string
		wantTLSServerName string
	}{
		{name: "certificate is verified against a name it covers", certPath: certPath, wantCAFile: certPath, wantTLSServerName: "localhost"},
		{name: "unreadable certificate skips verification", certPath: "/data/certs/missing.pem", wantCAFile: "", wantTLSServerName: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHelmHandler(t)
			h.kubeClusterAccessService = kubernetes.NewKubeClusterAccessService("", ":9443", tc.certPath)

			var access *options.KubernetesClusterAccess
			var httpErr *httperror.HandlerError
			getAccess := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				access, httpErr = h.getHelmClusterAccess(r)
			})

			req := httptest.NewRequest(http.MethodGet, "https://192.168.100.101/1", nil)
			req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: 1, Username: "admin", Role: portainer.AdministratorRole}))

			require.NoError(t, h.dataStore.ViewTx(func(tx dataservices.DataStoreTx) error {
				router := mux.NewRouter()
				router.Handle("/{id}", middlewares.WithEndpoint(tx.Endpoint(), "id")(getAccess))
				router.ServeHTTP(httptest.NewRecorder(), req)

				return nil
			}))

			require.Nil(t, httpErr)
			require.NotNil(t, access)
			require.Equal(t, "https://localhost:9443/api/endpoints/1/kubernetes", access.ClusterServerURL)
			require.Equal(t, tc.wantCAFile, access.CertificateAuthorityFile)
			require.Equal(t, tc.wantTLSServerName, access.TLSServerName)
			require.True(t, access.BypassProxy, "the loopback must not go through HTTPS_PROXY")
		})
	}
}

func Test_helmCAFile(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tlsServerName string
		canSkipVerify bool
		want          string
	}{
		{name: "a usable name keeps the CA", tlsServerName: "localhost", canSkipVerify: true, want: "/certs/cert.pem"},
		{name: "no usable name drops the CA outside FIPS", tlsServerName: "", canSkipVerify: true, want: ""},
		{name: "no usable name keeps the CA in FIPS mode", tlsServerName: "", canSkipVerify: false, want: "/certs/cert.pem"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, helmCAFile("/certs/cert.pem", tc.tlsServerName, tc.canSkipVerify))
		})
	}
}
