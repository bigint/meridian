package auth

import (
	"database/sql/driver"
	"fmt"
)

// Role is what a user may do, one per user for the whole install. Each role can do what the ones
// before it can, so roles compare with < and >.
type Role int

const (
	RoleViewer Role = iota
	RoleMember
	RoleAdmin
	RoleOwner
)

// String is the role's name in JSON and in the database.
func (r Role) String() string {
	switch r {
	case RoleViewer:
		return "viewer"
	case RoleMember:
		return "member"
	case RoleAdmin:
		return "admin"
	case RoleOwner:
		return "owner"
	}
	return fmt.Sprintf("Role(%d)", int(r))
}

// parseRole reads a role's name; false for any other word.
func parseRole(name string) (Role, bool) {
	switch name {
	case "viewer":
		return RoleViewer, true
	case "member":
		return RoleMember, true
	case "admin":
		return RoleAdmin, true
	case "owner":
		return RoleOwner, true
	}
	return 0, false
}

func (r Role) MarshalText() ([]byte, error) {
	switch r {
	case RoleViewer, RoleMember, RoleAdmin, RoleOwner:
		return []byte(r.String()), nil
	}
	return nil, fmt.Errorf("unknown role %d", int(r))
}

func (r *Role) UnmarshalText(text []byte) error {
	role, ok := parseRole(string(text))
	if !ok {
		return fmt.Errorf("unknown role %q", text)
	}
	*r = role
	return nil
}

// Scan reads the role from its text column.
func (r *Role) Scan(src any) error {
	var name string
	switch v := src.(type) {
	case string:
		name = v
	case []byte:
		name = string(v)
	default:
		return fmt.Errorf("a role is text, not %T", src)
	}
	return r.UnmarshalText([]byte(name))
}

// Value writes the role as its text.
func (r Role) Value() (driver.Value, error) {
	text, err := r.MarshalText()
	if err != nil {
		return nil, err
	}
	return string(text), nil
}
