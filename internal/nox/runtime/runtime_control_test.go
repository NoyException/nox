package runtime

import (
	"context"
	"os"
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_ControlPlane_SayStopKill_EventsAndState(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()
	f, err = os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		_ = f.Close()
	}

	t.Logf("events log: %s", logPath)

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	t.Log("created task")
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	t.Log("spawned agent")

	if err := rt.SayTask(ctx, tid, "hello"); err != nil {
		t.Fatalf("SayTask: %v", err)
	}
	t.Log("said")
	if err := rt.StopTask(ctx, tid, "stop"); err != nil {
		t.Fatalf("StopTask: %v", err)
	}
	t.Log("stopped")

	// After stop, task should be blocked (applied in-store via emit/apply).
	got, ok := rt.store.Graph.Get(tid)
	if !ok {
		t.Fatalf("missing task")
	}
	if got.Status != task.StatusBlocked {
		t.Fatalf("expected blocked after stop, got %s", got.Status)
	}

	if err := rt.KillTask(ctx, tid, "kill"); err != nil {
		t.Fatalf("KillTask: %v", err)
	}
	t.Log("killed")
	got, _ = rt.store.Graph.Get(tid)
	if got.Status != task.StatusDropped {
		t.Fatalf("expected dropped after kill, got %s", got.Status)
	}

	_ = rt.Close() // ensure file is closed before read on Windows

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	// Assert the key event types exist in order.
	var types []string
	for _, e := range evts {
		types = append(types, e.Type)
	}

	wantInOrder := []string{
		event.TypeTaskCreated,
		event.TypeAgentSpawned,
		event.TypeSayRequested,
		event.TypeSayDelivered,
		event.TypeStopRequested,
		event.TypeTaskBlocked,
		event.TypeStopApplied,
		event.TypeKillRequested,
		event.TypeTaskStatusChanged,
		event.TypeKillApplied,
	}

	idx := 0
	for _, typ := range types {
		if idx < len(wantInOrder) && typ == wantInOrder[idx] {
			idx++
		}
	}
	if idx != len(wantInOrder) {
		t.Fatalf("missing expected event sequence. got=%v want=%v", types, wantInOrder)
	}
}
