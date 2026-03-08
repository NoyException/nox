package tool

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Spec describes a tool capability.
// It is intentionally compact but explicit enough for prompt rendering and stable protocol evolution.
type Spec struct {
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	Methods     []MethodSpec `json:"methods,omitempty"`
	Interactive bool         `json:"interactive,omitempty"`
	Dangerous   bool         `json:"dangerous,omitempty"`
	Approval    ApprovalSpec `json:"approval,omitempty"`
}

// ApprovalSpec documents how a tool call must be approved before execution.
type ApprovalSpec struct {
	Required bool   `json:"required,omitempty"`
	Target   string `json:"target,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// MethodSpec documents a callable method exposed through a tool's input payload.
// Calls should use: {"request":{"name":"<tool>","input":{"method":"<method>", ...}}}
type MethodSpec struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputSchema string `json:"input_schema,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

// Request is a single tool invocation.
type Request struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input,omitempty"`

	// TimeoutMS is an optional timeout in milliseconds.
	// Tool executors should treat 0 as "no specific timeout" and rely on ctx.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// Result is the final outcome of a tool invocation.
type Result struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	OK      bool           `json:"ok"`
	Output  map[string]any `json:"output,omitempty"`
	Summary string         `json:"summary,omitempty"`
	Error   string         `json:"error,omitempty"`
}

// Executor runs a tool. It should be non-blocking from the runtime's perspective.
// For MVP we run it synchronously and emit start/end events.
type Executor interface {
	Spec() Spec
	Run(ctx context.Context, req Request, logf func(delta string)) (Result, error)
}

// Registry holds a set of available tools.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Executor
}

func NewRegistry() *Registry {
	return &Registry{tools: map[string]Executor{}}
}

func (r *Registry) Register(t Executor) error {
	if t == nil {
		return fmt.Errorf("tool is nil")
	}
	s := t.Spec()
	if s.Name == "" {
		return fmt.Errorf("tool spec name is empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[s.Name]; exists {
		return fmt.Errorf("tool %q already registered", s.Name)
	}
	r.tools[s.Name] = t
	return nil
}

func (r *Registry) Get(name string) (Executor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) GetSpec(name string) (Spec, bool) {
	exec, ok := r.Get(name)
	if !ok {
		return Spec{}, false
	}
	return exec.Spec(), true
}

func (r *Registry) List() []Spec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Spec, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t.Spec())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Keep time imported for other files in this package.
var _ = time.Millisecond
