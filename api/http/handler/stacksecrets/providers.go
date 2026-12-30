package stacksecrets

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/portainer/portainer/api/dataservices/stacksecret"
	"github.com/portainer/portainer/api/stacksecrets"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/response"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

func (h *handler) manage(w http.ResponseWriter, req *http.Request, r *stacksecrets.Resolver) *httperror.HandlerError {
	if req.URL.Path == "/api/stack-secrets/providers" && req.Method == http.MethodGet {
		denied := func(g stacksecrets.Access) bool { return !h.canGrant(req, g) }
		h.inventory.Grants = slices.DeleteFunc(h.inventory.Grants, denied)
		h.inventory.FileGrants = slices.DeleteFunc(h.inventory.FileGrants, denied)
		return response.JSON(w, h.inventory)
	}
	if r == nil {
		return httperror.BadRequest("Stack secrets are disabled", nil)
	}
	decoder := json.NewDecoder(req.Body)
	decoder.DisallowUnknownFields()
	decode := func(v any) bool { return decoder.Decode(v) == nil && decoder.Decode(new(any)) == io.EOF }
	create, remove := req.Method == http.MethodPost, req.Method == http.MethodDelete
	var err error
	switch req.URL.Path {
	case "/api/stack-secrets/providers":
		if !h.user.IsAdmin {
			return httperror.Forbidden("Administrator access required", nil)
		}
		var p struct {
			Revision   *uint64
			Provider   stacksecrets.Definition
			Credential string
		}
		if !create && !remove && req.Method != http.MethodPut {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return nil
		}
		if !decode(&p) || p.Revision == nil || p.Provider.Name == "" || !h.validPolicy(p.Provider.AccessControl) {
			return httperror.BadRequest("Invalid provider request", nil)
		}
		err = r.ChangeProvider(*p.Revision, p.Provider, p.Credential, create, remove)
	case "/api/stack-secrets/grants":
		var p struct {
			Revision *uint64
			Grant    *stacksecrets.Access
			Grants   []stacksecrets.Access
		}
		if !create && !remove {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return nil
		}
		if !decode(&p) || p.Revision == nil || (p.Grant != nil && p.Grants != nil) {
			return httperror.BadRequest("Invalid grant request", nil)
		}
		if p.Grant != nil {
			p.Grants = []stacksecrets.Access{*p.Grant}
		}
		if len(p.Grants) == 0 || (create && p.Grant == nil) {
			return httperror.BadRequest("Invalid grant request", nil)
		}
		for _, grant := range p.Grants {
			if !h.canGrant(req, grant) {
				return httperror.Forbidden("Access denied", nil)
			}
		}
		if remove {
			err = r.RevokeAccess(*p.Revision, p.Grants)
		} else {
			err = r.ChangeAccess(*p.Revision, *p.Grant, false)
		}
	case "/api/stack-secrets/test":
		var p struct{ Source string }
		if !create {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return nil
		}
		if !decode(&p) {
			return httperror.BadRequest("Invalid secret reference", nil)
		}
		if !h.canUse(p.Source) {
			return httperror.Forbidden("Access denied", nil)
		}
		err = r.CheckRead(req.Context(), p.Source)
		if errors.Is(err, spec.ErrMissing) {
			return httperror.NotFound("Secret not found", nil)
		}
		if errors.Is(err, spec.ErrDenied) {
			return httperror.Forbidden("Provider denied access", nil)
		}
		if err != nil && !errors.Is(err, stacksecret.ErrInvalid) {
			return httperror.NewError(http.StatusBadGateway, "Unable to read from provider", nil)
		}
	default:
		return httperror.NotFound("Unknown operation", nil)
	}
	switch {
	case errors.Is(err, stacksecret.ErrConflict):
		return httperror.Conflict("Configuration changed or already exists", nil)
	case errors.Is(err, stacksecrets.ErrInUse):
		return httperror.NewError(http.StatusUnprocessableEntity, "Remove grants and secrets first", nil)
	case errors.Is(err, stacksecret.ErrInvalid):
		return httperror.BadRequest("Invalid configuration or reference", nil)
	case err != nil:
		return httperror.InternalServerError("Unable to update provider configuration", nil)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
