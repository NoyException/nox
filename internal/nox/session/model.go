package session

// ID is a stable identifier for sessions.
//
// For the skeleton we keep it as uint64 for readability in logs/tests.
// It can be swapped to UUID later without changing higher-level concepts.
type ID uint64

type Status string

const (
	StatusPending      Status = "pending"
	StatusRunning      Status = "running"
	StatusStopping     Status = "stopping"
	StatusInterrupting Status = "interrupting"
	StatusFinished     Status = "finished"
	StatusAborted      Status = "aborted"
)

type Priority string

const (
	P0 Priority = "P0"
	P1 Priority = "P1"
	P2 Priority = "P2"
	P3 Priority = "P3"
)

type ScopePerms string

const (
	ScopeRO ScopePerms = "ro"
	ScopeRW ScopePerms = "rw"
)

type ScopeNetwork string

const (
	NetworkAllow ScopeNetwork = "allow"
	NetworkDeny  ScopeNetwork = "deny"
)

type Scope struct {
	// Paths are workspace-relative or absolute paths whose subtree is elevated to write access.
	// New sessions default to project-root write access, while VCS directories still require explicit scope elevation.
	Paths   []string     `json:"paths"`
	Perms   ScopePerms   `json:"perms"`
	Network ScopeNetwork `json:"network"`
}

type Session struct {
	ID         ID       `json:"id"`
	Role       Role     `json:"role,omitempty"`
	Provider   string   `json:"provider,omitempty"`
	Model      string   `json:"model,omitempty"`
	Priority   Priority `json:"priority"`
	Status     Status   `json:"status"`
	Summary    string   `json:"summary"`
	Acceptance string   `json:"acceptance"`
	Scope      Scope    `json:"scope"`
	Deps       []ID     `json:"deps"`
	Parent     *ID      `json:"parent"`
	Children   []ID     `json:"children"`
	Splittable bool     `json:"splittable"`
	Notes      []string `json:"notes"`
}
