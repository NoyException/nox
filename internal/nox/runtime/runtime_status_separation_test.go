package runtime

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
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

	if err := rt.handleAction(ctx, aid, tid, llmreply.Action{Kind: llmreply.KindStatus, Status: &llmreply.StatusUpdatePayload{
		Status:  llmreply.Status{State: llmreply.StateRequestDecision, Summary: "agent is waiting for parent"},
		Blocked: true,
	}}); err != nil {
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
	if after.Status == task.StatusAborted {
		t.Fatalf("agent status update must not mark task aborted")
	}
}

func TestRuntime_SpawnAgent_EmitsInitialAgentStatus(t *testing.T) {
	ctx := context.Background()
	f, err := os.CreateTemp("", "nox-runtime-status-*.jsonl")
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

	tid, err := rt.CreateTask(ctx, "task summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	_ = rt.Close()
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, evt := range evts {
		if evt.Type != event.TypeActionResult || evt.TaskID == nil || evt.AgentID == nil {
			continue
		}
		if *evt.TaskID != uint64(tid) || *evt.AgentID != uint64(aid) {
			continue
		}
		var payload event.ActionResultPayload
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal action_result: %v", err)
		}
		if payload.Kind != string(llmreply.KindStatus) {
			continue
		}
		var status llmreply.StatusUpdatePayload
		raw, err := json.Marshal(payload.Payload)
		if err != nil {
			t.Fatalf("marshal nested status payload: %v", err)
		}
		if err := json.Unmarshal(raw, &status); err != nil {
			t.Fatalf("unmarshal nested status payload: %v", err)
		}
		if status.Status.State != llmreply.StateIdle {
			t.Fatalf("initial status state = %q, want %q", status.Status.State, llmreply.StateIdle)
		}
		if !status.Blocked {
			t.Fatalf("initial status should be blocked")
		}
		found = true
		break
	}
	if !found {
		t.Fatal("expected spawn to emit an initial status action_result")
	}
}
