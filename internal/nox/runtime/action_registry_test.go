package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
)

func TestHandleAction_UsesActionRegistryForDispatch(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	rt.ReplaceActionRegistry(action.NewRegistry())
	err = rt.HandleAction(context.Background(), aid, tid, action.NewSayAction(0, "hello"))
	if err == nil {
		t.Fatal("expected unknown action kind error when spec is not registered")
	}
	if !strings.Contains(err.Error(), "unknown action kind") {
		t.Fatalf("error = %q, want unknown action kind", err)
	}
}

func TestHandleAction_DetachedToolLifecycleUsesManager(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	if err := rt.HandleAction(context.Background(), aid, tid, action.NewFilesystemAction(action.FilesystemPayload{
		Method:    "pin",
		Path:      "a.txt",
		StartLine: 1,
		LineCount: 2,
	})); err != nil {
		t.Fatalf("filesystem start: %v", err)
	}

	startActionID := uint64(1)
	deadline := time.Now().Add(250 * time.Millisecond)
	for time.Now().Before(deadline) {
		rec, ok := rt.DetachedActionRecord(startActionID)
		if ok {
			if rec.Name != "filesystem" {
				t.Fatalf("record name = %q, want filesystem", rec.Name)
			}
			goto recordReady
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("detached action record %d was not created", startActionID)

recordReady:
	if _, err := rt.RenderDetachedAction(context.Background(), startActionID); err != nil {
		t.Fatalf("render detached action: %v", err)
	}

	time.Sleep(25 * time.Millisecond)
	if _, _, err := rt.UpdateDetachedAction(context.Background(), startActionID, nil); err != nil {
		t.Fatalf("update detached action: %v", err)
	}

	rec, ok := rt.DetachedActionRecord(startActionID)
	if !ok {
		t.Fatalf("missing detached action record after update")
	}
	if rec.State.Status != "completed" {
		t.Fatalf("status = %q, want completed", rec.State.Status)
	}
	if !rec.Ended {
		t.Fatal("expected completed detached action to be marked ended")
	}
}

func TestHandleAction_FilesystemPinAcrossActionsUsesUnionForSameFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("line1\nline2\nline3\nline4\nline5\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	if err := rt.HandleAction(context.Background(), aid, tid, action.NewFilesystemAction(action.FilesystemPayload{
		Method:    "pin",
		Path:      "a.txt",
		StartLine: 1,
		LineCount: 2,
	})); err != nil {
		t.Fatalf("filesystem first read: %v", err)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		rendered, err := rt.RenderDetachedAction(context.Background(), 1)
		if err == nil && strings.Contains(rendered.Display, "1|line1") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewFilesystemAction(action.FilesystemPayload{
		Method:    "pin",
		Path:      "a.txt",
		StartLine: 4,
		LineCount: 2,
	})); err != nil {
		t.Fatalf("filesystem second read: %v", err)
	}

	var display string
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		rendered, err := rt.RenderDetachedAction(context.Background(), 2)
		if err == nil && strings.TrimSpace(rendered.Display) != "" {
			display = rendered.Display
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(display, "1|line1") || !strings.Contains(display, "2|line2") {
		t.Fatalf("display = %q, want first range preserved", display)
	}
	if !strings.Contains(display, "4|line4") || !strings.Contains(display, "5|line5") {
		t.Fatalf("display = %q, want second range present", display)
	}
	if !strings.Contains(display, "\n⋮\n") {
		t.Fatalf("display = %q, want gap marker", display)
	}
}
