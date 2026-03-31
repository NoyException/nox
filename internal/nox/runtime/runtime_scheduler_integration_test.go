package runtime_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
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

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rt.SetSchedulerMaxAgents(1)

	// Create two ready sessions.
	if _, err := rt.CreateWorkerSession(ctx, "t1", nil); err != nil {
		t.Fatal(err)
	}
	t2, err := rt.CreateWorkerSession(ctx, "t2", nil)
	if err != nil {
		t.Fatal(err)
	}

	// First tick should spawn only one agent.
	if err := rt.Tick(ctx); err != nil {
		t.Fatal(err)
	}

	running := rt.RunningAgentCount()
	agents := rt.RegisteredAgentCount()

	if running != 1 || agents != 1 {
		t.Fatalf("expected exactly 1 running agent, running=%d agents=%d", running, agents)
	}

	// Ensure only one of the ready sessions has an agent bound after the first tick.
	boundSessions := 0
	for _, sid := range []session.ID{1, t2} {
		if aid, ok := rt.AgentForSession(sid); ok && aid != 0 {
			boundSessions++
		}
	}
	if boundSessions != 1 {
		t.Fatalf("expected exactly one bound session while maxAgents=1, got %d", boundSessions)
	}

	// Let the running agent finish by simulating an LLM reply with state=finished.
	var a1 agent.AgentID
	for _, tid := range []session.ID{1, t2} {
		if aid, ok := rt.AgentForSession(tid); ok && aid != 0 {
			a1 = aid
			break
		}
	}
	if a1 == 0 {
		t.Fatalf("expected one running agent after first tick")
	}

	// Trigger the agent loop and then deliver a synthetic LLM result that marks the session finished.
	rt.DeliverAgentEvent(a1, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "test", Text: reply("<working_memory>\ncurrent work is complete; next turn can remain idle unless a new request reopens the session.\n</working_memory>\n<status>\n<state>finished</state>\n<summary>current work completed successfully.</summary>\n</status>\n<speech>Implemented the session and freed the scheduler slot by marking the session finished. Main changed files: session-local changes only. Tests or validation run: scheduler integration validation. Further outlook: none.</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>")})})

	deadlineFinish := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadlineFinish) {
		running := rt.RunningAgentCount()
		if running == 0 {
			break
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Now scheduler should allow spawn for second session.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := rt.AgentForSession(t2); ok {
			return
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := rt.AgentForSession(t2); !ok {
		t.Fatalf("expected session2 to eventually get an agent")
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

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "t", nil)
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

	// Avoid unused import on agent/session in case build tags differ.
	_ = agent.AgentID(0)
	_ = session.ID(0)
}
