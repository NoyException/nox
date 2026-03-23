package runtime_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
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
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, readErr := event.ReadFile(logPath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		foundDelivered := false
		for _, e := range evts {
			if e.Type == event.TypeSayDelivered {
				foundDelivered = true
				break
			}
		}
		if foundDelivered {
			break
		}
		time.Sleep(10 * time.Millisecond)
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

func TestRuntime_ContinueTask_RevivesAbortedTaskWithoutRespawningAgent(t *testing.T) {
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

	if err := rt.StopTask(ctx, tid, "pause"); err != nil {
		t.Fatalf("StopTask: %v", err)
	}

	got, ok := rt.TaskByID(tid)
	if !ok || got.Status != task.StatusAborted {
		t.Fatalf("expected task to be aborted after STOP and before SAY, got %+v ok=%v", got, ok)
	}

	if err := rt.ContinueTask(ctx, tid); err != nil {
		t.Fatalf("ContinueTask: %v", err)
	}

	got, ok = rt.TaskByID(tid)
	if !ok || got.Status != task.StatusRunning {
		t.Fatalf("expected CONTINUE to revive aborted task to running, got %+v ok=%v", got, ok)
	}

	aid2, ok := rt.AgentForTask(tid)
	if !ok || aid2 != aid {
		t.Fatalf("expected CONTINUE revival to keep same agent binding, got aid=%d aid2=%d ok=%v", aid, aid2, ok)
	}
}

func TestRuntime_SayDelivered_IsDeferredUntilAgentConsumesMessage(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.SayTask(ctx, tid, "hello delayed"); err != nil {
		t.Fatalf("SayTask: %v", err)
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type == event.TypeSayDelivered {
			t.Fatalf("unexpected early SayDelivered event: %+v", e)
		}
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err = event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evts {
			if e.Type == event.TypeSayDelivered {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected SayDelivered after agent consumption, got events=%v", evts)
}

func TestRuntime_ContinueDelivered_IsDeferredUntilAgentConsumesResume(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.StopTask(ctx, tid, "pause"); err != nil {
		t.Fatalf("StopTask: %v", err)
	}

	if err := rt.ContinueTask(ctx, tid); err != nil {
		t.Fatalf("ContinueTask: %v", err)
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type == event.TypeContinueDelivered {
			t.Fatalf("unexpected early ContinueDelivered event: %+v", e)
		}
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err = event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evts {
			if e.Type == event.TypeContinueDelivered {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected ContinueDelivered after agent consumption, got events=%v", evts)
}

func TestRuntime_ContinueTask_WhileRunning_DoesNotEmitContinueDelivered(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.ContinueTask(ctx, tid); err != nil {
		t.Fatalf("ContinueTask: %v", err)
	}

	time.Sleep(150 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type == event.TypeContinueDelivered {
			t.Fatalf("unexpected ContinueDelivered while task was already running: %+v", e)
		}
	}
}

func TestRuntime_CheckTask_AfterStop_StillReachesPausedAgent(t *testing.T) {
	ctx := context.Background()
	core, logs := observer.New(zap.InfoLevel)
	logger := zap.New(core)
	prev := zap.L()
	zap.ReplaceGlobals(logger)
	defer func() {
		_ = logger.Sync()
		zap.ReplaceGlobals(prev)
	}()

	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "stopped-check", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if err := rt.StopTask(ctx, tid, "pause"); err != nil {
		t.Fatalf("StopTask: %v", err)
	}

	before := logs.Len()
	if err := rt.CheckTask(ctx, tid); err != nil {
		t.Fatalf("CheckTask: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	wantTask := fmt.Sprintf("task=%d", tid)
	for time.Now().Before(deadline) {
		entries := logs.All()
		if len(entries) > before {
			for _, entry := range entries[before:] {
				if strings.Contains(entry.Message, "agent diagnostic") && strings.Contains(entry.Message, wantTask) {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected CheckTask after STOP to still reach the paused agent; logs=%v", logs.All())
}
