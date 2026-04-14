package toolhandler

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	llmmock "github.com/nox/internal/nox/llm/mock"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/session"
)

type delayedEmptyRenderTool struct {
	startDelay time.Duration
}

type availabilityAwareTool struct {
	name          string
	startErr      error
	startState    tool.State
	availability  []tool.Availability
	availabilityN atomic.Int32
}

func (d delayedEmptyRenderTool) Spec() tool.Spec {
	return tool.Spec{Name: "fake"}
}

func (d delayedEmptyRenderTool) Start(ctx context.Context, req tool.StartRequest) (tool.State, error) {
	select {
	case <-time.After(d.startDelay):
	case <-ctx.Done():
		return tool.State{}, ctx.Err()
	}
	return tool.State{
		ActionID:  req.ActionID,
		Name:      req.Name,
		RenderKey: "fake:1",
		Status:    tool.StatusCompleted,
		Summary:   "done",
		Snapshot: map[string]any{
			"content": "done",
		},
	}, nil
}

func (d delayedEmptyRenderTool) Cancel(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (d delayedEmptyRenderTool) Update(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (d delayedEmptyRenderTool) Status(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (d delayedEmptyRenderTool) Render(state tool.State) (action.Rendered, error) {
	if state.Status == tool.StatusRunning {
		return action.Rendered{ActionID: state.ActionID, RenderKey: state.RenderKey, Summary: state.Summary, Display: ""}, nil
	}
	return action.Rendered{ActionID: state.ActionID, RenderKey: state.RenderKey, Summary: state.Summary, Display: "content:\ndone"}, nil
}

func (a *availabilityAwareTool) Spec() tool.Spec {
	return tool.Spec{Name: a.name}
}

func (a *availabilityAwareTool) Start(_ context.Context, req tool.StartRequest) (tool.State, error) {
	if a.startErr != nil {
		return tool.State{}, a.startErr
	}
	state := protocol.CloneToolState(a.startState)
	state.ActionID = req.ActionID
	state.Name = req.Name
	if state.RenderKey == "" {
		state.RenderKey = req.Name + ":1"
	}
	return state, nil
}

func (a *availabilityAwareTool) Cancel(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (a *availabilityAwareTool) Update(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (a *availabilityAwareTool) Status(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (a *availabilityAwareTool) Render(state tool.State) (action.Rendered, error) {
	return action.Rendered{ActionID: state.ActionID, RenderKey: state.RenderKey, Summary: state.Summary}, nil
}

func (a *availabilityAwareTool) Availability(_ context.Context) []tool.Availability {
	a.availabilityN.Add(1)
	return append([]tool.Availability(nil), a.availability...)
}

func TestAsyncStart_DoesNotEmitEmptyRunningSnapshot(t *testing.T) {
	var mu sync.Mutex
	delivered := make([]event.Event, 0, 4)
	inv := protocol.Invocation{
		Events: protocol.EventSink{
			Emit: func(_ context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
				return event.Event{Type: typ, Payload: event.MustMarshalPayload(payload)}, nil
			},
			DeliverAgent: func(_ agent.AgentID, evt event.Event) {
				mu.Lock()
				delivered = append(delivered, evt)
				mu.Unlock()
			},
		},
		DetachedActions: protocol.NewDetachedActionManager(),
		AgentID:         1,
		SessionID:       1,
		ActionID:        1,
		Action:          action.Action{Kind: action.KindFilesystem},
		Spec: action.Spec{
			Kind:          action.KindFilesystem,
			ExecutionMode: action.ExecutionAsync,
			Visibility:    action.VisibilityAttached,
			ClosePolicy:   action.ClosePolicyManual,
		},
	}
	inv.DetachedActions.Store(protocol.DetachedActionRecord{
		ActionID:  1,
		Kind:      action.KindFilesystem,
		Spec:      inv.Spec,
		SessionID: 1,
		AgentID:   1,
		Name:      "filesystem",
		Tool:      delayedEmptyRenderTool{startDelay: 120 * time.Millisecond},
		StartedAt: time.Now(),
		UpdatedAt: time.Now(),
		Timeout:   time.Second,
		State: tool.State{
			ActionID: 1,
			Name:     "filesystem",
			Status:   tool.StatusRunning,
			Summary:  "starting filesystem",
			Snapshot: map[string]any{"input": map[string]any{"method": "pin"}},
		},
	})

	runDetachedToolStart(inv, nil, delayedEmptyRenderTool{startDelay: 120 * time.Millisecond}, detachedStartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input:    map[string]any{"method": "pin"},
	}, time.Second)

	mu.Lock()
	defer mu.Unlock()
	progressCount := 0
	for _, evt := range delivered {
		if evt.Type != event.TypeActionProgress {
			continue
		}
		progressCount++
		var p event.ActionProgressPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if progressCount == 1 && p.Status == string(tool.StatusRunning) {
			t.Fatalf("unexpected empty running snapshot before completed result: %+v", p)
		}
	}
	if progressCount == 0 {
		t.Fatal("expected completed action_progress event")
	}
}

func TestRunDetachedToolStart_FailedFinalStateRefreshesAvailability(t *testing.T) {
	registry := tool.NewRegistry()
	fake := &availabilityAwareTool{
		name: "filesystem",
		startState: tool.State{
			Status:  tool.StatusErrored,
			Summary: "filesystem unavailable",
			Error:   "filesystem unavailable",
		},
		availability: []tool.Availability{
			{Name: "filesystem", Tool: "filesystem", Available: false, Summary: "filesystem unavailable"},
		},
	}
	if err := registry.Register(fake); err != nil {
		t.Fatal(err)
	}

	inv := protocol.Invocation{
		Events: protocol.EventSink{
			Emit: func(_ context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
				return event.Event{Type: typ, Payload: event.MustMarshalPayload(payload)}, nil
			},
			DeliverAgent: func(_ agent.AgentID, evt event.Event) {},
		},
		DetachedActions: protocol.NewDetachedActionManager(),
		AgentID:         1,
		SessionID:       1,
		ActionID:        1,
		Action:          action.Action{Kind: action.KindFilesystem},
		Spec: action.Spec{
			Kind:          action.KindFilesystem,
			ExecutionMode: action.ExecutionAsync,
			Visibility:    action.VisibilityAttached,
			ClosePolicy:   action.ClosePolicyManual,
		},
	}
	inv.DetachedActions.Store(protocol.DetachedActionRecord{
		ActionID:  1,
		Kind:      action.KindFilesystem,
		Spec:      inv.Spec,
		SessionID: 1,
		AgentID:   1,
		Name:      "filesystem",
		Tool:      fake,
		StartedAt: time.Now(),
		UpdatedAt: time.Now(),
		Timeout:   time.Second,
		State: tool.State{
			ActionID: 1,
			Name:     "filesystem",
			Status:   tool.StatusRunning,
			Summary:  "starting filesystem",
			Snapshot: map[string]any{"input": map[string]any{"method": "list"}},
		},
	})

	runDetachedToolStart(inv, registry, fake, detachedStartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input:    map[string]any{"method": "list"},
	}, time.Second)

	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		for _, item := range registry.AvailabilitySnapshot() {
			if item.Name == "filesystem" && !item.Available {
				if fake.availabilityN.Load() == 0 {
					t.Fatal("expected failed final state to refresh availability")
				}
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expected failed detached tool to update cached availability")
}

func TestPatchPermissionRequestIncludesTargetPathsInReason(t *testing.T) {
	scope := session.Scope{Paths: []string{"."}, Perms: session.ScopeRO, Network: session.NetworkDeny}

	requested, reason, needs := patchPermissionRequest("D:/repo", scope, []string{"foo.txt", "bar.txt"})
	if !needs {
		t.Fatal("expected permission request")
	}
	if requested.Perms != session.ScopeRW {
		t.Fatalf("requested perms = %q, want rw", requested.Perms)
	}
	if reason != "write access denied by scope for foo.txt, bar.txt" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestPatchPermissionRequestTreatsVCSPathsAsOutsideDefaultScope(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	scope := session.Scope{Paths: []string{"."}, Perms: session.ScopeRW, Network: session.NetworkDeny}

	requested, reason, needs := patchPermissionRequest(root, scope, []string{".git/config"})
	if !needs {
		t.Fatal("expected permission request for VCS path")
	}
	if len(requested.Paths) != 2 || requested.Paths[1] != ".git/config" {
		t.Fatalf("requested paths = %#v", requested.Paths)
	}
	if reason != "target path outside current scope" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestCodeMoveHandlerRequestsSupervisorPermissionOutsideScope(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	var emitted []event.Event
	cfg, err := noxconfig.DefaultRuntimeWithLogPath(filepath.Join(root, "events.jsonl")).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.WorkspaceRoot = root
	llms := llm.NewRegistry()
	_ = llms.Register("mock", llmmock.New(nil))
	bundle := NewDefaultToolBundle(cfg.Global)
	rt, err := runtime.NewWithConfig(cfg, runtime.Deps{
		ToolRegistry: bundle.Registry,
		ToolCleanup:  bundle.Cleanup,
		LLMRegistry:  llms,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	if err := os.MkdirAll(filepath.Join(root, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	tid, err := rt.CreateWorkerSession(context.Background(), "move test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(context.Background(), tid, session.Patch{Scope: &session.Scope{
		Paths:   []string{"subdir"},
		Perms:   session.ScopeRW,
		Network: session.NetworkDeny,
	}}); err != nil {
		t.Fatal(err)
	}

	h := codeMoveActionHandler{rt: rt}
	inv := protocol.Invocation{
		Events: protocol.EventSink{
			Emit: func(_ context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
				evt := event.Event{Type: typ, Payload: event.MustMarshalPayload(payload)}
				emitted = append(emitted, evt)
				return evt, nil
			},
			DeliverAgent: func(_ agent.AgentID, evt event.Event) {
				emitted = append(emitted, evt)
			},
		},
		AgentID:   1,
		SessionID: tid,
		ActionID:  7,
		Action:    action.NewCodeMoveAction("subdir/from.txt", "other/out.txt"),
		Spec: action.Spec{
			Kind:        action.KindCodeMove,
			Visibility:  action.VisibilityEphemeral,
			ClosePolicy: action.ClosePolicyManual,
		},
	}

	if err := h.Handle(context.Background(), inv); err != nil {
		t.Fatal(err)
	}

	found := false
	for _, evt := range emitted {
		if evt.Type != event.TypePermissionRequested {
			continue
		}
		var payload event.PermissionRequestedPayload
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal permission_requested: %v", err)
		}
		if payload.Tool != "code_move" {
			t.Fatalf("tool = %q", payload.Tool)
		}
		if !strings.Contains(payload.Reason, "target path outside current scope") {
			t.Fatalf("reason = %q", payload.Reason)
		}
		found = true
		break
	}
	if !found {
		t.Fatal("expected permission request event")
	}
}

func TestNetworkPermissionReasonIncludesURL(t *testing.T) {
	got := networkPermissionReason("web", map[string]any{
		"url": "https://example.com/docs",
	})
	if !strings.Contains(got, "https://example.com/docs") {
		t.Fatalf("reason = %q, want request URL", got)
	}
	if !strings.Contains(got, "network denied by scope") {
		t.Fatalf("reason = %q", got)
	}
}

func TestEmitTerminalCommandPreview_EmitsEphemeralFullCommand(t *testing.T) {
	var emitted []event.Event
	inv := protocol.Invocation{
		Events: protocol.EventSink{
			Emit: func(_ context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
				evt := event.Event{Type: typ, Payload: event.MustMarshalPayload(payload)}
				emitted = append(emitted, evt)
				return evt, nil
			},
			DeliverAgent: func(_ agent.AgentID, evt event.Event) {
				emitted = append(emitted, evt)
			},
		},
		AgentID:   1,
		SessionID: 2,
		ActionID:  3,
		Action:    action.Action{Kind: action.KindTerminal},
		Spec: action.Spec{
			Kind:        action.KindTerminal,
			Visibility:  action.VisibilityAttached,
			ClosePolicy: action.ClosePolicyManual,
		},
	}

	emitTerminalCommandPreview(context.Background(), inv, detachedStartRequest{
		ActionID:  3,
		Name:      "terminal",
		TimeoutMS: 30000,
		Input: map[string]any{
			"operation":     "exec",
			"terminal_type": "powershell.exe",
			"cmd":           "go",
			"args":          []string{"test", "./..."},
			"cwd":           "D:/Projects/Go/nox",
			"env_allowlist": []string{"PATH", "SystemRoot"},
		},
	})

	if len(emitted) == 0 {
		t.Fatal("expected preview event")
	}
	var payload event.ActionProgressPayload
	found := false
	for _, evt := range emitted {
		if evt.Type != event.TypeActionProgress {
			continue
		}
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		found = true
		break
	}
	if !found {
		t.Fatal("expected action_progress preview event")
	}
	if payload.Visibility != string(action.VisibilityEphemeral) {
		t.Fatalf("visibility=%q", payload.Visibility)
	}
	if payload.Output["preview_kind"] != "terminal_request" {
		t.Fatalf("output=%v", payload.Output)
	}
	if !strings.Contains(payload.Summary, "powershell.exe") || !strings.Contains(payload.Summary, "go test ./...") {
		t.Fatalf("summary=%q", payload.Summary)
	}
	if !strings.Contains(payload.Display, "cwd:\nD:/Projects/Go/nox") {
		t.Fatalf("display=%q", payload.Display)
	}
}
