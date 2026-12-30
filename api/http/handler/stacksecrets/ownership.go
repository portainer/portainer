package stacksecrets

import (
	"net/http"
	"slices"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/stacksecret"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/stacks/stackutils"
	"github.com/portainer/portainer/api/stacksecrets"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

// A request uses one inventory snapshot. Provider access never implies access
// to the values of other users in a shared Portainer namespace.
type handler struct {
	stores    map[string]*stacksecret.Store
	inventory stacksecrets.Inventory
	allowed   map[string]bool
	user      *security.RestrictedRequestContext
	db        dataservices.DataStore
	bouncer   security.BouncerService
}

func (h *handler) canAccess(a *stacksecret.AccessControl) bool {
	if h.user.IsAdmin {
		return true
	}
	rc := a.ResourceControl()
	return !rc.AdministratorsOnly && authorization.UserCanAccessResource(h.user.UserID, authorization.TeamIDs(h.user.UserMemberships), rc)
}

func (h *handler) canAssign(a *stacksecret.AccessControl) bool {
	if a.Ownership == "private" {
		return a.Valid() && a.AuthorizedUsers[0] == h.user.UserID
	}
	if a.Ownership != "restricted" || len(a.AuthorizedUsers) > 0 {
		return false
	}
	teams := authorization.TeamIDs(h.user.UserMemberships)
	for _, id := range a.AuthorizedTeams {
		if !slices.Contains(teams, id) {
			return false
		}
	}
	return true
}

func (h *handler) validPolicy(a *stacksecret.AccessControl) bool {
	if a == nil {
		return true
	}
	if !a.Valid() {
		return false
	}
	for _, id := range a.AuthorizedUsers {
		if _, err := h.db.User().Read(id); err != nil {
			return false
		}
	}
	for _, id := range a.AuthorizedTeams {
		if _, err := h.db.Team().Read(id); err != nil {
			return false
		}
	}
	return true
}

func (h *handler) filterProviders() {
	h.allowed = map[string]bool{}
	filter := func(d stacksecrets.Definition) bool {
		if !h.canAccess(d.AccessControl) {
			return true
		}
		h.allowed[d.Name] = true
		return false
	}
	h.inventory.Configured = slices.DeleteFunc(h.inventory.Configured, filter)
	h.inventory.Providers = slices.DeleteFunc(h.inventory.Providers, filter)
	if !h.user.IsAdmin {
		// The test form displays the base path. Keep connection settings private.
		for i, d := range h.inventory.Providers {
			h.inventory.Providers[i] = stacksecrets.Definition{Name: d.Name, Type: d.Type, BasePath: d.BasePath, AccessControl: d.AccessControl}
		}
	}
}

func (h *handler) canUse(source string) bool {
	if h.user.IsAdmin {
		return true
	}
	ref, err := spec.Parse(source)
	if err != nil || !h.allowed[ref.Provider] {
		return false
	}
	// External providers delegate their configured scope.
	store := h.stores[ref.Provider]
	if store == nil {
		return true
	}
	name, _, _ := strings.Cut(source, "?")
	meta, err := store.MetadataFor(name)
	return err == nil && h.canAccess(meta.AccessControl)
}

func (h *handler) canGrant(req *http.Request, g stacksecrets.Access) bool {
	if h.user.IsAdmin {
		return true
	}
	if strings.Contains(g.Source, "*") {
		// Local paths have independent owners, including future secrets.
		// Only external providers delegate their entire scope to shared users.
		provider, err := stacksecrets.GrantProvider(g.Source)
		if err != nil || !h.allowed[provider] || h.stores[provider] != nil {
			return false
		}
	} else if !h.canUse(g.Source) {
		return false
	}
	stack, err := h.db.Stack().Read(portainer.StackID(g.StackID))
	if err != nil || stack.Type != portainer.DockerComposeStack || int(stack.EndpointID) != g.EndpointID {
		return false
	}
	endpoint, err := h.db.Endpoint().Endpoint(stack.EndpointID)
	if err != nil || !endpoint.SecuritySettings.AllowStackManagementForRegularUsers || h.bouncer.AuthorizedEndpointOperation(req, endpoint) != nil {
		return false
	}
	rc, err := h.db.ResourceControl().ResourceControlByResourceIDAndType(stackutils.ResourceControlID(stack.EndpointID, stack.Name), portainer.StackResourceControl)
	return err == nil && rc != nil && !rc.AdministratorsOnly && authorization.UserCanAccessResource(h.user.UserID, authorization.TeamIDs(h.user.UserMemberships), rc)
}

// A grant can outlive a deleted secret. Do not let another user supply a
// replacement value to a workload by claiming a previously granted path.
func (h *handler) reserved(name string) bool {
	matches := func(g stacksecrets.Access) bool {
		return g.CoversSecret(name)
	}
	return slices.ContainsFunc(h.inventory.Grants, matches) || slices.ContainsFunc(h.inventory.FileGrants, matches)
}
