package session

import "fmt"

// Role controls the initial permission preset for a session and leaves room
// for future role-specific prompts/behavior.
type Role string

const (
	RoleWorker     Role = "worker"
	RoleReviewer   Role = "reviewer"
	RoleSupervisor Role = "supervisor"
)

func (r Role) Valid() bool {
	switch r {
	case RoleWorker, RoleReviewer, RoleSupervisor:
		return true
	default:
		return false
	}
}

func (r Role) Normalize() Role {
	if r.Valid() {
		return r
	}
	return RoleWorker
}

func (r Role) String() string {
	return string(r.Normalize())
}

func ParseRole(raw string) (Role, error) {
	switch raw {
	case "", string(RoleWorker):
		return RoleWorker, nil
	case string(RoleReviewer):
		return RoleReviewer, nil
	case string(RoleSupervisor):
		return RoleSupervisor, nil
	default:
		return "", fmt.Errorf("invalid role %q", raw)
	}
}
