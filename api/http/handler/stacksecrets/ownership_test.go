package stacksecrets

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/stacks/stackutils"
	"github.com/portainer/portainer/api/stacksecrets"
	"github.com/stretchr/testify/require"
)

type ownershipBouncer struct {
	security.BouncerService
	endpointDenied bool
}

func (b *ownershipBouncer) AuthorizedEndpointOperation(*http.Request, *portainer.Endpoint) error {
	if b.endpointDenied {
		return fmt.Errorf("denied")
	}
	return nil
}

func (b *ownershipBouncer) AuthenticatedAccess(next http.Handler) http.Handler {
	return next
}

func TestOwnership(t *testing.T) {
	_, db := datastore.MustNewTestStore(t, true, false)
	dir := t.TempDir()
	write := func(name, data string) string {
		f := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(f, []byte(data), 0600))
		return f
	}
	cfg, err := json.Marshal(map[string]any{
		"initFile":  write("init", "\x7fELF"),
		"providers": map[string]any{"local": map[string]any{"type": "portainer", "config": map[string]string{"keyFile": write("key", strings.Repeat("x", 32))}}},
	})
	require.NoError(t, err)
	file := write("config", string(cfg))
	b := &ownershipBouncer{}
	load := func() http.Handler {
		r, err := stacksecrets.Load(file, db.Connection(), nil)
		require.NoError(t, err)
		return NewHandler(b, r, db)
	}
	handler := load()
	team := &portainer.Team{Name: "developers"}
	require.NoError(t, db.Team().Create(team))
	member := &portainer.User{Username: "alice", Role: portainer.StandardUserRole}
	require.NoError(t, db.User().Create(member))
	admin := &security.RestrictedRequestContext{IsAdmin: true}
	alice := &security.RestrictedRequestContext{UserID: member.ID, UserMemberships: []portainer.TeamMembership{{TeamID: team.ID, UserID: member.ID}}}
	bob := &security.RestrictedRequestContext{UserID: member.ID + 1, UserMemberships: []portainer.TeamMembership{{TeamID: team.ID, UserID: member.ID + 1}}}
	outsider := &security.RestrictedRequestContext{UserID: member.ID + 2}
	call := func(who *security.RestrictedRequestContext, method, suffix, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/stack-secrets"+suffix, strings.NewReader(body))
		if who != nil {
			req = req.WithContext(security.StoreRestrictedRequestContext(req, who))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, "%s %s %s", method, suffix, w.Body.String())
		require.NotContains(t, w.Body.String(), "test-value")
		return w.Body.String()
	}
	call(nil, "GET", "", "", 403)
	call(admin, "POST", "", `{"reference":"secret://local/old","value":"test-value"}`, 200)
	require.JSONEq(t, `{"providers":[],"secrets":[]}`, call(alice, "GET", "", "", 200))
	provider := fmt.Sprintf(`{"revision":0,"provider":{"name":"shared","type":"portainer","accessControl":{"ownership":"restricted","authorizedTeams":[%d]}}}`, team.ID)
	call(alice, "POST", "/providers", provider, 403)
	call(admin, "POST", "/providers", provider, 204)
	require.NotContains(t, call(outsider, "GET", "/providers", "", 200), "shared")
	require.Contains(t, call(alice, "GET", "/providers", "", 200), "shared")
	const create = `{"reference":"secret://shared/key","value":"test-value"}`
	call(outsider, "POST", "", create, 403)
	call(alice, "POST", "", `{"reference":"secret://shared/key","value":"test-value","accessControl":{"ownership":"public"}}`, 403)
	call(alice, "POST", "", `{"reference":"secret://shared/key","value":"test-value","accessControl":{"ownership":"restricted","authorizedTeams":[999]}}`, 403)
	require.Contains(t, call(alice, "POST", "", create, 200), `"ownership":"private"`)
	handler = load()
	require.Contains(t, call(alice, "GET", "", "", 200), "secret://shared/key")
	require.NotContains(t, call(bob, "GET", "", "", 200), "secret://shared/key")
	const test = `{"source":"secret://shared/key?version=1"}`
	call(alice, "POST", "/test", test, 204)
	call(bob, "POST", "/test", test, 403)
	const rotate = `{"reference":"secret://shared/key","version":1,"value":"test-value"}`
	call(bob, "PUT", "", rotate, 403)
	call(bob, "DELETE", "", `{"reference":"secret://shared/key","version":1}`, 403)
	change := fmt.Sprintf(`{"reference":"secret://shared/key","version":1,"accessControl":{"ownership":"restricted","authorizedTeams":[%d]}}`, team.ID)
	call(alice, "PUT", "", change, 403)
	call(admin, "PUT", "", strings.Replace(change, "restricted", "invalid", 1), 400)
	require.Contains(t, call(admin, "PUT", "", change, 200), `"version":1`)
	call(bob, "POST", "/test", test, 204)
	require.Contains(t, call(bob, "PUT", "", rotate, 200), `"ownership":"restricted"`)
	endpoint := &portainer.Endpoint{ID: 1, Name: "docker", SecuritySettings: portainer.EndpointSecuritySettings{AllowStackManagementForRegularUsers: true}}
	require.NoError(t, db.Endpoint().Create(endpoint))
	stack := &portainer.Stack{ID: 1, Type: portainer.DockerComposeStack, Name: "example", EndpointID: endpoint.ID}
	require.NoError(t, db.Stack().Create(stack))
	grant := fmt.Sprintf(`{"revision":1,"grant":{"source":"secret://shared/key","stackId":%d,"endpointId":%d,"service":"backend"}}`, stack.ID, endpoint.ID)
	call(alice, "POST", "/grants", grant, 403)
	require.NoError(t, db.ResourceControl().Create(&portainer.ResourceControl{ResourceID: stackutils.ResourceControlID(endpoint.ID, stack.Name), Type: portainer.StackResourceControl, Public: true}))
	b.endpointDenied = true
	call(alice, "POST", "/grants", grant, 403)
	b.endpointDenied = false
	call(alice, "POST", "/grants", strings.Replace(grant, `"endpointId":1`, `"endpointId":9`, 1), 403)
	call(alice, "POST", "/grants", grant, 204)
	require.Contains(t, call(alice, "GET", "/providers", "", 200), "backend")
	require.NotContains(t, call(outsider, "GET", "/providers", "", 200), "backend")
	call(outsider, "DELETE", "/grants", strings.Replace(grant, `"revision":1`, `"revision":2`, 1), 403)
	call(alice, "DELETE", "", `{"reference":"secret://shared/key","version":2}`, 204)
	call(bob, "POST", "", create, 403)
	call(admin, "POST", "", create, 200)
	require.NotContains(t, call(alice, "GET", "", "", 200), "secret://shared/key")

	const wildcard = `{"endpointId":1,"stackId":1,"service":"web-*","source":"secret://shared/apps/*"}`
	const external = `{"endpointId":1,"stackId":1,"service":"web-*","source":"secret://prod/apps/*"}`
	call(alice, "POST", "/grants", `{"revision":2,"grant":`+wildcard+`}`, 403)
	call(admin, "POST", "/grants", `{"revision":2,"grant":`+wildcard+`}`, 204)
	call(alice, "POST", "", `{"reference":"secret://shared/apps/next","value":"test-value"}`, 403)
	call(admin, "POST", "/providers", `{"revision":3,"provider":{"name":"prod","type":"vault","url":"https://vault.test","mount":"kv","basePath":"/apps","accessControl":{"ownership":"public"}},"credential":"example"}`, 204)
	visible := call(alice, "GET", "/providers", "", 200)
	require.Contains(t, visible, `"basePath":"/apps"`)
	require.NotContains(t, visible, "vault.test")
	require.NotContains(t, visible, `"mount"`)
	call(alice, "POST", "/grants", `{"revision":4,"grant":`+external+`}`, 204)
	batch := `{"revision":5,"grants":[` + external + `,` + wildcard + `]}`
	call(admin, "POST", "/grants", batch, 400)
	call(admin, "DELETE", "/grants", `{"revision":5,"grants":[]}`, 400)
	call(alice, "DELETE", "/grants", batch, 403)
	require.Contains(t, call(alice, "GET", "/providers", "", 200), "secret://prod/apps/*")
	require.NotContains(t, call(alice, "GET", "/providers", "", 200), "secret://shared/apps/*")
	call(admin, "DELETE", "/grants", batch, 204)
	handler = load()
	remaining := call(admin, "GET", "/providers", "", 200)
	require.Contains(t, remaining, `"revision":6`)
	require.NotContains(t, remaining, "web-*")
	require.Contains(t, remaining, "backend")
}
