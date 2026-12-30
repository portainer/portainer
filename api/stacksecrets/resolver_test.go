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

	"github.com/portainer/portainer/api/datastore"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
	"github.com/stretchr/testify/require"
)

func TestPortainerProvider(t *testing.T) {
	_, db := datastore.MustNewTestStore(t, true, false)
	dir := t.TempDir()
	write := func(name, value string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(value), 0600))
		return p
	}
	const source = "secret://local/apps/password"
	const pinned = source + "?version=1"
	sign := strings.Repeat("x", 32)
	config, err := json.Marshal(map[string]any{
		"resolverURL": "https://portainer.test", "signingKeyFile": write("sign", sign), "initFile": write("init", "\x7fELF"),
		"providers": map[string]any{"local": map[string]any{"type": "portainer", "config": map[string]string{"keyFile": write("key", sign)}}},
		"grants":    []any{map[string]any{"endpointId": 7, "stackId": 9, "service": "backend", "sources": []string{source, pinned}}},
	})
	require.NoError(t, err)
	file := write("config", string(config))
	_, err = Load(file, db.Connection(), nil)
	require.ErrorContains(t, err, "separate provider key")
	write("key", strings.Repeat("y", 32))
	r, err := Load(file, db.Connection(), func(context.Context, Scope, string) bool { return true })
	require.NoError(t, err)
	scope := Scope{7, 9, "backend"}
	denied, err := spec.ParsePlan(map[string]string{"A": source + "?version=2"})
	require.NoError(t, err)
	_, err = r.Prepare(t.Context(), scope, denied)
	require.ErrorContains(t, err, "access denied")
	plan, err := spec.ParsePlan(map[string]string{"A": source, "B": pinned})
	require.NoError(t, err)
	prepare, err := r.Prepare(t.Context(), scope, plan)
	require.NoError(t, err)
	boot := prepare("abc")
	check := func(status int, expected ...string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, boot.URL, strings.NewReader(boot.Token))
		req.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code)
		if status != 200 {
			require.Empty(t, w.Body.String())
			return
		}
		var values [][]byte
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &values))
		require.Equal(t, [][]byte{[]byte(expected[0]), []byte(expected[1])}, values)
	}
	store := r.LocalStores()["local"]
	check(404)
	first, second := "first", "second"
	_, err = store.Write(source, 0, &first)
	require.NoError(t, err)
	check(200, first, first)
	_, err = store.Write(source, 1, &second)
	require.NoError(t, err)
	check(200, second, first)
	_, err = store.Write(source, 2, nil)
	require.NoError(t, err)
	check(404)
}

