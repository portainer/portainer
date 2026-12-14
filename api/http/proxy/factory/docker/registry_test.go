package docker

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"

	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/require"
)

func TestImageMatchesRegistryURL(t *testing.T) {
	t.Parallel()

	f := func(image, registryURL string, expected bool) {
		t.Helper()

		require.Equal(t, expected, ImageMatchesRegistryURL(image, registryURL), "image %q, registry %q", image, registryURL)
	}

	// Docker Hub short name normalizes to docker.io
	f("nginx", "docker.io", true)
	f("user/nginx:latest", "docker.io", true)
	f("index.docker.io/user/nginx", "docker.io", true)

	// Custom registry with port and feed path
	f("registry.example.com:5000/feed/app:1.0", "registry.example.com:5000/feed", true)
	f("REGISTRY.example.com/app", "registry.example.com", true)
	f("registry.example.com:5000/feed/team/app", "registry.example.com:5000/feed", true)

	// Registry URL stored with a scheme or a trailing slash
	f("registry.example.com/app", "https://registry.example.com", true)
	f("registry.example.com/app", "http://registry.example.com", true)
	f("registry.example.com/app", "registry.example.com/", true)
	f("registry.example.com/feed/app", "https://registry.example.com/feed/", true)

	// Image outside the registry path
	f("registry.example.com:5000/other/app", "registry.example.com:5000/feed", false)
	f("registry.example.com:5000/feedx/app", "registry.example.com:5000/feed", false)
	f("registry.example.com/app", "https://registry.example.com/feed", false)

	// Image on a different host than the registry
	f("attacker.example/x", "registry.example.com", false)
	f("attacker.example/registry.example.com/x", "registry.example.com", false)
	f("registry.example.com.attacker.example/x", "registry.example.com", false)
	f("registry.example.com:5001/x", "registry.example.com:5000", false)
	f("nginx", "registry.example.com", false)

	// Missing or invalid image
	f("", "registry.example.com", false)
	f("Invalid//Image", "registry.example.com", false)
}

func TestServiceSpecImage(t *testing.T) {
	t.Parallel()

	body := `{"Name":"web","TaskTemplate":{"ContainerSpec":{"Image":"registry.example.com/app:1.0"}}}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/create", strings.NewReader(body))

	image, err := ServiceSpecImage(req)
	require.NoError(t, err)
	require.Equal(t, "registry.example.com/app:1.0", image)

	// The body is restored for the request forwarded to Docker
	restored, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, body, string(restored))
}

func TestTransport_registryCredentialsFollowTheImage(t *testing.T) {
	t.Parallel()

	admin := portainer.User{ID: 1, Username: "admin", Role: portainer.AdministratorRole}
	std := portainer.User{ID: 2, Username: "std", Role: portainer.StandardUserRole}

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		if err := tx.User().Create(&admin); err != nil {
			return err
		}

		if err := tx.User().Create(&std); err != nil {
			return err
		}

		if err := tx.Endpoint().Create(&portainer.Endpoint{
			ID:                 1,
			Name:               "env",
			UserAccessPolicies: portainer.UserAccessPolicies{std.ID: portainer.AccessPolicy{}},
		}); err != nil {
			return err
		}

		if err := tx.Registry().Create(&portainer.Registry{
			ID:             1,
			Type:           portainer.CustomRegistry,
			URL:            "https://registry.example.com/feed",
			Authentication: true,
			Username:       "registry-user",
			Password:       "registry-password",
			RegistryAccesses: portainer.RegistryAccesses{
				1: {UserAccessPolicies: portainer.UserAccessPolicies{std.ID: portainer.AccessPolicy{}}},
			},
		}); err != nil {
			return err
		}

		return tx.ResourceControl().Create(authorization.NewPrivateResourceControl("svc", portainer.ServiceResourceControl, std.ID))
	})
	require.NoError(t, err)

	received := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Get("X-Registry-Auth")

		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	transport := &Transport{
		endpoint:      &portainer.Endpoint{ID: 1, URL: srv.URL},
		dataStore:     ds,
		HTTPTransport: &http.Transport{},
	}

	registryAuth := base64.StdEncoding.EncodeToString([]byte(`{"registryId":1}`))

	f := func(user portainer.User, path, image string, credentialsSent bool) {
		t.Helper()

		var body io.Reader = http.NoBody
		if strings.HasPrefix(path, "/services/") {
			body = strings.NewReader(`{"TaskTemplate":{"ContainerSpec":{"Image":"` + image + `"}}}`)
		}

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1.51"+path, body)
		req.Header.Set("X-Registry-Auth", registryAuth)
		req = req.WithContext(security.StoreTokenData(req, &portainer.TokenData{ID: user.ID, Username: user.Username, Role: user.Role}))

		resp, err := transport.ProxyDockerRequest(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		err = resp.Body.Close()
		require.NoError(t, err)

		decoded, err := base64.URLEncoding.DecodeString(<-received)
		require.NoError(t, err)

		var header registryAuthenticationHeader
		err = json.Unmarshal(decoded, &header)
		require.NoError(t, err)

		if !credentialsSent {
			require.Empty(t, header.Username, "%s %s", path, image)
			require.Empty(t, header.Password, "%s %s", path, image)

			return
		}

		require.Equal(t, "registry-user", header.Username, "%s %s", path, image)
		require.Equal(t, "registry-password", header.Password, "%s %s", path, image)
		require.Equal(t, "https://registry.example.com/feed", header.Serveraddress)
	}

	// Pulling an image of the registry feed sends its credentials
	f(admin, "/images/create?fromImage=registry.example.com/feed/app&tag=1.0", "", true)
	f(std, "/images/create?fromImage=registry.example.com/feed/app&tag=1.0", "", true)

	// Pulling an image from another host or outside the feed sends no credentials
	f(admin, "/images/create?fromImage=attacker.example/app", "", false)
	f(std, "/images/create?fromImage=registry.example.com/other/app", "", false)

	// Pushing follows the image named in the path
	f(admin, "/images/registry.example.com/feed/app/push?tag=1.0", "", true)
	f(admin, "/images/attacker.example/app/push?tag=1.0", "", false)

	// Creating a service follows the image of its spec
	f(admin, "/services/create", "registry.example.com/feed/app:1.0", true)
	f(admin, "/services/create", "attacker.example/app:1.0", false)
	f(std, "/services/create", "registry.example.com/feed/app:1.0", true)
	f(std, "/services/create", "attacker.example/app:1.0", false)

	// Updating a service follows the image of its spec
	f(admin, "/services/svc/update", "registry.example.com/feed/app:1.0", true)
	f(admin, "/services/svc/update", "attacker.example/app:1.0", false)
	f(std, "/services/svc/update", "registry.example.com/feed/app:1.0", true)
	f(std, "/services/svc/update", "attacker.example/app:1.0", false)
}
