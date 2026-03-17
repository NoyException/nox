package toolhandler

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

type delayedEmptyRenderTool struct {
	startDelay time.Duration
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

func TestGraceAsync_DoesNotEmitEmptyRunningSnapshot(t *testing.T) {
	var mu sync.Mutex
	delivered := make([]event.Event, 0, 4)
	inv := protocol.Invocation{
		Events: protocol.EventSink{
			Emit: func(_ context.Context, typ, actor string, taskID *task.TaskID, agentID *agent.AgentID, payload any) (event.Event, error) {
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
		TaskID:          1,
		ActionID:        1,
		Action:          action.Action{Kind: action.KindFilesystem},
		Spec: action.Spec{
			Kind:          action.KindFilesystem,
			ExecutionMode: action.ExecutionGraceAsync,
			Visibility:    action.VisibilityAttached,
			ClosePolicy:   action.ClosePolicyManual,
		},
	}
	inv.DetachedActions.Store(protocol.DetachedActionRecord{
		ActionID:  1,
		Kind:      action.KindFilesystem,
		Spec:      inv.Spec,
		TaskID:    1,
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

	runGraceAsyncDetachedToolStart(context.Background(), context.Background(), inv, delayedEmptyRenderTool{startDelay: 120 * time.Millisecond}, detachedStartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input:    map[string]any{"method": "pin"},
	}, time.Second, 50*time.Millisecond)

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

func TestPatchPermissionRequestIncludesTargetPathsInReason(t *testing.T) {
	scope := task.Scope{Paths: []string{"."}, Perms: task.ScopeRO, Network: task.NetworkDeny}

	requested, reason, needs := patchPermissionRequest("D:/repo", scope, []string{"foo.txt", "bar.txt"})
	if !needs {
		t.Fatal("expected permission request")
	}
	if requested.Perms != task.ScopeRW {
		t.Fatalf("requested perms = %q, want rw", requested.Perms)
	}
	if reason != "write access denied by scope for foo.txt, bar.txt" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestPatchPermissionRequestTreatsVCSPathsAsOutsideDefaultScope(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	scope := task.Scope{Paths: []string{"."}, Perms: task.ScopeRW, Network: task.NetworkDeny}

	requested, reason, needs := patchPermissionRequest(root, scope, []string{".git/config"})
	if !needs {
		t.Fatal("expected permission request for VCS path")
	}
	if len(requested.Paths) != 2 || requested.Paths[1] != ".git/config" {
		t.Fatalf("requested paths = %#v", requested.Paths)
	}
	if reason != "target path outside current scope: .git/config" {
		t.Fatalf("reason = %q", reason)
	}
}
