package pages

import "fmt"

// Role is ordered so a higher value grants everything a lower one does.
type Role int

const (
	RoleNone Role = iota
	RoleView
	RoleEdit
	RoleOwner
)

// ParseRole accepts only the roles that can be granted: "view" and "edit".
func ParseRole(s string) (Role, error) {
	switch s {
	case "view":
		return RoleView, nil
	case "edit":
		return RoleEdit, nil
	}
	return RoleNone, fmt.Errorf("%w: role %q", ErrInvalid, s)
}

func (r Role) String() string {
	switch r {
	case RoleView:
		return "view"
	case RoleEdit:
		return "edit"
	case RoleOwner:
		return "owner"
	}
	return "none"
}

// EffectiveRole is the highest of ownership, the best user or group share and the team access that applies to the user.
func EffectiveRole(ownerID, userID int64, share, team Role) Role {
	if ownerID == userID {
		return RoleOwner
	}
	return max(share, team)
}
