package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_UpdateAgentStatus_DoesNotMutateSessionStateOrSummaryForNonFinishedStates(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "session summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	before, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatalf("missing session")
	}
	beforeSummary := before.Summary
	beforeStatus := before.Status

	if err := rt.UpdateAgentStatus(tid, llmreply.AgentStatus{State: llmreply.StateRequestDecision, Target: "agent is waiting for parent"}, true, true); err != nil {
		t.Fatal(err)
	}

	after, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatalf("missing session after status update")
	}
	if after.Status != beforeStatus {
		t.Fatalf("session status changed from %s to %s", beforeStatus, after.Status)
	}
	if after.Summary != beforeSummary {
		t.Fatalf("session summary changed from %q to %q", beforeSummary, after.Summary)
	}
	if after.Status == session.StatusAborted {
		t.Fatalf("agent status update must not mark session aborted")
	}
}

func TestRuntime_UpdateAgentStatus_FinishedTransitionsSessionAndReopensOnLaterWork(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "session summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if got := rt.RunningAgentCount(); got != 1 {
		t.Fatalf("running agents=%d, want 1", got)
	}

	if err := rt.UpdateAgentStatus(tid, llmreply.AgentStatus{
		State:  llmreply.StateFinished,
		Target: "session complete",
		Speech: "Implemented the requested session. Main changed files: runtime tests only. Tests or validation run: unit coverage for finished transitions. Further outlook: none.",
	}, true, true); err != nil {
		t.Fatal(err)
	}

	finishedSession, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatalf("missing session after finished status")
	}
	if finishedSession.Status != session.StatusFinished {
		t.Fatalf("session status=%s, want %s", finishedSession.Status, session.StatusFinished)
	}
	if got := rt.RunningAgentCount(); got != 0 {
		t.Fatalf("running agents=%d, want 0 after finished", got)
	}

	if err := rt.UpdateAgentStatus(tid, llmreply.AgentStatus{
		State:  llmreply.StateWorking,
		Target: "reworking after acceptance feedback",
		Speech: "Reopening the session after feedback and continuing with the next change.",
	}, false, false); err != nil {
		t.Fatal(err)
	}

	reopenedSession, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatalf("missing session after reopen")
	}
	if reopenedSession.Status != session.StatusRunning {
		t.Fatalf("session status=%s, want %s", reopenedSession.Status, session.StatusRunning)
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
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "session summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if err := rt.EmitAgentSpeech(tid, "hello"); err != nil {
		t.Fatal(err)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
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
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "session summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}
	if err := rt.UpdateAgentStatus(tid, llmreply.AgentStatus{
		State:  llmreply.StateWorking,
		Target: "working",
		Speech: "hello",
	}, false, false); err != nil {
		t.Fatal(err)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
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
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "session summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, evt := range evts {
		if evt.Type != event.TypeStatusUpdated || evt.SessionID == nil || evt.AgentID == nil {
			continue
		}
		if *evt.SessionID != uint64(tid) || *evt.AgentID != uint64(aid) {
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
		if !status.SafePoint {
			t.Fatalf("initial status should report safe_point=true")
		}
		found = true
		break
	}
	if !found {
		t.Fatal("expected spawn to emit an initial status_updated event")
	}
}

func TestRuntime_SubscribeControlEvents_ReceivesInitialIdleStatusForSpawnedSession(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	controlCh, unsubscribe := rt.SubscribeControlEvents(16)
	defer unsubscribe()

	sid, err := rt.CreateWorkerSession(ctx, "session summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case evt := <-controlCh:
			if evt.Type != event.TypeStatusUpdated || evt.SessionID == nil || session.ID(*evt.SessionID) != sid {
				continue
			}
			var status event.StatusUpdatedPayload
			if err := json.Unmarshal(evt.Payload, &status); err != nil {
				t.Fatalf("unmarshal status_updated: %v", err)
			}
			if status.Status.State != llmreply.StateIdle {
				t.Fatalf("initial control status state = %q, want %q", status.Status.State, llmreply.StateIdle)
			}
			if !status.SafePoint {
				t.Fatalf("initial control status should report safe_point=true")
			}
			return
		case <-deadline:
			t.Fatal("timed out waiting for initial idle status on control stream")
		}
	}
}
