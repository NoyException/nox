package runtime_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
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

func TestRuntime_RestoreSnapshotPreservesSessionOrderFromLatestUserInput(t *testing.T) {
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

	blockers, err := rt1.ForceExit(ctx, "persist order test cleanup")
	if err != nil {
		t.Fatalf("ForceExit first runtime: %v (blockers=%v)", err, blockers)
	}
	if len(blockers) != 0 {
		t.Fatalf("ForceExit blockers=%v want none", blockers)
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
	sort.Slice(records, func(i, j int) bool {
		return persist.SessionRecordSortLess(records[i], records[j])
	})
	gotRecordOrder := []session.ID{
		session.ID(records[0].SessionID),
		session.ID(records[1].SessionID),
		session.ID(records[2].SessionID),
	}
	wantOrder := []session.ID{sid3, sid2, sid1}
	for i := range wantOrder {
		if gotRecordOrder[i] != wantOrder[i] {
			t.Fatalf("record order=%v want=%v", gotRecordOrder, wantOrder)
		}
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	if _, err := rt2.Restore(ctx, logPath); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := len(rt2.Snapshot().Graph.Sessions); got != 3 {
		t.Fatalf("len(replayed sessions)=%d want 3", got)
	}
	order := rt2.Overview().SessionOrder
	if len(order) != 3 {
		t.Fatalf("len(SessionOrder)=%d want 3", len(order))
	}
	if order[0] != sid3 || order[1] != sid2 || order[2] != sid1 {
		t.Fatalf("SessionOrder=%v want [%d %d %d]", order, sid3, sid2, sid1)
	}
}

func TestRuntime_RestoreSnapshotPreservesSessionOrderFromLatestUserInput_StableAcrossRepeats(t *testing.T) {
	for i := 0; i < 20; i++ {
		t.Run(fmt.Sprintf("iter_%02d", i), func(t *testing.T) {
			TestRuntime_RestoreSnapshotPreservesSessionOrderFromLatestUserInput(t)
		})
	}
}

func TestRuntime_ForceExitPersistsBeforeReturning(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), ".nox", "events.jsonl")

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sid, err := rt.CreateWorkerSession(ctx, "close-settle", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if err := rt.SaySession(ctx, sid, "touch"); err != nil {
		t.Fatalf("SaySession: %v", err)
	}
	blockers, err := rt.ForceExit(ctx, "close-settle")
	if err != nil {
		t.Fatalf("ForceExit: %v (blockers=%v)", err, blockers)
	}
	if len(blockers) != 0 {
		t.Fatalf("ForceExit blockers=%v want none", blockers)
	}

	store := persist.NewSessionStoreFromLogPath(logPath)
	record, err := store.ReadSessionRecord(sid)
	if err != nil {
		t.Fatalf("ReadSessionRecord after force exit: %v", err)
	}
	if record.SessionID != uint64(sid) {
		t.Fatalf("record session_id=%d want %d", record.SessionID, sid)
	}
}
