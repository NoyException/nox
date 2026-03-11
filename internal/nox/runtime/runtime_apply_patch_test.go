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
	"github.com/nox/internal/nox/task"
)

func TestRuntime_ApplyPatch_WritesWorkspaceFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\nkeep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	ctx := context.Background()
	tid, err := rt.CreateTask(ctx, "patch files", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchTask(ctx, tid, task.Patch{
		Scope: &task.Scope{
			Paths:   []string{"."},
			Perms:   task.ScopeRW,
			Network: task.NetworkDeny,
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
	var sawReadRange bool
	for time.Now().Before(deadline) {
		snap, ok = rt.AgentLocalContextSnapshot(aid)
		if ok && len(snap.ActionResults) > 0 {
			for _, entry := range snap.ActionResults {
				if strings.Contains(entry, "apply_patch success") {
					for _, detached := range snap.DetachedActions {
						if detached.Name != "filesystem" || detached.Status != "completed" {
							continue
						}
						method, _ := detached.Output["method"].(string)
						if method != "read_range" {
							continue
						}
						if strings.Contains(detached.Display, "path: foo.txt") && strings.Contains(detached.Display, "1|new") && strings.Contains(detached.Display, "2|keep") {
							sawReadRange = true
							break
						}
					}
				}
			}
		}
		if ok && len(snap.ActionResults) > 0 && sawReadRange {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("expected agent local context for %d", aid)
	}
	if !containsActionLogSubstring(snap.ActionResults, "apply_patch success") {
		t.Fatalf("expected apply_patch success result, got %#v", snap.ActionResults)
	}
	for _, detached := range snap.DetachedActions {
		if detached.Kind == string(action.KindApplyPatch) {
			t.Fatalf("apply_patch should not be stored in detached snapshots, got %#v", snap.DetachedActions)
		}
	}
	if !sawReadRange {
		t.Fatalf("expected follow-up filesystem.read_range snapshot, got %#v", snap.DetachedActions)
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

func TestRuntime_ApplyPatch_RequestsPermissionInsteadOfImmediateFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	ctx := context.Background()
	tid, err := rt.CreateTask(ctx, "patch files", nil)
	if err != nil {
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
		if ok && !containsActionLogSubstring(snap.ActionErrors, "permission denied") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("expected agent local context for %d", aid)
	}
	if containsActionLogSubstring(snap.ActionErrors, "permission denied") {
		t.Fatalf("expected apply_patch permission shortage to request approval instead of immediate failure, got errors=%v", snap.ActionErrors)
	}

	_ = rt.Close()
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var requested bool
	var denied bool
	var target string
	for _, e := range evts {
		if e.Type == event.TypePermissionDenied {
			denied = true
		}
		if e.Type != event.TypePermissionRequested {
			continue
		}
		var p event.PermissionRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode permission request payload: %v", err)
		}
		if p.Tool == "apply_patch" && p.ActionID != 0 {
			requested = true
			target = p.Target
			break
		}
	}
	if !requested {
		t.Fatalf("expected apply_patch to emit %s when scope is insufficient", event.TypePermissionRequested)
	}
	if denied {
		t.Fatalf("apply_patch scope shortage should request permission, not emit %s", event.TypePermissionDenied)
	}
	if target != "supervisor" {
		t.Fatalf("permission target = %q, want supervisor for apply_patch permission requests", target)
	}
}

func TestRuntime_ApplyPatch_RequestTargetsDirectSupervisorWhenParentScopeAllows(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	ctx := context.Background()
	parentID, err := rt.CreateTask(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchTask(ctx, parentID, task.Patch{
		Scope: &task.Scope{
			Paths:   []string{"."},
			Perms:   task.ScopeRW,
			Network: task.NetworkDeny,
		},
	}); err != nil {
		t.Fatal(err)
	}

	childID, err := rt.CreateChildTask(ctx, parentID, "child", nil, false)
	if err != nil {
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

	_ = rt.Close()
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type != event.TypePermissionRequested {
			continue
		}
		var p event.PermissionRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode permission request payload: %v", err)
		}
		if p.Tool == "apply_patch" && p.ActionID != 0 {
			if p.Target != "supervisor" {
				t.Fatalf("permission target = %q, want supervisor when direct parent scope covers request", p.Target)
			}
			return
		}
	}
	t.Fatalf("expected apply_patch to emit %s", event.TypePermissionRequested)
}

func TestRuntime_ApproveAll_ApprovesMixedApplyPatchAndTerminalRequests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	ctx := context.Background()
	tid, err := rt.CreateTask(ctx, "mixed approvals", nil)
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

func containsActionLogSubstring(lines []string, needle string) bool {
	for _, line := range lines {
		if strings.Contains(line, needle) {
			return true
		}
	}
	return false
}
