package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_GraphImport_StableIDsAndDepsUnlock(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	// Import a small graph: 1 -> 2
	if _, err := rt.CreateTaskWithID(ctx, 1, "A", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.CreateTaskWithID(ctx, 2, "B", []task.TaskID{1}); err != nil {
		t.Fatal(err)
	}

	// Tick: should spawn agent for A first.
	for i := 0; i < 3; i++ {
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Explicitly mark task 1 finished via a synthetic LLM reply.
	a1, ok := rt.AgentForTask(1)
	if !ok || a1 == 0 {
		t.Fatalf("expected agent for task 1")
	}
	rt.DeliverAgentEvent(a1, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "test", Text: reply("<working_memory>\ndependency work is done; next turn can stay idle unless new review or follow-up arrives.\n</working_memory>\n<status>\n<state>finished</state>\n<summary>dependency work is complete.</summary>\n</status>\n<speech>Implemented the dependency task and verified task 1 is complete. Main changed files: dependency inputs for task 1 only. Tests or validation run: synthetic runtime graph import integration validation. Further outlook: none.</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>")})})

	deadlineDone := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadlineDone) {
		t1, ok := rt.TaskByID(1)
		if ok && t1.Status == task.StatusFinished {
			break
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Eventually B should become spawnable and get an agent.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if t2, ok := rt.TaskByID(2); ok {
			if t2.Status == task.StatusRunning || t2.Status == task.StatusFinished {
				return
			}
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	t2, ok := rt.TaskByID(2)
	if !ok {
		t.Fatalf("missing task 2")
	}
	if t2.Status != task.StatusRunning && t2.Status != task.StatusFinished {
		t.Fatalf("expected task2 running/finished after dep done, got %s", t2.Status)
	}

	// Ensure replay preserves the IDs.
	_ = rt.Close()
	rt2, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt2.Close() }()
	s, err := rt2.Replay(ctx, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Graph.Get(1); !ok {
		t.Fatalf("expected task 1 in replay")
	}
	if _, ok := s.Graph.Get(2); !ok {
		t.Fatalf("expected task 2 in replay")
	}
	_ = agent.AgentID(0)
}
