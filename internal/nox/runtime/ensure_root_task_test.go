package runtime_test

import (
	"context"
	"os"
	"testing"
)

func TestEnsureRootTask_CreatesWhenEmpty(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: os.DevNull})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	id, created, err := rt.EnsureRootTask(context.Background(), "")
	if err != nil {
		t.Fatalf("EnsureRootTask: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true")
	}
	if id == 0 {
		t.Fatalf("expected non-zero task id")
	}

	snap := rt.Snapshot()
	if len(snap.Graph.Tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(snap.Graph.Tasks))
	}
	task := snap.Graph.Tasks[id]
	if task == nil {
		t.Fatalf("expected task %d to exist", id)
	}
	if task.Summary != defaultRootTaskSummaryForTest() {
		t.Fatalf("expected summary %q, got %q", defaultRootTaskSummaryForTest(), task.Summary)
	}
}

func TestEnsureRootTask_NoOpWhenNotEmpty(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: os.DevNull})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	if _, err := rt.CreateTask(context.Background(), "already", nil); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	id, created, err := rt.EnsureRootTask(context.Background(), "root")
	if err != nil {
		t.Fatalf("EnsureRootTask: %v", err)
	}
	if created {
		t.Fatalf("expected created=false")
	}
	if id != 0 {
		t.Fatalf("expected id=0 on no-op, got %d", id)
	}

	snap := rt.Snapshot()
	if len(snap.Graph.Tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(snap.Graph.Tasks))
	}
}
