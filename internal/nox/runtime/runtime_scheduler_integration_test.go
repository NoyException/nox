package runtime

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_Tick_StrictConcurrencyMaxAgents(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	rt.scheduler = NewScheduler(1)

	// Create two ready tasks.
	if _, err := rt.CreateTask(ctx, "t1", nil); err != nil {
		t.Fatal(err)
	}
	t2, err := rt.CreateTask(ctx, "t2", nil)
	if err != nil {
		t.Fatal(err)
	}

	// First tick should spawn only one agent.
	if err := rt.Tick(ctx); err != nil {
		t.Fatal(err)
	}

	rt.mu.Lock()
	running := rt.runningAgents
	agents := len(rt.agents)
	rt.mu.Unlock()

	if running != 1 || agents != 1 {
		t.Fatalf("expected exactly 1 running agent, running=%d agents=%d", running, agents)
	}

	// Ensure only one of the ready tasks has an agent bound after the first tick.
	boundTasks := 0
	for _, tid := range []task.TaskID{1, t2} {
		if aid, ok := rt.store.AgentForTask(tid); ok && aid != 0 {
			boundTasks++
		}
	}
	if boundTasks != 1 {
		t.Fatalf("expected exactly one bound task while maxAgents=1, got %d", boundTasks)
	}

	// Let the running agent finish by simulating an LLM reply that contains a finish action.
	var a1 agent.AgentID
	for _, tid := range []task.TaskID{1, t2} {
		if aid, ok := rt.store.AgentForTask(tid); ok && aid != 0 {
			a1 = aid
			break
		}
	}
	if a1 == 0 {
		t.Fatalf("expected one running agent after first tick")
	}

	// Trigger the agent loop and then deliver a synthetic LLM result that asks it to finish.
	rt.bus.Deliver(a1, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "test", Text: "<status>\nstate: working\nsummary: done\nreasoning: current work completed successfully so the agent can finish and free the scheduler slot\n</status>\n<next_wake>0</next_wake>\n<log_cleanup>none</log_cleanup>\n```finish\n{\"reason\":\"done\"}\n```"})})

	deadlineFinish := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadlineFinish) {
		rt.mu.Lock()
		running := rt.runningAgents
		rt.mu.Unlock()
		if running == 0 {
			break
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Now scheduler should allow spawn for second task.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := rt.store.AgentForTask(t2); ok {
			return
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := rt.store.AgentForTask(t2); !ok {
		t.Fatalf("expected task2 to eventually get an agent")
	}
}

func TestRuntime_SchedulerOnlyGatesConcurrency(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}

	// Tick should remain callable; wake/preempt are owned by agent loops, not scheduler.
	if err := rt.Tick(ctx); err != nil {
		t.Fatal(err)
	}

	// Avoid unused import on agent/task in case build tags differ.
	_ = agent.AgentID(0)
	_ = task.TaskID(0)
}
