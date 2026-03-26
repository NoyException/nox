package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_ReplayThenContinue_AppendsNewEventsAndKeepsIDsMonotonic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	log1 := filepath.Join(dir, "events1.jsonl")
	log2 := filepath.Join(dir, "events2.jsonl")

	rt1, err := newRuntimeForTest(log1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt1.Close() }()

	a, err := rt1.CreateWorkerSession(ctx, "A", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt1.CreateWorkerSession(ctx, "B", []session.ID{a})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		_ = rt1.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	_ = rt1.Close()

	rt2, err := newRuntimeForTest(log2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt2.Close() }()

	if _, err := rt2.Replay(ctx, log1); err != nil {
		t.Fatal(err)
	}

	// Create another session after replay; ID should be >2 (monotonic).
	c, err := rt2.CreateWorkerSession(ctx, "C", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c <= 2 {
		t.Fatalf("expected session id > 2 after replay, got %d", c)
	}

	for i := 0; i < 3; i++ {
		_ = rt2.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	_ = rt2.Close()

	// Replay the continuation log and ensure session C exists.
	rt3, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt3.Close() }()

	s3, err := rt3.Replay(ctx, log2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s3.Graph.Get(c); !ok {
		t.Fatalf("expected replay of continuation log to include session %d", c)
	}
}

func TestRuntime_Replay_FallsBackToPerSessionLogsWithoutGlobalLogOrIndex(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt1.Close() }()

	a, err := rt1.CreateWorkerSession(ctx, "A", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt1.CreateWorkerSession(ctx, "B", []session.ID{a})
	if err != nil {
		t.Fatal(err)
	}
	_ = rt1.Close()

	sessionRoot := persist.SessionStateRoot(logPath)
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(sessionRoot, "index.json")); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt2.Close() }()

	replayed, err := rt2.Replay(ctx, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := replayed.Graph.Get(a); !ok {
		t.Fatalf("expected replay to include session %d from per-session logs", a)
	}
	if _, ok := replayed.Graph.Get(b); !ok {
		t.Fatalf("expected replay to include session %d from per-session logs", b)
	}
}
