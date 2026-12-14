package file_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/portainer/portainer/api/http/handler/file"
	"github.com/portainer/portainer/api/http/security"
	"github.com/stretchr/testify/require"
)

func TestNormalServe(t *testing.T) {
	t.Parallel()
	handler := file.NewHandler("", false, func() bool { return false })
	require.NotNil(t, handler)

	request := func(path string) (*http.Request, *httptest.ResponseRecorder) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		handler.ServeHTTP(rr, req)
		return req, rr
	}

	_, rr := request("/timeout.html")
	require.Equal(t, http.StatusTemporaryRedirect, rr.Result().StatusCode)
	loc, err := rr.Result().Location()
	require.NoError(t, err)
	require.NotNil(t, loc)
	require.Equal(t, "/", loc.Path)

	_, rr = request("/")
	require.Equal(t, http.StatusOK, rr.Result().StatusCode)
}

func TestPermissionsPolicyHeader(t *testing.T) {
	t.Parallel()
	handler := file.NewHandler("", false, func() bool { return false })
	require.NotNil(t, handler)

	test := func(path string, exist bool) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		handler.ServeHTTP(rr, req)

		require.Equal(t, exist, rr.Result().Header.Get("Permissions-Policy") != "")
	}

	test("/", true)
	test("/index.html", true)
	test("/index.html?v=1", true)
	test("/api", false)
	test("/an/image.png", false)
}

func TestContentSecurityPolicyHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		csp  bool
		want string
	}{
		{"enabled", true, security.ContentSecurityPolicy},
		{"disabled", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := file.NewHandler("", tt.csp, func() bool { return false })

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))

			require.Equal(t, tt.want, rr.Result().Header.Get("Content-Security-Policy"))
		})
	}
}

func TestRedirectInstanceDisabled(t *testing.T) {
	t.Parallel()
	handler := file.NewHandler("", false, func() bool { return true })
	require.NotNil(t, handler)

	test := func(path string) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		handler.ServeHTTP(rr, req)

		require.Equal(t, http.StatusTemporaryRedirect, rr.Result().StatusCode)
		loc, err := rr.Result().Location()
		require.NoError(t, err)
		require.NotNil(t, loc)
		require.Equal(t, "/timeout.html", loc.Path)
	}

	test("/")
	test("/index.html")
	test("/?v=1")
	test("/index.html?v=1")
}
