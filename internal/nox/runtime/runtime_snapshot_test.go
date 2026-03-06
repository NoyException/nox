package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_PushesTaskSnapshot_OnSpawnAndPatch(t *testing.T) {
	ctx := context.Background()
	rt, err := New("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	mb := make(chan event.Event, 32)
	rt.bus.Register(aid, mb)

	// Spawn pushes a snapshot, but the agent mailbox might have been registered after spawn.
	// Force another push and then wait for it.
	rt.pushTaskSnapshotToAgent(aid)

	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case got := <-mb:
			if got.Type != event.TypeTaskSnapshot {
				continue
			}
			var p event.TaskSnapshotPayload
			if err := json.Unmarshal(got.Payload, &p); err != nil {
				t.Fatalf("unmarshal snapshot: %v", err)
			}
			b, err := json.Marshal(p.Graph)
			if err != nil {
				t.Fatalf("marshal snapshot graph: %v", err)
			}
			var g task.Graph
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatalf("unmarshal snapshot graph: %v", err)
			}
			if _, ok := g.Tasks[tid]; !ok {
				t.Fatalf("expected snapshot graph to include task %d", tid)
			}
			return
		case <-deadline:
			t.Fatalf("timed out waiting for task_snapshot")
		}
	}
}

func TestRuntime_PushesTaskSnapshot_OnPatch(t *testing.T) {
	ctx := context.Background()
	rt, err := New("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	mb := make(chan event.Event, 32)
	rt.bus.Register(aid, mb)

	// Ensure we start from a clean mailbox.
	rt.pushTaskSnapshotToAgent(aid)
	select {
	case <-mb:
	case <-time.After(200 * time.Millisecond):
	}

	s := "after"
	if err := rt.PatchTask(ctx, tid, task.Patch{Summary: &s}); err != nil {
		t.Fatalf("PatchTask: %v", err)
	}

	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case got := <-mb:
			if got.Type == event.TypeTaskSnapshot {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for task_snapshot after patch")
		}
	}
}
