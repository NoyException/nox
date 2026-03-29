package runtime_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntime_ReplaySnapshotPreservesSessionOrderFromLatestUserInput(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), ".nox", "events.jsonl")

	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	sid1, err := rt1.CreateWorkerSession(ctx, "one", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession 1: %v", err)
	}
	sid2, err := rt1.CreateWorkerSession(ctx, "two", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession 2: %v", err)
	}
	sid3, err := rt1.CreateWorkerSession(ctx, "three", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession 3: %v", err)
	}

	if err := rt1.SaySession(ctx, sid2, "touch session 2"); err != nil {
		t.Fatalf("SaySession sid2: %v", err)
	}
	if err := rt1.SaySession(ctx, sid1, "touch session 1"); err != nil {
		t.Fatalf("SaySession sid1: %v", err)
	}
	if err := rt1.CheckSession(ctx, sid2); err != nil {
		t.Fatalf("CheckSession sid2: %v", err)
	}

	if err := rt1.Close(); err != nil {
		t.Fatalf("Close first runtime: %v", err)
	}

	for _, sid := range []uint64{uint64(sid1), uint64(sid2), uint64(sid3)} {
		eventsPath := filepath.Join(filepath.Dir(logPath), "sessions", fmt.Sprintf("%d", sid), "events.jsonl")
		if err := os.Remove(eventsPath); err != nil && !os.IsNotExist(err) {
			t.Fatalf("Remove session events for %d: %v", sid, err)
		}
	}
	if err := os.Remove(logPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("Remove main log: %v", err)
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	defer func() { _ = rt2.Close() }()

	if _, err := rt2.Replay(ctx, logPath); err != nil {
		t.Fatalf("Replay: %v", err)
	}

	order := rt2.Overview().SessionOrder
	if len(order) != 3 {
		t.Fatalf("len(SessionOrder)=%d want 3", len(order))
	}
	if order[0] != sid2 || order[1] != sid1 || order[2] != sid3 {
		t.Fatalf("SessionOrder=%v want [%d %d %d]", order, sid2, sid1, sid3)
	}
}
