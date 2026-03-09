package tool

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/nox/internal/nox/action"
)

type Status string

const (
	StatusRunning   Status = "running"
	StatusCompleted Status = "completed"
	StatusCancelled Status = "cancelled"
	StatusErrored   Status = "errored"
	StatusTimedOut  Status = "timed_out"
)

type Spec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Dangerous   bool            `json:"dangerous,omitempty"`
	Interactive bool            `json:"interactive,omitempty"`
	Approval    ApprovalSpec    `json:"approval,omitempty"`
	Operations  []OperationSpec `json:"operations,omitempty"`
	Methods     []OperationSpec `json:"methods,omitempty"`
}

type ApprovalSpec struct {
	Required bool   `json:"required,omitempty"`
	Target   string `json:"target,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type OperationSpec struct {
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	InputSchema string       `json:"input_schema,omitempty"`
	Notes       string       `json:"notes,omitempty"`
	Approval    ApprovalSpec `json:"approval,omitempty"`
}

type MethodSpec = OperationSpec

type Request struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input,omitempty"`
	TimeoutMS int64          `json:"timeout_ms,omitempty"`
}

type Result struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	OK      bool           `json:"ok"`
	Output  map[string]any `json:"output,omitempty"`
	Summary string         `json:"summary,omitempty"`
	Error   string         `json:"error,omitempty"`
}

type StartRequest struct {
	ActionID  uint64         `json:"action_id"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input,omitempty"`
	TimeoutMS int64          `json:"timeout_ms,omitempty"`
}

type ControlRequest struct {
	ActionID uint64         `json:"action_id"`
	Input    map[string]any `json:"input,omitempty"`
}

type State struct {
	ActionID  uint64         `json:"action_id"`
	Name      string         `json:"name"`
	RenderKey string         `json:"render_key,omitempty"`
	Status    Status         `json:"status"`
	Summary   string         `json:"summary,omitempty"`
	Snapshot  map[string]any `json:"snapshot,omitempty"`
	Result    map[string]any `json:"result,omitempty"`
	Error     string         `json:"error,omitempty"`
}

type Detached interface {
	Spec() Spec
	Start(ctx context.Context, req StartRequest) (State, error)
	Cancel(ctx context.Context, state State, req ControlRequest) (State, error)
	Update(ctx context.Context, state State, req ControlRequest) (State, error)
	Status(ctx context.Context, state State, req ControlRequest) (State, error)
	Render(state State) (action.Rendered, error)
}

type Executor interface {
	Spec() Spec
	Run(ctx context.Context, req Request, logf func(delta string)) (Result, error)
}

type ApprovalAware interface {
	ApprovalFor(action string, input map[string]any, state *State) ApprovalSpec
}

type NetworkAware interface {
	RequiresNetwork(action string, input map[string]any) bool
}

type Registry struct {
	mu    sync.RWMutex
	tools map[string]Detached
}

func NewRegistry() *Registry {
	return &Registry{tools: map[string]Detached{}}
}

func (r *Registry) Register(t any) error {
	if t == nil {
		return fmt.Errorf("tool is nil")
	}
	var detached Detached
	switch v := t.(type) {
	case Detached:
		detached = v
	case Executor:
		detached = detachedCompat{exec: v}
	default:
		return fmt.Errorf("tool %T does not implement Detached or Executor", t)
	}
	s := detached.Spec()
	if s.Name == "" {
		return fmt.Errorf("tool spec name is empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[s.Name]; exists {
		return fmt.Errorf("tool %q already registered", s.Name)
	}
	r.tools[s.Name] = detached
	return nil
}

func (r *Registry) Get(name string) (Detached, bool) {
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

func CloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func MergeRenderedOutput(name string, current, incoming map[string]any) map[string]any {
	switch strings.TrimSpace(strings.ToLower(name)) {
	case "filesystem":
		return mergeFilesystemRenderedOutput(current, incoming)
	default:
		return CloneMap(incoming)
	}
}

func RunDetached(d Detached, ctx context.Context, req Request) (Result, error) {
	if d == nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "tool is nil"}, nil
	}
	state, err := d.Start(ctx, StartRequest{
		ActionID:  parseActionID(req.ID),
		Name:      req.Name,
		Input:     CloneMap(req.Input),
		TimeoutMS: req.TimeoutMS,
	})
	if err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, err
	}
	rendered, renderErr := d.Render(state)
	if renderErr != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: renderErr.Error()}, renderErr
	}
	ok := state.Status != StatusErrored && state.Status != StatusTimedOut
	return Result{
		ID:      req.ID,
		Name:    req.Name,
		OK:      ok,
		Output:  rendered.Output,
		Summary: rendered.Summary,
		Error:   state.Error,
	}, nil
}

type detachedCompat struct {
	exec Executor
}

func (d detachedCompat) Spec() Spec {
	return d.exec.Spec()
}

func (d detachedCompat) Start(ctx context.Context, req StartRequest) (State, error) {
	res, err := d.exec.Run(ctx, Request{
		ID:        firstNonEmpty(formatActionID(req.ActionID), req.Name),
		Name:      req.Name,
		Input:     CloneMap(req.Input),
		TimeoutMS: req.TimeoutMS,
	}, nil)
	state := State{
		ActionID:  req.ActionID,
		Name:      req.Name,
		RenderKey: req.Name,
		Summary:   res.Summary,
		Result:    CloneMap(res.Output),
		Snapshot:  CloneMap(res.Output),
		Error:     res.Error,
	}
	if res.OK {
		state.Status = StatusCompleted
	} else {
		state.Status = StatusErrored
	}
	return state, err
}

func (d detachedCompat) Cancel(_ context.Context, state State, _ ControlRequest) (State, error) {
	state.Status = StatusCancelled
	return state, nil
}

func (d detachedCompat) Update(_ context.Context, state State, _ ControlRequest) (State, error) {
	return state, nil
}

func (d detachedCompat) Status(_ context.Context, state State, _ ControlRequest) (State, error) {
	return state, nil
}

func (d detachedCompat) Render(state State) (action.Rendered, error) {
	return action.Rendered{
		ActionID:  state.ActionID,
		RenderKey: state.RenderKey,
		Summary:   state.Summary,
		Display:   "",
		Output:    CloneMap(state.Snapshot),
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func parseActionID(s string) uint64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	var id uint64
	_, _ = fmt.Sscanf(s, "%d", &id)
	return id
}

func formatActionID(id uint64) string {
	if id == 0 {
		return ""
	}
	return fmt.Sprintf("%d", id)
}

func numberToInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case float32:
		return int(n), float32(int(n)) == n
	case float64:
		return int(n), float64(int(n)) == n
	default:
		return 0, false
	}
}

func int64FromAny(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func stringSliceFromAny(v any) []string {
	switch raw := v.(type) {
	case []string:
		return append([]string(nil), raw...)
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func lineSliceFromAny(v any) []map[string]any {
	switch raw := v.(type) {
	case []map[string]any:
		return append([]map[string]any(nil), raw...)
	case []any:
		out := make([]map[string]any, 0, len(raw))
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}
