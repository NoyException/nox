package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/llmreply"
)

func TestRuntime_PatchFailure_IsDeliveredToAgentAsActionFailed(t *testing.T) {
	ctx := context.Background()
	rt, err := New("")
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

	act := llmreply.Action{
		Kind:    llmreply.KindPatch,
		RawText: "```patch\n{bad json}\n```",
		Patch: &llmreply.PatchPayload{
			TaskID: uint64(tid),
			Patch:  map[string]any{"deps": "not-an-array"},
		},
	}
	if err := rt.handleAction(ctx, aid, tid, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		rt.mu.Lock()
		agentObj, ok := rt.agentObjs[aid]
		rt.mu.Unlock()
		if ok {
			if a, ok := agentObj.(*agent.Agent); ok {
				snap := a.LocalContextSnapshot()
				for _, line := range snap.ActionErrors {
					if strings.Contains(line, "patch failed") {
						return
					}
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	rt.mu.Lock()
	agentObj, _ := rt.agentObjs[aid]
	rt.mu.Unlock()
	if a, ok := agentObj.(*agent.Agent); ok {
		snap := a.LocalContextSnapshot()
		t.Fatalf("expected patch failure delivered to agent ActionErrors, got %#v", snap.ActionErrors)
	}
	t.Fatalf("agent %d not found", aid)
}
