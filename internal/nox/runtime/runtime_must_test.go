package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"github.com/nox/internal/nox/tool"
)

type mustTestNetworkTool struct{}

func (mustTestNetworkTool) Spec() tool.Spec {
	return tool.Spec{Name: "remote_fetch", Description: "test-only network tool"}
}

func (mustTestNetworkTool) Run(ctx context.Context, req tool.Request, logf func(delta string)) (tool.Result, error) {
	if logf != nil {
		logf("remote fetch executed")
	}
	return tool.Result{ID: req.ID, Name: req.Name, OK: true, Summary: "remote fetch ok"}, nil
}

type mustTestFailingTool struct{}

func (mustTestFailingTool) Spec() tool.Spec {
	return tool.Spec{Name: "fail_with_result", Description: "test-only tool that returns OK=false with an Error string"}
}

func (mustTestFailingTool) Run(ctx context.Context, req tool.Request, logf func(delta string)) (tool.Result, error) {
	if logf != nil {
		logf("internal progress before failure")
	}
	return tool.Result{ID: req.ID, Name: req.Name, OK: false, Error: "synthetic tool-side failure"}, nil
}

func TestRuntime_MUST1_TaskTransitionsToRunningOnSpawn(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}

	got, _ := rt.store.Graph.Get(tid)
	if got.Status != task.StatusRunning {
		t.Fatalf("expected running after spawn, got %s", got.Status)
	}
}

func TestRuntime_MUST2_SpawnIsIdempotent_NoDuplicateAgents(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}

	a1, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if a1 != a2 {
		t.Fatalf("expected same agent id for idempotent spawn, got %d and %d", a1, a2)
	}
}

func TestRuntime_MUST3_ToolAction_IsNonBlocking(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	// Create and spawn two tasks.
	t1, _ := rt.CreateTask(ctx, "tool task", nil)
	a1, _ := rt.SpawnAgent(ctx, t1)

	t2, _ := rt.CreateTask(ctx, "other task", nil)
	_, _ = rt.SpawnAgent(ctx, t2)

	start := time.Now()
	_ = rt.handleAction(ctx, a1, t1, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "sleep", Input: map[string]any{"ms": float64(1500)}}})
	elapsed := time.Since(start)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected ToolAction dispatch to be non-blocking, took %s", elapsed)
	}
}

func TestRuntime_MUST4_PermissionQueue_BlockThenGrantUnblocksAndResumesTool(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()
	if err := rt.tools.Register(mustTestNetworkTool{}); err != nil {
		t.Fatalf("register network tool: %v", err)
	}

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	// Trigger permission denied via a network-requiring ToolAction (network denied by default in CreateTask).
	_ = rt.handleAction(ctx, aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "remote_fetch", Input: map[string]any{"url": "https://example.test"}}})

	st, _ := rt.store.Graph.Get(tid)
	if st.Status != task.StatusRunning {
		t.Fatalf("expected running to remain unchanged during permission wait, got %s", st.Status)
	}

	// Grant permission: allow network (MVP uses this as the gate).
	scope := st.Scope
	scope.Network = task.NetworkAllow
	if err := rt.GrantPermission(ctx, tid, aid, "ok", scope); err != nil {
		t.Fatalf("GrantPermission: %v", err)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if tt, _ := rt.store.Graph.Get(tid); tt.Status == task.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// After grant + unblock, task status should still be the lifecycle-running state.
	st2, _ := rt.store.Graph.Get(tid)
	if st2.Status != task.StatusRunning {
		t.Fatalf("expected running after grant, got %s", st2.Status)
	}

	_ = rt.Close() // release file lock on Windows
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	var hasReq, hasGrant bool
	for _, e := range evts {
		if e.Type == event.TypePermissionRequested {
			hasReq = true
		}
		if e.Type == event.TypePermissionGranted {
			hasGrant = true
		}
	}
	if !hasReq {
		t.Fatalf("expected %s event", event.TypePermissionRequested)
	}
	if !hasGrant {
		t.Fatalf("expected %s event", event.TypePermissionGranted)
	}
}

