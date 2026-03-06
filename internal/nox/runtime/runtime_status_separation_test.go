package runtime

import (
	"context"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_StatusUpdateAction_DoesNotMutateTaskStateOrSummary(t *testing.T) {
	ctx := context.Background()
	rt, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "task summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	aid, ok := rt.store.AgentForTask(tid)
	if !ok {
		t.Fatalf("expected agent for task")
	}

	before, _ := rt.store.Graph.Get(tid)
	if before == nil {
		t.Fatalf("missing task")
	}
	beforeSummary := before.Summary
	beforeStatus := before.Status

	if err := rt.handleAction(ctx, aid, tid, action.StatusUpdateAction{
		Status:  event.Status{State: event.StatusStateRequestParentDecision, Summary: "agent is waiting for parent"},
		Blocked: true,
	}); err != nil {
		t.Fatal(err)
	}

	after, _ := rt.store.Graph.Get(tid)
	if after == nil {
		t.Fatalf("missing task after status update")
	}
	if after.Status != beforeStatus {
		t.Fatalf("task status changed from %s to %s", beforeStatus, after.Status)
	}
	if after.Summary != beforeSummary {
		t.Fatalf("task summary changed from %q to %q", beforeSummary, after.Summary)
	}
	if after.Status == task.StatusBlocked {
		t.Fatalf("agent status update must not mark task blocked")
	}
}
