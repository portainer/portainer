package stacksecrets

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portainer/portainer/api/dataservices/stacksecret"
	"github.com/portainer/portainer/api/datastore"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
	"github.com/stretchr/testify/require"
)

func TestManagedProviders(t *testing.T) {
	const credential = "sensitive-test-token"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/kv/data/apps/db":
			if r.Header.Get("X-Vault-Token") == credential {
				_, _ = w.Write([]byte(`{"data":{"data":{"key":"vault-result"}}}`))
				return
			}
		case "/api/v1/auth/universal-auth/login":
			if r.FormValue("clientId") == "id" && r.FormValue("clientSecret") == credential {
				_, _ = w.Write([]byte(`{"accessToken":"token"}`))
				return
			}
		case "/api/v4/secrets/key":
			if r.Header.Get("Authorization") == "Bearer token" && r.URL.Query().Get("secretPath") == "/db" {
				_, _ = w.Write([]byte(`{"secret":{"secretValue":"infisical-result"}}`))
				return
			}
		}
		http.Error(w, "private details", 403)
	}))
	defer server.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	dir := t.TempDir()
	write := func(name, value string) string {
		file := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(file, []byte(value), 0600))
		return file
	}
	raw, err := json.Marshal(map[string]any{
		"initFile": write("init", "\x7fELF"), "signingKeyFile": write("sign", strings.Repeat("x", 32)), "resolverURL": "https://portainer.test",
		"providers": map[string]any{"local": map[string]any{"type": "portainer", "config": map[string]string{"keyFile": write("key", strings.Repeat("k", 32))}}},
	})
	require.NoError(t, err)
	file := write("config", string(raw))
	_, db := datastore.MustNewTestStore(t, true, false)
	reload := func() *Resolver {
		r, err := Load(file, db.Connection(), func(context.Context, Scope, string) bool { return true })
		require.NoError(t, err)
		return r
	}
	r := reload()
	v := Definition{Name: "vault", Type: "vault", URL: server.URL, CA: ca, Mount: "kv"}
	require.NoError(t, r.ChangeProvider(0, v, credential, true, false))
	require.ErrorIs(t, r.ChangeProvider(0, v, "", false, false), stacksecret.ErrConflict)
	changed := v
	changed.URL = "https://other.example"
	require.ErrorIs(t, r.ChangeProvider(1, changed, "", false, false), stacksecret.ErrInvalid)
	v.BasePath = "/apps"
	require.NoError(t, r.ChangeProvider(1, v, "", false, false))
	i := Definition{Name: "inf", Type: "infisical", URL: server.URL, CA: ca, ProjectID: "project", Environment: "prod", ClientID: "id"}
	require.NoError(t, r.ChangeProvider(2, i, credential, true, false))
	require.NoError(t, r.CheckRead(t.Context(), "secret://inf/db/key"))
	require.NoError(t, r.CheckRead(t.Context(), "secret://vault/db/key"))
	require.ErrorIs(t, r.ChangeProvider(3, Definition{Name: "local"}, "", false, true), stacksecret.ErrInvalid)
	local := Definition{Name: "internal", Type: "portainer"}
	require.NoError(t, r.ChangeProvider(3, local, "", true, false))
	val := "example-local-value"
	_, err = r.LocalStores()["internal"].Write("secret://internal/db/key", 0, &val)
	require.NoError(t, err)
	require.ErrorIs(t, r.ChangeProvider(4, local, "", false, true), ErrInUse)
	scope := Scope{7, 9, "backend"}
	a := Access{7, 9, "backend", "secret://vault/db/key"}
	g := grant{Scope: scope, Sources: []string{a.Source}}
	require.False(t, r.authorized(g))
	require.NoError(t, r.ChangeAccess(4, a, false))
	require.True(t, r.authorized(g))
	g.Service = "frontend"
	require.False(t, r.authorized(g))
	g.Service = "backend"
	require.ErrorIs(t, r.ChangeProvider(5, v, "", false, true), ErrInUse)
	backup := filepath.Join(dir, "backup")
	require.NoError(t, db.Export(backup))
	raw, err = os.ReadFile(backup)
	require.NoError(t, err)
	require.NotContains(t, string(raw), credential)
	require.NotContains(t, string(raw), val)
	r = reload()
	require.NoError(t, r.CheckRead(t.Context(), "secret://internal/db/key"))
	result, err := r.resolve(t.Context(), g)
	require.NoError(t, err)
	require.Equal(t, [][]byte{[]byte("vault-result")}, result)
	raw, err = json.Marshal(r.Inventory())
	require.NoError(t, err)
	require.NotContains(t, string(raw), credential)
	require.True(t, r.Inventory().Enabled)
	plan, err := spec.ParsePlan(map[string]string{"TOKEN": a.Source})
	require.NoError(t, err)
	_, err = r.Prepare(t.Context(), scope, plan)
	require.NoError(t, err)
	plan.Options.Resolve = "deployment"
	_, err = r.Prepare(t.Context(), scope, plan)
	require.ErrorContains(t, err, "not authorized")
	require.NoError(t, r.ChangeAccess(5, a, true))
	require.False(t, r.authorized(g))
	pattern := Access{7, 9, "back*", "secret://vault/db/*"}
	require.NoError(t, r.ChangeAccess(6, pattern, false))
	r = reload()
	require.True(t, r.authorized(g))
	require.ErrorIs(t, r.ChangeProvider(7, v, "", false, true), ErrInUse)
	require.ErrorIs(t, r.RevokeAccess(7, []Access{pattern, a}), stacksecret.ErrConflict)
	require.True(t, r.authorized(g))
	require.NoError(t, r.ChangeAccess(7, a, false))
	require.ErrorIs(t, r.RevokeAccess(7, []Access{pattern, a}), stacksecret.ErrConflict)
	require.ErrorIs(t, r.RevokeAccess(8, []Access{pattern, pattern}), stacksecret.ErrInvalid)
	require.Len(t, reload().Inventory().Grants, 2)
	require.NoError(t, r.RevokeAccess(8, []Access{pattern, a}))
	require.False(t, reload().authorized(g))
	require.NoError(t, r.ChangeProvider(9, v, "", false, true))
	require.ErrorIs(t, reload().CheckRead(t.Context(), a.Source), stacksecret.ErrInvalid)
}
