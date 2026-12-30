// Package stacksecrets manages Portainer's built-in providers. Only metadata
// crosses the management API in responses. Resolution uses a separate machine route.
package stacksecrets

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/stacksecret"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/stacksecrets"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/response"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

func NewHandler(bouncer security.BouncerService, r *stacksecrets.Resolver, db dataservices.DataStore) http.Handler {
	// Serialize authorization and writes across provider, grant and secret changes.
	var mu sync.RWMutex
	return bouncer.AuthenticatedAccess(httperror.LoggerHandler(func(w http.ResponseWriter, req *http.Request) *httperror.HandlerError {
		w.Header().Set("Cache-Control", "no-store")
		user, err := security.RetrieveRestrictedRequestContext(req)
		if err != nil || user == nil {
			return httperror.Forbidden("Access denied", nil)
		}
		// Read bounded inputs before acquiring the shared lock. Slow clients
		// must not block other users from changing permissions.
		if req.Method != http.MethodGet {
			body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 512<<10))
			if err != nil {
				return httperror.BadRequest("Invalid request body", nil)
			}
			defer clear(body)
			req.Body = io.NopCloser(bytes.NewReader(body))
		}
		if req.Method == http.MethodGet || req.URL.Path == "/api/stack-secrets/test" {
			mu.RLock()
			defer mu.RUnlock()
		} else {
			mu.Lock()
			defer mu.Unlock()
		}
		h := handler{stores: r.LocalStores(), inventory: r.Inventory(), user: user, db: db, bouncer: bouncer}
		h.filterProviders()
		if req.URL.Path == "/api/stack-secrets" {
			return h.serve(w, req)
		}
		return h.manage(w, req, r)
	}))
}

type secretInventory struct {
	Providers []string               `json:"providers" validate:"required"`
	Secrets   []stacksecret.Metadata `json:"secrets" validate:"required"`
}

type payload struct {
	AccessControl *stacksecret.AccessControl `json:"accessControl"`
	Reference     string                     `json:"reference"`
	Version       uint64                     `json:"version"`
	Value         *string                    `json:"value"`
}

func (h handler) serve(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		result := secretInventory{Providers: make([]string, 0, len(h.stores)), Secrets: []stacksecret.Metadata{}}
		for name := range h.stores {
			if !h.allowed[name] {
				continue
			}
			result.Providers = append(result.Providers, name)
		}
		slices.Sort(result.Providers)
		for _, name := range result.Providers {
			list, err := h.stores[name].List()
			if err != nil {
				return httperror.InternalServerError("Unable to list stack secrets", nil)
			}
			for _, meta := range list {
				if h.canAccess(meta.AccessControl) {
					result.Secrets = append(result.Secrets, meta)
				}
			}
		}
		return response.JSON(w, result)
	case http.MethodPost, http.MethodPut, http.MethodDelete:
		return h.write(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, PUT, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return nil
	}
}

func (h handler) write(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	var p payload
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF ||
		(r.Method == http.MethodPost) != (p.Version == 0) ||
		(r.Method == http.MethodDelete) != (p.Value == nil && p.AccessControl == nil) ||
		(r.Method == http.MethodPost && p.Value == nil) {
		return httperror.BadRequest("Invalid stack secret request", nil)
	}
	ref, err := spec.Parse(p.Reference)
	store := h.stores[ref.Provider]
	if err == nil && !h.user.IsAdmin && !h.allowed[ref.Provider] {
		return httperror.Forbidden("Access denied", nil)
	}
	if err != nil || store == nil || ref.Version != "" {
		return httperror.BadRequest("Use a configured Portainer provider and an unversioned secret reference", nil)
	}
	if !h.user.IsAdmin {
		if r.Method == http.MethodPost {
			if h.reserved(p.Reference) {
				return httperror.Forbidden("Access denied", nil)
			}
			if p.AccessControl == nil || (p.AccessControl.Ownership == "private" && len(p.AccessControl.AuthorizedTeams) == 0 && len(p.AccessControl.AuthorizedUsers) == 0) {
				p.AccessControl = &stacksecret.AccessControl{Ownership: "private", AuthorizedUsers: []portainer.UserID{h.user.UserID}}
			} else if !h.canAssign(p.AccessControl) {
				return httperror.Forbidden("Access denied", nil)
			}
		} else if p.AccessControl != nil || !h.canUse(p.Reference) {
			return httperror.Forbidden("Access denied", nil)
		}
	}
	if !h.validPolicy(p.AccessControl) {
		return httperror.BadRequest("Invalid access control", nil)
	}
	meta, err := store.Update(p.Reference, p.Version, p.Value, p.AccessControl)
	switch {
	case errors.Is(err, stacksecret.ErrInvalid):
		return httperror.BadRequest("Provide a valid reference and a value between 1 and 65536 bytes", nil)
	case errors.Is(err, stacksecret.ErrConflict):
		return httperror.Conflict("The secret already exists or its version changed. Refresh and retry", nil)
	case err != nil:
		return httperror.InternalServerError("Unable to update stack secret", nil)
	}
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return response.JSON(w, meta)
}
