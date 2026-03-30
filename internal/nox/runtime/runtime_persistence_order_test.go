package runtime_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nox/internal/nox/persist"
)

func removeFileEventually(t *testing.T, path string) {
	t.Helper()
	var lastErr error
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := os.Remove(path); err == nil || os.IsNotExist(err) {
			return
		} else {
			lastErr = err
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("remove %s: %v", path, lastErr)
}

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
		removeFileEventually(t, eventsPath)
	}
	removeFileEventually(t, logPath)

	store := persist.NewSessionStoreFromLogPath(logPath)
	records, err := store.ReadAllRecords()
	if err != nil {
		t.Fatalf("ReadAllRecords before reopen: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("len(ReadAllRecords before reopen)=%d want 3", len(records))
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	defer func() { _ = rt2.Close() }()

	if _, err := rt2.Replay(ctx, logPath); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if got := len(rt2.Snapshot().Graph.Sessions); got != 3 {
		t.Fatalf("len(replayed sessions)=%d want 3", got)
	}
	order := rt2.Overview().SessionOrder
	if len(order) != 3 {
		t.Fatalf("len(SessionOrder)=%d want 3", len(order))
	}
	if order[0] != sid2 || order[1] != sid1 || order[2] != sid3 {
		t.Fatalf("SessionOrder=%v want [%d %d %d]", order, sid2, sid1, sid3)
	}
}
