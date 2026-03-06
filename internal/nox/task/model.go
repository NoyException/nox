package task

// TaskID is a stable identifier for tasks.
//
// For the skeleton we keep it as uint64 for readability in logs/tests.
// It can be swapped to UUID later without changing higher-level concepts.
type TaskID uint64

type Status string

const (
	StatusPending  Status = "pending"
	StatusReady    Status = "ready"
	StatusRunning  Status = "running"
	StatusBlocked  Status = "blocked"
	StatusFinished Status = "finished"
	StatusDropped  Status = "dropped"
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
	ScopeRO   ScopePerms = "ro"
	ScopeRW   ScopePerms = "rw"
	ScopeExec ScopePerms = "exec"
)

type ScopeNetwork string

const (
	NetworkAllow ScopeNetwork = "allow"
	NetworkDeny  ScopeNetwork = "deny"
)

type Scope struct {
	// Paths are workspace-relative or absolute paths whose subtree is elevated to write access.
	// The runtime always grants read-only access to the configured project root.
	Paths   []string     `json:"paths"`
	Perms   ScopePerms   `json:"perms"`
	Network ScopeNetwork `json:"network"`
}

type Task struct {
	ID         TaskID   `json:"id"`
	Priority   Priority `json:"priority"`
	Status     Status   `json:"status"`
	Summary    string   `json:"summary"`
	Acceptance string   `json:"acceptance"`
	Scope      Scope    `json:"scope"`
	Deps       []TaskID `json:"deps"`
	Parent     *TaskID  `json:"parent"`
	Children   []TaskID `json:"children"`
	Notes      []string `json:"notes"`
}
