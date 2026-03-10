package runtime_test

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

	rt, err := newRuntimeForTest(logPath)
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

	// After stop, task should be aborted.
	got, ok := rt.TaskByID(tid)
	if !ok {
		t.Fatalf("missing task")
	}
	if got.Status != task.StatusAborted {
		t.Fatalf("expected aborted after stop, got %s", got.Status)
	}

	if err := rt.KillTask(ctx, tid, "kill"); err != nil {
		t.Fatalf("KillTask: %v", err)
	}
	t.Log("killed")
	got, _ = rt.TaskByID(tid)
	if got.Status != task.StatusAborted {
		t.Fatalf("expected aborted after kill, got %s", got.Status)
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
		event.TypeTaskStatusChanged,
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

func TestRuntime_SayTask_RevivesAbortedTaskWithoutRespawningAgent(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "revive", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.EmitEvent(ctx, event.TypeTaskStatusChanged, "test", &tid, &aid, event.TaskStatusChangedPayload{
		From: string(task.StatusRunning),
		To:   string(task.StatusAborted),
	}); err != nil {
		t.Fatal(err)
	}

	got, ok := rt.TaskByID(tid)
	if !ok || got.Status != task.StatusAborted {
		t.Fatalf("expected task to be aborted before SAY, got %+v ok=%v", got, ok)
	}

	if err := rt.SayTask(ctx, tid, ""); err != nil {
		t.Fatalf("SayTask: %v", err)
	}

	got, ok = rt.TaskByID(tid)
	if !ok || got.Status != task.StatusRunning {
		t.Fatalf("expected SAY to revive aborted task to running, got %+v ok=%v", got, ok)
	}

	aid2, ok := rt.AgentForTask(tid)
	if !ok || aid2 != aid {
		t.Fatalf("expected SAY revival to keep same agent binding, got aid=%d aid2=%d ok=%v", aid, aid2, ok)
	}
}
