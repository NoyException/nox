package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_ApplyPatch_WritesWorkspaceFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\nkeep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	act := action.NewApplyPatchAction(`*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
 keep
*** Add File: bar.txt
+hello
*** End Patch`)
	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, act); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	var snap agent.LocalContext
	var ok bool
	for time.Now().Before(deadline) {
		snap, ok = rt.AgentLocalContextSnapshot(aid)
		if ok && containsActionEventSubstring(snap.FlattenActionEvents(), agent.ActionEventKindResult, "apply_patch success") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("expected agent local context for %d", aid)
	}
	if !containsActionEventSubstring(snap.FlattenActionEvents(), agent.ActionEventKindResult, "apply_patch success") {
		t.Fatalf("expected apply_patch success result event, got %#v", snap.FlattenActionEvents())
	}

	data, err := os.ReadFile(filepath.Join(root, "foo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new\nkeep\n" {
		t.Fatalf("foo.txt=%q", string(data))
	}
	data, err = os.ReadFile(filepath.Join(root, "bar.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello\n" {
		t.Fatalf("bar.txt=%q", string(data))
	}
}

func TestRuntime_ApplyPatch_EmitsStructuredSuccessOutput(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\nkeep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root, LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	patch := `*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
 keep
*** Add File: bar.txt
+hello
*** End Patch`
	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, action.NewApplyPatchAction(patch)); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind != string(action.KindApplyPatch) || p.Status != "completed" {
			continue
		}
		files, ok := p.Output["files"].([]any)
		if !ok || len(files) != 2 || files[0] != "foo.txt" || files[1] != "bar.txt" {
			t.Fatalf("expected modified files in output, got %#v", p.Output["files"])
		}
		diff, _ := p.Output["diff"].(string)
		if strings.TrimSpace(diff) != strings.TrimSpace(patch) {
			t.Fatalf("diff=%q want patch=%q", diff, patch)
		}
		return
	}
	t.Fatal("expected apply_patch action_progress event")
}

func TestRuntime_ApplyPatch_EmitsFailureLocationOutput(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("intro\nalpha\nbeta\ngamma\nomega\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root, LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, action.NewApplyPatchAction(`*** Begin Patch
*** Update File: foo.txt
@@
 alpha
 beta
-delta
+theta
*** End Patch`)); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind != string(action.KindApplyPatch) || p.Status != "errored" {
			continue
		}
		results, ok := p.Output["results"].([]any)
		if !ok || len(results) != 1 {
			t.Fatalf("expected one apply_patch result, got %#v", p.Output["results"])
		}
		first, ok := results[0].(map[string]any)
		if !ok {
			t.Fatalf("expected structured result entry, got %#v", results[0])
		}
		path, _ := first["path"].(string)
		if path != "foo.txt" {
			t.Fatalf("expected result.path=foo.txt, got %#v", first["path"])
		}
		errText, _ := first["err"].(string)
		if !strings.Contains(errText, "Hunk 1: failed") {
			t.Fatalf("expected detailed hunk failure, got %#v", first["err"])
		}
		return
	}
	t.Fatal("expected apply_patch error action_progress event")
}

func TestRuntime_ApplyPatch_PartialFailureStillReportsAppliedFiles(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(filepath.Join(root, "good.txt"), []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.txt"), []byte("intro\nomega\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root, LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	patch := `*** Begin Patch
*** Update File: good.txt
@@
 alpha
-beta
+done
*** Update File: bad.txt
@@
-missing
+theta
*** End Patch`
	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, action.NewApplyPatchAction(patch)); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind != string(action.KindApplyPatch) || p.Status != "errored" {
			continue
		}
		files, ok := p.Output["files"].([]any)
		if !ok || len(files) != 1 || files[0] != "good.txt" {
			t.Fatalf("expected successful file to remain in errored output, got %#v", p.Output["files"])
		}
		results, ok := p.Output["results"].([]any)
		if !ok || len(results) != 2 {
			t.Fatalf("expected two structured results, got %#v", p.Output["results"])
		}
		return
	}
	t.Fatal("expected apply_patch partial failure action_progress event")
}

func TestRuntime_ApplyPatch_InvalidPatchStillReturnsTopLevelError(t *testing.T) {
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root, LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, action.NewApplyPatchAction(`*** Update File: foo.txt
@@
-old
+new
*** End Patch`)); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind != string(action.KindApplyPatch) || p.Status != "errored" {
			continue
		}
		if !strings.Contains(p.Summary, "missing *** Begin Patch") {
			t.Fatalf("expected top-level parse error in summary, got %q", p.Summary)
		}
		return
	}
	t.Fatal("expected apply_patch parse failure action_progress event")
}

func TestRuntime_ApplyPatch_RequestsPermissionInsteadOfImmediateFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRO,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	act := action.NewApplyPatchAction(`*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
*** End Patch`)
	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, act); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	var snap agent.LocalContext
	var ok bool
	for time.Now().Before(deadline) {
		snap, ok = rt.AgentLocalContextSnapshot(aid)
		if ok && !containsActionEventSubstring(snap.FlattenActionEvents(), agent.ActionEventKindResult, "permission denied") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("expected agent local context for %d", aid)
	}
	if containsActionEventSubstring(snap.FlattenActionEvents(), agent.ActionEventKindResult, "permission denied") {
		t.Fatalf("expected apply_patch permission shortage to request approval instead of immediate failure, got events=%v", snap.FlattenActionEvents())
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var requested bool
	var denied bool
	var target string
	var cwd string
	for _, e := range evts {
		if e.Type == event.TypePermissionDenied {
			denied = true
		}
		if e.Type != event.TypeUserApprovalRequested {
			continue
		}
		var p event.UserApprovalRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode approval request payload: %v", err)
		}
		if p.Tool == "apply_patch" && p.ActionID != 0 {
			requested = true
			target = p.Target
			if raw, ok := p.Input["cwd"].(string); ok {
				cwd = raw
			}
			break
		}
	}
	if !requested {
		t.Fatalf("expected apply_patch to emit %s when scope is insufficient", event.TypeUserApprovalRequested)
	}
	if denied {
		t.Fatalf("apply_patch scope shortage should request permission, not emit %s", event.TypePermissionDenied)
	}
	if target != "supervisor" {
		t.Fatalf("permission target = %q, want supervisor for apply_patch permission requests", target)
	}
	if cwd != root {
		t.Fatalf("approval input cwd = %q, want %q", cwd, root)
	}
}

func TestRuntime_ApplyPatch_RequestTargetsDirectSupervisorWhenParentScopeAllows(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	parentID, err := rt.CreateWorkerSession(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, parentID, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}

	childID, err := rt.CreateChildSession(ctx, parentID, "child", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, childID, session.Patch{
		Scope: &session.Scope{
			Paths:   []string{"."},
			Perms:   session.ScopeRO,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}
	childAID, err := rt.SpawnAgent(ctx, childID)
	if err != nil {
		t.Fatal(err)
	}

	act := action.NewApplyPatchAction(`*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
*** End Patch`)
	if err := rt.HandleAction(ctx, agent.AgentID(childAID), childID, act); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type != event.TypeUserApprovalRequested {
			continue
		}
		var p event.UserApprovalRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode approval request payload: %v", err)
		}
		if p.Tool == "apply_patch" && p.ActionID != 0 {
			if p.Target != "supervisor" {
				t.Fatalf("permission target = %q, want supervisor when direct parent scope covers request", p.Target)
			}
			return
		}
	}
	t.Fatalf("expected apply_patch to emit %s", event.TypeUserApprovalRequested)
}

func TestRuntime_ApproveAll_ApprovesMixedApplyPatchAndTerminalRequests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	ctx := context.Background()
	tid, err := rt.CreateWorkerSession(ctx, "mixed approvals", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, action.NewApplyPatchAction(`*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
*** End Patch`)); err != nil {
		t.Fatalf("apply_patch HandleAction: %v", err)
	}
	if err := rt.HandleAction(ctx, agent.AgentID(aid), tid, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      "Write-Output boot",
	})); err != nil {
		t.Fatalf("terminal HandleAction: %v", err)
	}

	if err := rt.ApproveUserTool(ctx, tid, 0, "approve all pending"); err != nil {
		t.Fatalf("ApproveUserTool(all): %v", err)
	}

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(root, "foo.txt"))
		if err == nil && string(data) == "new\n" {
			if _, ok := rt.DetachedActionRecord(2); ok {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	data, err := os.ReadFile(filepath.Join(root, "foo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new\n" {
		t.Fatalf("foo.txt=%q, want patched content after APPROVE ALL", string(data))
	}
	if _, ok := rt.DetachedActionRecord(2); !ok {
		t.Fatalf("expected terminal detached action after APPROVE ALL")
	}
}

func containsActionEventSubstring(items []agent.ActionEventEntry, kind agent.ActionEventKind, needle string) bool {
	for _, item := range items {
		if item.EventKind == kind && strings.Contains(item.Summary, needle) {
			return true
		}
	}
	return false
}
