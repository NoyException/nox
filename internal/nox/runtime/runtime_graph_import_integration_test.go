package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_GraphImport_StableIDsAndDepsUnlock(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := New(logPath)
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

	// Explicitly finish task 1's agent via a synthetic LLM reply.
	a1, ok := rt.store.AgentForTask(1)
	if !ok || a1 == 0 {
		t.Fatalf("expected agent for task 1")
	}
	rt.bus.Deliver(a1, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "test", Text: "<status>\nstate: working\nsummary: done\nreasoning: dependency work is complete so the agent can finish this task immediately\n</status>\n<next_wake>0</next_wake>\n<log_cleanup>none</log_cleanup>\n```finish\n{\"reason\":\"done\"}\n```"})})

	deadlineDone := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadlineDone) {
		t1, _ := rt.store.Graph.Get(1)
		if t1 != nil && t1.Status == task.StatusFinished {
			break
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Eventually B should become spawnable and get an agent.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if t2, ok := rt.store.Graph.Get(2); ok {
			if t2.Status == task.StatusRunning || t2.Status == task.StatusFinished {
				return
			}
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	t2, _ := rt.store.Graph.Get(2)
	if t2 == nil {
		t.Fatalf("missing task 2")
	}
	if t2.Status != task.StatusRunning && t2.Status != task.StatusFinished {
		t.Fatalf("expected task2 running/finished after dep done, got %s", t2.Status)
	}

	// Ensure replay preserves the IDs.
	_ = rt.Close()
	rt2, err := New(os.DevNull)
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
	_ = llmreply.KindFinish
	_ = agent.AgentID(0)
}
