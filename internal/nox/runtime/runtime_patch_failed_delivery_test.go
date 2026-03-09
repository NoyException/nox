package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
)

func TestRuntime_PatchFailure_IsDeliveredToAgentAsActionProgressError(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	act := action.Action{
		Kind:    action.KindPatch,
		RawText: "```patch\n{bad json}\n```",
		Patch: &action.PatchPayload{
			TaskID: uint64(tid),
			Patch:  map[string]any{"deps": "not-an-array"},
		},
	}
	if err := rt.HandleAction(ctx, aid, tid, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if snap, ok := rt.AgentLocalContextSnapshot(aid); ok {
			for _, line := range snap.ActionErrors {
				if strings.Contains(line, "A1:") {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	if snap, ok := rt.AgentLocalContextSnapshot(aid); ok {
		t.Fatalf("expected patch failure delivered to agent ActionErrors, got %#v", snap.ActionErrors)
	}
	t.Fatalf("agent %d not found", aid)
}
