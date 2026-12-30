package stacksecrets

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/portainer/portainer/api/dataservices/stacksecret"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

// Definition is safe to return to administrators. Credentials are separate
// and managed definitions cannot specify paths on the Portainer host.
type Definition struct {
	AccessControl *stacksecret.AccessControl `json:"accessControl,omitempty"`
	// Provider alias in secret://alias/path/key.
	Name string `json:"name" validate:"required" example:"local"`
	Type string `json:"type" validate:"required" enums:"portainer,infisical,vault" example:"portainer"`
	// HTTPS base URL for Vault or Infisical.
	URL      string `json:"url,omitempty"`
	BasePath string `json:"basePath,omitempty"`
	// Required for Vault KV v2.
	Mount string `json:"mount,omitempty"`
	// Universal Auth machine identity for Infisical.
	ClientID string `json:"clientId,omitempty"`
	// Required for Infisical.
	ProjectID string `json:"projectId,omitempty"`
	// Infisical environment slug.
	Environment string `json:"environment,omitempty"`
	// Optional PEM certificate bundle for the external provider.
	CA string `json:"ca,omitempty"`
}

type Access struct {
	EndpointID int    `json:"endpointId" validate:"required" minimum:"1" example:"7"`
	StackID    int    `json:"stackId" validate:"required" minimum:"1" example:"42"`
	Service    string `json:"service" validate:"required" example:"backend"`
	Source     string `json:"source" validate:"required" example:"secret://local/apps/DB_PASSWORD"`
}

type Inventory struct {
	Enabled    bool         `json:"enabled" validate:"required"`
	Revision   uint64       `json:"revision" validate:"required"`
	Configured []Definition `json:"configured" validate:"required"`
	Providers  []Definition `json:"providers" validate:"required"`
	Grants     []Access     `json:"grants" validate:"required"`
	FileGrants []Access     `json:"fileGrants" validate:"required"`
}

type entry struct {
	Definition
	Credential string
}

type catalog struct {
	Entries map[string]entry
	Grants  []Access
}

func (c catalog) allows(scope Scope, source string) bool {
	return slices.ContainsFunc(c.Grants, func(a Access) bool { return a.allows(scope, source) })
}

var ErrInUse = errors.New("provider still has secrets or grants")

func (r *Resolver) loadCatalog() error {
	locals := r.LocalStores()
	r.root = locals["local"]
	if r.root == nil && len(locals) == 1 {
		for _, store := range locals {
			r.root = store
		}
	}
	if r.root == nil {
		return nil
	}
	data, revision, err := r.root.LoadCatalog()
	defer clear(data)
	if err != nil {
		return errors.New("cannot decrypt provider configuration. Check the Portainer provider key")
	}
	r.catalog.Entries = make(map[string]entry)
	if revision == 0 {
		return nil
	}
	if strictJSON(data, &r.catalog) != nil || r.catalog.Entries == nil {
		return errors.New("invalid stored provider configuration")
	}
	r.revision = revision
	for name, e := range r.catalog.Entries {
		if r.providers[name] != nil || e.Name != name {
			return errors.New("duplicate or inconsistent provider name")
		}
		p, err := r.instantiate(e)
		if err != nil {
			return errors.New("cannot initialize stored provider")
		}
		r.providers[name] = p
	}
	for _, a := range r.catalog.Grants {
		if !r.validAccess(a) {
			return errors.New("invalid stored grant or missing provider")
		}
	}
	return nil
}

func (r *Resolver) Inventory() Inventory {
	result := Inventory{Providers: []Definition{}, Configured: []Definition{}, Grants: []Access{}, FileGrants: []Access{}}
	if r == nil {
		return result
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	result.Enabled = r.root != nil
	result.Revision = r.revision
	for _, name := range slices.Sorted(maps.Keys(r.configured)) {
		def := Definition{Name: name, Type: r.configured[name], AccessControl: r.configuredAccess[name]}
		switch p := r.providers[name].(type) {
		case *infisical:
			def.BasePath = p.BasePath
		case *vault:
			def.BasePath = p.BasePath
		}
		result.Configured = append(result.Configured, def)
	}
	for _, name := range slices.Sorted(maps.Keys(r.catalog.Entries)) {
		result.Providers = append(result.Providers, r.catalog.Entries[name].Definition)
	}
	for scope, sources := range r.grants {
		for source := range sources {
			result.FileGrants = append(result.FileGrants, Access{scope.EndpointID, scope.StackID, scope.Service, source})
		}
	}
	result.Grants = append(result.Grants, r.catalog.Grants...)
	return result
}

func (r *Resolver) instantiate(e entry) (Provider, error) {
	ref, err := spec.Parse("secret://" + e.Name + "/test")
	if err != nil || ref.Provider != e.Name || !e.AccessControl.Valid() {
		return nil, stacksecret.ErrInvalid
	}
	if e.Type == "portainer" {
		if e.Definition != (Definition{Name: e.Name, Type: e.Type, AccessControl: e.AccessControl}) || e.Credential != "" {
			return nil, stacksecret.ErrInvalid
		}
		return r.root.Namespace(e.Name)
	}
	if strings.TrimSpace(e.Credential) == "" || len(e.Credential) > stacksecret.MaxValue || strings.ContainsAny(e.Credential, "\r\n") {
		return nil, stacksecret.ErrInvalid
	}
	base := common{URL: e.URL, BasePath: e.BasePath, caPEM: e.CA, managedCredential: e.Credential}
	if base.init() != nil {
		return nil, stacksecret.ErrInvalid
	}
	switch e.Type {
	case "vault":
		if e.Mount == "" || e.ClientID != "" || e.ProjectID != "" || e.Environment != "" {
			return nil, stacksecret.ErrInvalid
		}
		return &vault{common: base, Mount: e.Mount}, nil
	case "infisical":
		if e.Mount != "" || e.ClientID == "" || e.ProjectID == "" || e.Environment == "" {
			return nil, stacksecret.ErrInvalid
		}
		return &infisical{common: base, ClientID: e.ClientID, ProjectID: e.ProjectID, Environment: e.Environment}, nil
	}
	return nil, stacksecret.ErrInvalid
}

// Persist before publishing. Callers hold mu for the entire change.
func (r *Resolver) commit(next catalog) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	defer clear(data)
	if err := r.root.SaveCatalog(data, r.revision); err != nil {
		return err
	}
	r.catalog = next
	r.revision++
	return nil
}

