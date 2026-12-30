package stacksecrets

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/stacksecrets"
	"github.com/stretchr/testify/require"
)

type testBouncer struct{ security.BouncerService }

func (testBouncer) AuthenticatedAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ctx := &security.RestrictedRequestContext{UserID: 1, IsAdmin: r.Header.Get("Authorization") == "admin"}
		next.ServeHTTP(w, r.WithContext(security.StoreRestrictedRequestContext(r, ctx)))
	})
}

func TestAdminAPI(t *testing.T) {
	h := NewHandler(testBouncer{}, nil, nil)
	path := "/api/stack-secrets"
	call := func(method, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if status != 403 {
			r.Header.Set("Authorization", "admin")
		}
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		if status != 403 {
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		}
		result := w.Body.String()
		require.NotContains(t, result, "private-value")
		require.NotContains(t, result, "ciphertexts")
		return result
	}
	for _, suffix := range []string{"/providers", "/grants", "/test", ""} {
		path = "/api/stack-secrets" + suffix
		for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
			call(method, "", 403)
		}
	}
	require.JSONEq(t, `{"providers":[],"secrets":[]}`, call("GET", "", 200))
	_, db := datastore.MustNewTestStore(t, true, false)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, data, 0600))
		return path
	}
	config, err := json.Marshal(map[string]any{"initFile": write("init", []byte("\x7fELF")), "providers": map[string]any{"local": map[string]any{"type": "portainer", "config": map[string]string{"keyFile": write("key", make([]byte, 32))}}}})
	require.NoError(t, err)
	resolver, err := stacksecrets.Load(write("config", config), db.Connection(), nil)
	require.NoError(t, err)
	h = NewHandler(testBouncer{}, resolver, db)
	const create = `{"reference":"secret://local/apps/key","value":"private-value"}`
	const rotate = `{"reference":"secret://local/apps/key","version":1,"value":"new-private-value"}`
	call("POST", strings.Replace(create, "local", "vault", 1), 400)
	call("POST", strings.Replace(create, "key", "key?version=1", 1), 400)
	call("POST", create+"{}", 400)
	call("PUT", create, 400)
	call("DELETE", rotate, 400)
	require.Contains(t, call("POST", create, 200), `"version":1`)
	path = "/api/stack-secrets/test"
	require.Empty(t, call("POST", `{"source":"secret://local/apps/key"}`, 204))
	call("POST", `{"source":"secret://local/apps/missing"}`, 404)
	path = "/api/stack-secrets/providers"
	call("POST", `{"revision":0,"provider":{"name":"prod","type":"vault","tokenFile":"private-value"}}`, 400)
	const provider = `{"revision":0,"provider":{"name":"prod","type":"vault","mount":"kv","url":"https://vault.example.com"},"credential":"private-value"}`
	call("POST", provider, 204)
	call("POST", provider, 409)
	require.Contains(t, call("GET", "", 200), `"name":"prod"`)
	path = "/api/stack-secrets/grants"
	call("POST", `{"revision":1,"grant":{"endpointId":7,"stackId":5,"service":"app","source":"secret://prod/db/key"}}`, 204)
	path = "/api/stack-secrets/providers"
	call("DELETE", `{"revision":2,"provider":{"name":"prod"}}`, 422)
	path = "/api/stack-secrets"
	call("POST", create, 409)
	call("PUT", rotate, 200)
	call("PUT", rotate, 409)
	result := call("GET", "", 200)
	require.Contains(t, result, `"version":2`)
	require.Contains(t, result, "secret://local/apps/key")
	call("DELETE", `{"reference":"secret://local/apps/key","version":1}`, 409)
	call("DELETE", `{"reference":"secret://local/apps/key","version":2}`, 204)
	require.JSONEq(t, `{"providers":["local"],"secrets":[]}`, call("GET", "", 200))
}
