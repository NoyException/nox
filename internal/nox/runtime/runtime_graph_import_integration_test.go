package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_GraphImport_StableIDsAndDepsUnlock(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	// Import a small graph: 1 -> 2
	if _, err := rt.CreateSessionWithID(ctx, 1, "A", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.CreateSessionWithID(ctx, 2, "B", []session.ID{1}); err != nil {
		t.Fatal(err)
	}

	// Tick: should spawn agent for A first.
	for i := 0; i < 3; i++ {
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Explicitly mark session 1 finished via a synthetic LLM reply.
	a1, ok := rt.AgentForSession(1)
	if !ok || a1 == 0 {
		t.Fatalf("expected agent for session 1")
	}
	rt.DeliverAgentEvent(a1, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "test", Text: reply("<working_memory>\ndependency work is done; next turn can stay idle unless new review or follow-up arrives.\n</working_memory>\n<status>\n<state>finished</state>\n<summary>dependency work is complete.</summary>\n</status>\n<speech>Implemented the dependency session and verified session 1 is complete. Main changed files: dependency inputs for session 1 only. Tests or validation run: synthetic runtime graph import integration validation. Further outlook: none.</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>")})})

	deadlineDone := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadlineDone) {
		t1, ok := rt.SessionByID(1)
		if ok && t1.Status == session.StatusFinished {
			break
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	// Eventually B should become spawnable and get an agent.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if t2, ok := rt.SessionByID(2); ok {
			if t2.Status == session.StatusRunning || t2.Status == session.StatusFinished {
				return
			}
		}
		_ = rt.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	t2, ok := rt.SessionByID(2)
	if !ok {
		t.Fatalf("missing session 2")
	}
	if t2.Status != session.StatusRunning && t2.Status != session.StatusFinished {
		t.Fatalf("expected session2 running/finished after dep done, got %s", t2.Status)
	}

	// Ensure replay preserves the IDs.
	_, _ = rt.ForceExit(context.Background(), "cleanup")
	rt2, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
	s, err := rt2.Replay(ctx, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Graph.Get(1); !ok {
		t.Fatalf("expected session 1 in replay")
	}
	if _, ok := s.Graph.Get(2); !ok {
		t.Fatalf("expected session 2 in replay")
	}
	_ = agent.AgentID(0)
}