func TestRuntime_DangerousTerminalInputRequiresDirectUserApproval(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "terminal task", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.handleAction(ctx, aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "terminal", Input: map[string]any{}}}); err != nil {
		t.Fatalf("terminal create action: %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	if err := rt.handleAction(ctx, aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "terminal_input", Input: map[string]any{"pid": float64(1234), "text": "dir"}}}); err != nil {
		t.Fatalf("terminal_input action: %v", err)
	}
	st, _ := rt.store.Graph.Get(tid)
	if st.Status != task.StatusRunning {
		t.Fatalf("expected running while waiting for user approval, got %s", st.Status)
	}
	if err := rt.ApproveUserTool(ctx, tid, "ALL", "approved by user"); err != nil {
		t.Fatalf("ApproveUserTool: %v", err)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if tt, _ := rt.store.Graph.Get(tid); tt.Status == task.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st2, _ := rt.store.Graph.Get(tid)
	if st2.Status != task.StatusRunning {
		t.Fatalf("expected running after direct user approval, got %s", st2.Status)
	}
	_ = rt.Close()
	nevts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var hasReq, hasGrant, hasUnblock bool
	for _, e := range nevts {
		if e.Type == event.TypeUserApprovalRequested {
			hasReq = true
		}
		if e.Type == event.TypeUserApprovalGranted {
			hasGrant = true
		}
		if e.Type == event.TypeTaskUnblocked {
			hasUnblock = true
		}
	}
	if !hasReq || !hasGrant || !hasUnblock {
		t.Fatalf("expected direct user approval request+grant+unblock events, got req=%v grant=%v unblock=%v", hasReq, hasGrant, hasUnblock)
	}
}

func TestRuntime_DangerousTerminalInputRejectCarriesReason(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "terminal reject task", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.handleAction(ctx, aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "terminal_input", Input: map[string]any{"pid": float64(999), "text": "Remove-Item * -Recurse"}}}); err != nil {
		t.Fatalf("terminal_input action: %v", err)
	}
	if err := rt.RejectUserTool(ctx, tid, "ALL", "command is too risky"); err != nil {
		t.Fatalf("RejectUserTool: %v", err)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if tt, _ := rt.store.Graph.Get(tid); tt.Status == task.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st2, _ := rt.store.Graph.Get(tid)
	if st2.Status != task.StatusRunning {
		t.Fatalf("expected running after direct user rejection, got %s", st2.Status)
	}
	_ = rt.Close()
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var rejected, unblocked bool
	for _, e := range evts {
		if e.Type == event.TypeUserApprovalRejected {
			var p event.UserApprovalRejectedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode rejection payload: %v", err)
			}
			if p.Reason != "user rejected dangerous tool: command is too risky" {
				t.Fatalf("rejection reason = %q, want %q", p.Reason, "command is too risky")
			}
			rejected = true
		}
		if e.Type == event.TypeTaskUnblocked {
			unblocked = true
		}
	}
	if !rejected {
		t.Fatalf("expected %s event", event.TypeUserApprovalRejected)
	}
	if !unblocked {
		t.Fatalf("expected %s event", event.TypeTaskUnblocked)
	}
}

func TestRuntime_ToolSideFailedResultStoredInLocalContextActionLogs(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()
	if err := rt.tools.Register(mustTestFailingTool{}); err != nil {
		t.Fatalf("register failing tool: %v", err)
	}

	tid, err := rt.CreateTask(ctx, "tool-side failure", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.handleAction(ctx, aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "fail_with_result", Input: map[string]any{}}}); err != nil {
		t.Fatalf("fail_with_result action: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		rt.mu.Lock()
		agentObj, ok := rt.agentObjs[aid]
		rt.mu.Unlock()
		if ok {
			if a, ok := agentObj.(*agent.Agent); ok {
				snap := a.LocalContextSnapshot()
				foundResult := false
				for _, line := range snap.ActionResults {
					if strings.Contains(line, "synthetic tool-side failure") {
						foundResult = true
						break
					}
				}
				foundError := false
				for _, line := range snap.ActionErrors {
					if strings.Contains(line, "synthetic tool-side failure") {
						foundError = true
						break
					}
				}
				if foundResult {
					t.Fatalf("expected tool-side failure result payload to stay in ActionErrors, got results=%#v", snap.ActionResults)
				}
				if foundError {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	rt.mu.Lock()
	agentObj, _ := rt.agentObjs[aid]
	rt.mu.Unlock()
	if a, ok := agentObj.(*agent.Agent); ok {
		snap := a.LocalContextSnapshot()
		t.Fatalf("expected tool-side failure in ActionErrors, got results=%#v errors=%#v deltas=%#v", snap.ActionResults, snap.ActionErrors, snap.ActionDeltas)
	}
	t.Fatalf("agent %d not found", aid)
}