func (r *Resolver) ChangeProvider(revision uint64, def Definition, credential string, create, remove bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil || r.configured[def.Name] != "" {
		return stacksecret.ErrInvalid
	}
	old, exists := r.catalog.Entries[def.Name]
	if revision != r.revision || create == exists {
		return stacksecret.ErrConflict
	}
	next := r.catalog
	next.Entries = maps.Clone(next.Entries)
	if remove {
		for _, a := range next.Grants {
			provider, _ := GrantProvider(a.Source)
			if provider == def.Name {
				return ErrInUse
			}
		}
		if store, ok := r.providers[def.Name].(*stacksecret.Store); ok {
			list, err := store.List()
			if err != nil {
				return err
			}
			if len(list) > 0 {
				return ErrInUse
			}
		}
		delete(next.Entries, def.Name)
		if err := r.commit(next); err != nil {
			return err
		}
		delete(r.providers, def.Name)
		return nil
	}
	if exists {
		if def.AccessControl == nil {
			def.AccessControl = old.AccessControl
		}
		if old.Type != def.Type {
			return stacksecret.ErrInvalid
		}
		// Never send an existing credential to a different destination or identity.
		if credential == "" {
			if old.URL != def.URL || old.CA != def.CA || old.ClientID != def.ClientID {
				return stacksecret.ErrInvalid
			}
			credential = old.Credential
		}
	}
	e := entry{Definition: def, Credential: credential}
	provider, err := r.instantiate(e)
	if err != nil {
		return err
	}
	next.Entries[def.Name] = e
	if err := r.commit(next); err != nil {
		return err
	}
	r.providers[def.Name] = provider
	return nil
}

func (r *Resolver) validAccess(a Access) bool {
	provider, err := GrantProvider(a.Source)
	return err == nil && r.providers[provider] != nil && a.EndpointID > 0 && a.StackID > 0 && validService(a.Service)
}

func (r *Resolver) ChangeAccess(revision uint64, a Access, remove bool) error {
	if remove {
		return r.RevokeAccess(revision, []Access{a})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil || !r.validAccess(a) {
		return stacksecret.ErrInvalid
	}
	if revision != r.revision {
		return stacksecret.ErrConflict
	}
	_, inFile := r.grants[Scope{a.EndpointID, a.StackID, a.Service}][a.Source]
	if inFile || slices.Contains(r.catalog.Grants, a) {
		return stacksecret.ErrConflict
	}
	next := r.catalog
	next.Grants = append(slices.Clone(next.Grants), a)
	return r.commit(next)
}

// RevokeAccess deletes exact catalog entries atomically. Patterns in the
// request identify the rule itself, never the other rules it could match.
func (r *Resolver) RevokeAccess(revision uint64, grants []Access) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil || len(grants) == 0 {
		return stacksecret.ErrInvalid
	}
	if revision != r.revision {
		return stacksecret.ErrConflict
	}
	remove := make(map[Access]bool, len(grants))
	for _, a := range grants {
		if !r.validAccess(a) || remove[a] {
			return stacksecret.ErrInvalid
		}
		remove[a] = true
	}
	next := r.catalog
	next.Grants = slices.DeleteFunc(slices.Clone(next.Grants), func(a Access) bool { return remove[a] })
	if len(r.catalog.Grants)-len(next.Grants) != len(grants) {
		return stacksecret.ErrConflict
	}
	return r.commit(next)
}

// CheckRead tests a specific key, including authentication and path permissions.
func (r *Resolver) CheckRead(ctx context.Context, source string) error {
	ref, err := spec.Parse(source)
	if err != nil {
		return stacksecret.ErrInvalid
	}
	r.mu.RLock()
	p := r.providers[ref.Provider]
	r.mu.RUnlock()
	if p == nil {
		return stacksecret.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	value, err := p.GetSecret(ctx, ref)
	clear(value)
	return err
}
