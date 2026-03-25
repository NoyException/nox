package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
)

func TestRuntime_PatchFailure_IsDeliveredToAgentAsActionProgressError(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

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
		RawText: "session.patch(session_id=1, scope={\"paths\": \"not-an-array\"})",
		Session: &action.SessionPayload{
			Method:    "patch",
			SessionID: uint64(tid),
			Scope:     map[string]any{"paths": "not-an-array"},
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
		t.Fatalf("expected patch failure delivered to agent action events, got %#v", snap.FlattenActionEvents())
	}
	t.Fatalf("agent %d not found", aid)
}
