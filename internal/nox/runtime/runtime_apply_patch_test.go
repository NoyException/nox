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
	for time.Now().Before(deadline) {
		snap, ok := rt.AgentLocalContextSnapshot(aid)
		if ok && len(snap.ActionResults) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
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
	for _, e := range evts {
		if e.Type != event.TypePermissionRequested {
			continue
		}
		var p event.PermissionRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode permission request payload: %v", err)
		}
		if p.Tool == "apply_patch" && p.ActionID != 0 {
			requested = true
			break
		}
	}
	if !requested {
		t.Fatalf("expected apply_patch to emit %s when scope is insufficient", event.TypePermissionRequested)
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
