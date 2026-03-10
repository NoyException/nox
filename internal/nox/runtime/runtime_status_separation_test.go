package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_UpdateAgentStatus_DoesNotMutateTaskStateOrSummaryForNonFinishedStates(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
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
	before, ok := rt.TaskByID(tid)
	if !ok {
		t.Fatalf("missing task")
	}
	beforeSummary := before.Summary
	beforeStatus := before.Status

	if err := rt.UpdateAgentStatus(tid, llmreply.Status{State: llmreply.StateRequestDecision, Summary: "agent is waiting for parent"}, true); err != nil {
		t.Fatal(err)
	}

	after, ok := rt.TaskByID(tid)
	if !ok {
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

func TestRuntime_UpdateAgentStatus_FinishedTransitionsTaskAndReopensOnLaterWork(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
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
	if got := rt.RunningAgentCount(); got != 1 {
		t.Fatalf("running agents=%d, want 1", got)
	}

	if err := rt.UpdateAgentStatus(tid, llmreply.Status{
		State:   llmreply.StateFinished,
		Summary: "task complete",
		Speech:  "Implemented the requested task. Main changed files: runtime tests only. Tests or validation run: unit coverage for finished transitions. Further outlook: none.",
	}, true); err != nil {
		t.Fatal(err)
	}

	finishedTask, ok := rt.TaskByID(tid)
	if !ok {
		t.Fatalf("missing task after finished status")
	}
	if finishedTask.Status != task.StatusFinished {
		t.Fatalf("task status=%s, want %s", finishedTask.Status, task.StatusFinished)
	}
	if got := rt.RunningAgentCount(); got != 0 {
		t.Fatalf("running agents=%d, want 0 after finished", got)
	}

	if err := rt.UpdateAgentStatus(tid, llmreply.Status{
		State:   llmreply.StateWorking,
		Summary: "reworking after acceptance feedback",
		Speech:  "Reopening the task after feedback and continuing with the next change.",
	}, false); err != nil {
		t.Fatal(err)
	}

	reopenedTask, ok := rt.TaskByID(tid)
	if !ok {
		t.Fatalf("missing task after reopen")
	}
	if reopenedTask.Status != task.StatusRunning {
		t.Fatalf("task status=%s, want %s", reopenedTask.Status, task.StatusRunning)
	}
	if got := rt.RunningAgentCount(); got != 1 {
		t.Fatalf("running agents=%d, want 1 after reopen", got)
	}
}

func TestRuntime_EmitAgentSpeech_EmitsDedicatedEvent(t *testing.T) {
	ctx := context.Background()
	f, err := os.CreateTemp("", "nox-runtime-speech-*.jsonl")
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
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "task summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if err := rt.EmitAgentSpeech(tid, "hello"); err != nil {
		t.Fatal(err)
	}

	_ = rt.Close()
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, evt := range evts {
		if evt.Type != event.TypeAgentSpoke {
			continue
		}
		var p event.AgentSpokePayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			t.Fatalf("unmarshal agent_spoke: %v", err)
		}
		if p.Speech != "hello" {
			t.Fatalf("speech=%q", p.Speech)
		}
		return
	}
	t.Fatal("expected agent_spoke event")
}

func TestRuntime_UpdateAgentStatus_StripsSpeechFromStatusEvent(t *testing.T) {
	ctx := context.Background()
	f, err := os.CreateTemp("", "nox-runtime-status-strip-*.jsonl")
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
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(ctx, "task summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if err := rt.UpdateAgentStatus(tid, llmreply.Status{
		State:   llmreply.StateWorking,
		Summary: "working",
		Speech:  "hello",
	}, false); err != nil {
		t.Fatal(err)
	}

	_ = rt.Close()
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var sawStatus bool
	var sawSpeech bool
	for _, evt := range evts {
		switch evt.Type {
		case event.TypeStatusUpdated:
			var p event.StatusUpdatedPayload
			if err := json.Unmarshal(evt.Payload, &p); err != nil {
				t.Fatalf("unmarshal status_updated: %v", err)
			}
			if p.Status.Speech != "" {
				t.Fatalf("status_updated should not contain speech, got %q", p.Status.Speech)
			}
			sawStatus = true
		case event.TypeAgentSpoke:
			var p event.AgentSpokePayload
			if err := json.Unmarshal(evt.Payload, &p); err != nil {
				t.Fatalf("unmarshal agent_spoke: %v", err)
			}
			if p.Speech == "hello" {
				sawSpeech = true
			}
		}
	}
	if !sawStatus {
		t.Fatal("expected status_updated event")
	}
	if !sawSpeech {
		t.Fatal("expected agent_spoke event")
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

	rt, err := newRuntimeForTest(logPath)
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
		if evt.Type != event.TypeStatusUpdated || evt.TaskID == nil || evt.AgentID == nil {
			continue
		}
		if *evt.TaskID != uint64(tid) || *evt.AgentID != uint64(aid) {
			continue
		}
		var status event.StatusUpdatedPayload
		if err := json.Unmarshal(evt.Payload, &status); err != nil {
			t.Fatalf("unmarshal status_updated: %v", err)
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
		t.Fatal("expected spawn to emit an initial status_updated event")
	}
}