func TestResolverLifecycle(t *testing.T) {
	const src = "secret://prod/app/PASSWORD?version=2"
	value := "one"
	calls := 0
	var failure int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/universal-auth/login":
			if r.FormValue("clientId") != "id" || r.FormValue("clientSecret") != "test-key" {
				w.WriteHeader(401)
				return
			}
			_, _ = w.Write([]byte(`{"accessToken":"token"}`))
		case "/api/v4/secrets/PASSWORD":
			if failure != 0 {
				http.Error(w, "confidential provider response", failure)
				return
			}
			q := r.URL.Query()
			if r.Header.Get("Authorization") != "Bearer token" || q.Get("secretPath") != "/root/app" || q.Get("version") != "2" || q.Get("projectId") != "p" || q.Get("environment") != "prod" || q.Get("expandSecretReferences") != "false" {
				w.WriteHeader(403)
				return
			}
			calls++
			_ = json.NewEncoder(w).Encode(map[string]any{"secret": map[string]string{"secretValue": value}})
		case "/v1/kv/data/root/app":
			if r.Header.Get("X-Vault-Token") != "test-key" || r.URL.Query().Get("version") != "2" {
				w.WriteHeader(403)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"data":{"PASSWORD":"vault-result"}}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	write := func(name string, v []byte) string {
		file := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(file, v, 0600))
		return file
	}
	ca := write("ca", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	cred := write("cred", []byte("test-key\n"))
	scope := Scope{7, 9, "backend"}
	raw, err := json.Marshal(map[string]any{
		"resolverURL": "https://portainer.test", "signingKeyFile": write("sign", []byte(strings.Repeat("x", 32))), "initFile": write("init", []byte("\x7fELF")),
		"providers": map[string]any{
			"prod": map[string]any{"type": "infisical", "config": map[string]string{"url": server.URL, "caFile": ca, "clientId": "id", "clientSecretFile": cred, "projectId": "p", "environment": "prod", "basePath": "/root"}},
			"kv":   map[string]any{"type": "vault", "config": map[string]string{"url": server.URL, "caFile": ca, "mount": "kv", "tokenFile": cred, "basePath": "/root"}},
		},
		"grants": []any{map[string]any{"endpointId": 7, "stackId": 9, "service": "backend", "sources": []string{src, "secret://kv/app/PASSWORD?version=2"}}},
	})
	require.NoError(t, err)
	running := true
	r, err := Load(write("config", raw), nil, func(_ context.Context, s Scope, id string) bool { return running && s == scope && id == "abc" })
	require.NoError(t, err)
	require.ElementsMatch(t, []Definition{
		{Name: "prod", Type: "infisical", BasePath: "/root"},
		{Name: "kv", Type: "vault", BasePath: "/root"},
	}, r.Inventory().Configured)
	plan, err := spec.ParsePlan(map[string]string{"A": src, "B": src, "C": "secret://kv/app/PASSWORD?version=2"})
	require.NoError(t, err)
	for _, other := range []Scope{{7, 8, "backend"}, {1, 9, "backend"}, {7, 9, "other"}} {
		_, err := r.Prepare(t.Context(), other, plan)
		require.Error(t, err)
	}
	boot, err := r.Prepare(t.Context(), scope, plan)
	require.NoError(t, err)
	require.Zero(t, calls)
	b := boot("abc")
	require.Empty(t, b.Snapshot)
	request := func(token string, status int) {
		req := httptest.NewRequest(http.MethodPost, b.URL, strings.NewReader(token))
		req.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code)
		if status == 200 {
			var result [][]byte
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Equal(t, [][]byte{[]byte(value), []byte(value), []byte("vault-result")}, result)
		} else {
			require.Empty(t, w.Body.String())
		}
	}
	request(b.Token, 200)
	value = "two"
	request(b.Token, 200)
	for upstream, expected := range map[int]int{401: 403, 403: 403, 404: 404, 500: 503} {
		failure = upstream
		request(b.Token, expected)
	}
	failure = 0
	request("X"+b.Token, 403)
	request(boot("different").Token, 403)
	running = false
	request(b.Token, 403)
	running = true
	require.Equal(t, 2, calls)
	plan.Options.Resolve = "deployment"
	_, err = r.Prepare(t.Context(), scope, plan)
	require.ErrorContains(t, err, "not authorized")
	for source := range r.grants[scope] {
		r.grants[scope][source] = true
	}
	snapshot, err := r.Prepare(t.Context(), scope, plan)
	require.NoError(t, err)
	value = "three"
	require.Equal(t, "two", string(snapshot("abc").Snapshot[0]))
	require.Empty(t, snapshot("abc").Token)
	delete(r.grants[scope], src)
	request(b.Token, 403)
	require.Equal(t, 3, calls)
	pattern := Scope{7, 9, "back*"}
	r.grants[pattern] = map[string]bool{"secret://prod/app/*?version=2": false}
	request(b.Token, 200)
	_, err = r.Prepare(t.Context(), scope, plan)
	require.ErrorContains(t, err, "not authorized")
	r.grants[pattern]["secret://prod/app/*?version=2"] = true
	_, err = r.Prepare(t.Context(), scope, plan)
	require.NoError(t, err)
	delete(r.grants, pattern)
	request(b.Token, 403)
}
