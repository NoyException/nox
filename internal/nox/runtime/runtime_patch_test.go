package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nox/internal/nox/session"
)

func TestRuntime_PatchSession_WritesAppliedEventAndReplays(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "test_events_patch.jsonl")
	_ = os.Remove(logPath)
	defer os.Remove(logPath)

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "before", nil)
	if err != nil {
		t.Fatal(err)
	}

	s := "after"
	if err := rt.PatchSession(ctx, tid, session.Patch{Summary: &s}); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	replayed, err := rt2.Replay(ctx, logPath)
	if err != nil {
		t.Fatal(err)
	}

	got := replayed.Graph.Sessions[tid].Summary
	if got != "after" {
		t.Fatalf("expected summary 'after', got %q", got)
	}
}
