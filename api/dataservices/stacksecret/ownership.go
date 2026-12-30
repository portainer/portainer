package stacksecret

import portainer "github.com/portainer/portainer/api"

// AccessControl is stored with its resource, outside the mutable Docker
// resource-control API. Missing ownership on older records means admin only.
type AccessControl struct {
	Ownership       string             `json:"ownership" validate:"required" enums:"administrators,private,restricted,public"`
	AuthorizedUsers []portainer.UserID `json:"authorizedUsers,omitempty"`
	AuthorizedTeams []portainer.TeamID `json:"authorizedTeams,omitempty"`
}

func (a *AccessControl) Valid() bool {
	if a == nil {
		return true
	}
	for _, id := range a.AuthorizedUsers {
		if id <= 0 {
			return false
		}
	}
	for _, id := range a.AuthorizedTeams {
		if id <= 0 {
			return false
		}
	}
	count := len(a.AuthorizedUsers) + len(a.AuthorizedTeams)
	switch a.Ownership {
	case "public", "administrators":
		return count == 0
	case "private":
		return count == 1 && len(a.AuthorizedUsers) == 1
	case "restricted":
		return count > 0
	default:
		return false
	}
}

func (a *AccessControl) ResourceControl() *portainer.ResourceControl {
	if a == nil || !a.Valid() || a.Ownership == "administrators" {
		return &portainer.ResourceControl{AdministratorsOnly: true}
	}
	rc := &portainer.ResourceControl{Public: a.Ownership == "public"}
	for _, id := range a.AuthorizedUsers {
		rc.UserAccesses = append(rc.UserAccesses, portainer.UserResourceAccess{UserID: id, AccessLevel: portainer.ReadWriteAccessLevel})
	}
	for _, id := range a.AuthorizedTeams {
		rc.TeamAccesses = append(rc.TeamAccesses, portainer.TeamResourceAccess{TeamID: id, AccessLevel: portainer.ReadWriteAccessLevel})
	}
	return rc
}
