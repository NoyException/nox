package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
)

func TestRuntime_SessionDeleteFailure_IsDeliveredToAgentAsActionProgressError(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	act := action.Action{
		Kind:    action.KindSession,
		RawText: "session.delete(session_id=0)",
		Session: &action.SessionPayload{
			Method:    "delete",
			SessionID: 0,
		},
	}
	if err := rt.HandleAction(ctx, aid, tid, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if snap, ok := rt.AgentLocalContextSnapshot(aid); ok {
			for _, item := range snap.FlattenActionEvents() {
				if item.ActionID == 1 && item.EventKind == agent.ActionEventKindResult && item.Status == "errored" {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	if snap, ok := rt.AgentLocalContextSnapshot(aid); ok {
		t.Fatalf("expected session delete failure delivered to agent action events, got %#v", snap.FlattenActionEvents())
	}
	t.Fatalf("agent %d not found", aid)
}
