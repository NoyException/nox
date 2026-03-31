package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_ControlPlane_SayStopInterrupt_EventsAndState(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()
	f, err = os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		_ = f.Close()
	}

	t.Logf("events log: %s", logPath)

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	t.Log("created session")
	if _, err := rt.SpawnAgent(ctx, sid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	t.Log("spawned agent")

	if err := rt.SaySession(ctx, sid, "hello"); err != nil {
		t.Fatalf("SaySession: %v", err)
	}
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, readErr := event.ReadFile(logPath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		foundDelivered := false
		for _, e := range evts {
			if e.Type == event.TypeSayDelivered {
				foundDelivered = true
				break
			}
		}
		if foundDelivered {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Log("said")
	if err := rt.StopSession(ctx, sid, "stop"); err != nil {
		t.Fatalf("StopSession: %v", err)
	}
	t.Log("stopped")

	// After stop, session should enter the graceful stopping path before converging to aborted.
	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session")
	}
	if got.Status != session.StatusStopping && got.Status != session.StatusAborted {
		t.Fatalf("expected stopping or aborted after stop, got %s", got.Status)
	}

	if err := rt.InterruptSession(ctx, sid, "interrupt"); err != nil {
		t.Fatalf("InterruptSession: %v", err)
	}
	t.Log("interrupted")
	got, _ = rt.SessionByID(sid)
	if got.Status != session.StatusInterrupting && got.Status != session.StatusAborted {
		t.Fatalf("expected interrupting or aborted after interrupt, got %s", got.Status)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup") // ensure file is closed before read on Windows

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	// Assert the key event types exist in order.
	var types []string
	for _, e := range evts {
		types = append(types, e.Type)
	}
	findIndex := func(start int, want string) int {
		for i := start; i < len(types); i++ {
			if types[i] == want {
				return i
			}
		}
		return -1
	}

	createdAt := findIndex(0, event.TypeSessionCreated)
	spawnedAt := findIndex(createdAt+1, event.TypeAgentSpawned)
	sayRequestedAt := findIndex(spawnedAt+1, event.TypeSayRequested)
	sayDeliveredAt := findIndex(sayRequestedAt+1, event.TypeSayDelivered)
	stopRequestedAt := findIndex(sayDeliveredAt+1, event.TypeStopRequested)
	statusAfterStopAt := findIndex(stopRequestedAt+1, event.TypeSessionStatusChanged)
	interruptRequestedAt := findIndex(stopRequestedAt+1, event.TypeInterruptRequested)
	stopAppliedAt := findIndex(stopRequestedAt+1, event.TypeStopApplied)
	interruptAppliedAt := findIndex(interruptRequestedAt+1, event.TypeInterruptApplied)

	if createdAt == -1 || spawnedAt == -1 || sayRequestedAt == -1 || sayDeliveredAt == -1 {
		t.Fatalf("missing core startup/say sequence in events: %v", types)
	}
	if stopRequestedAt == -1 || statusAfterStopAt == -1 {
		t.Fatalf("missing stop transition events in events: %v", types)
	}
	if interruptRequestedAt == -1 || interruptAppliedAt == -1 {
		t.Fatalf("missing interrupt events in events: %v", types)
	}
	if stopAppliedAt != -1 && stopAppliedAt > interruptAppliedAt {
		t.Fatalf("stop_applied must settle before interrupt_applied when both occur: %v", types)
	}
}

func TestRuntime_ContinueSession_RevivesAbortedSessionWithoutRespawningAgent(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(ctx, "revive", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.StopSession(ctx, sid, "pause"); err != nil {
		t.Fatalf("StopSession: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, ok := rt.SessionByID(sid)
		if ok && got.Status == session.StatusAborted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, ok := rt.SessionByID(sid)
	if !ok || got.Status != session.StatusAborted {
		t.Fatalf("expected session to converge to aborted after STOP, got %+v ok=%v", got, ok)
	}

	if err := rt.ContinueSession(ctx, sid); err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}

	got, ok = rt.SessionByID(sid)
	if !ok || got.Status != session.StatusRunning {
		t.Fatalf("expected CONTINUE to revive aborted session to running, got %+v ok=%v", got, ok)
	}

	aid2, ok := rt.AgentForSession(sid)
	if !ok || aid2 != aid {
		t.Fatalf("expected CONTINUE revival to keep same agent binding, got aid=%d aid2=%d ok=%v", aid, aid2, ok)
	}
}

func TestRuntime_SayDelivered_IsDeferredUntilAgentConsumesMessage(t *testing.T) {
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

	sid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.SpawnAgent(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.SaySession(ctx, sid, "hello delayed"); err != nil {
		t.Fatalf("SaySession: %v", err)
	}

	var evts []event.Event
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err = event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evts {
			if e.Type == event.TypeSayDelivered {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected SayDelivered after agent consumption, got events=%v", evts)
}

func TestRuntime_InterruptSession_CancelsPendingApprovalRequests(t *testing.T) {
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

	sid, err := rt.CreateWorkerSession(ctx, "interrupt approval", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(ctx, sid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	if err := rt.HandleAction(ctx, aid, sid, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      "Write-Output pending-approval",
	})); err != nil {
		t.Fatalf("HandleAction(terminal): %v", err)
	}

	var approvalActionID uint64
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		evts, readErr := event.ReadFile(logPath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, e := range evts {
			if e.Type != event.TypeUserApprovalRequested {
				continue
			}
			var p event.UserApprovalRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal user_approval_requested: %v", err)
			}
			approvalActionID = p.ActionID
			break
		}
		if approvalActionID != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if approvalActionID == 0 {
		t.Fatal("expected terminal action to request user approval")
	}

	if err := rt.InterruptSession(ctx, sid, "interrupt pending approval"); err != nil {
		t.Fatalf("InterruptSession: %v", err)
	}
	if err := rt.ApproveUserTool(ctx, sid, 0, "should fail after interrupt"); err == nil {
		t.Fatal("expected no pending approval after interrupt")
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var sawRejected bool
	var sawUnblocked bool
	var sawCancelled bool
	for _, e := range evts {
		switch e.Type {
		case event.TypeUserApprovalRejected:
			var p event.UserApprovalRejectedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal user_approval_rejected: %v", err)
			}
			if p.ActionID == approvalActionID {
				sawRejected = true
			}
		case event.TypeSessionApprovalUnblocked:
			sawUnblocked = true
		case event.TypeActionEnd:
			var p event.ActionEndPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal action_end: %v", err)
			}
			if p.ActionID == approvalActionID && p.Status == "cancelled" {
				sawCancelled = true
			}
		}
	}
	if !sawRejected {
		t.Fatalf("expected %s for interrupted approval action %d", event.TypeUserApprovalRejected, approvalActionID)
	}
	if !sawUnblocked {
		t.Fatalf("expected %s after interrupt clears approval queue", event.TypeSessionApprovalUnblocked)
	}
	if !sawCancelled {
		t.Fatalf("expected cancelled action_end for interrupted approval action %d", approvalActionID)
	}
}

func TestRuntime_ContinueDelivered_IsDeferredUntilAgentConsumesResume(t *testing.T) {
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

	sid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.SpawnAgent(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.StopSession(ctx, sid, "pause"); err != nil {
		t.Fatalf("StopSession: %v", err)
	}

	if err := rt.ContinueSession(ctx, sid); err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}

	var evts []event.Event
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err = event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evts {
			if e.Type == event.TypeContinueDelivered {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected ContinueDelivered after agent consumption, got events=%v", evts)
}

func TestRuntime_SubscribeControlEvents_ReceivesSessionCreated(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	controlCh, unsubscribe := rt.SubscribeControlEvents(8)
	defer unsubscribe()

	sid, err := rt.CreateWorkerSession(ctx, "live tree update", nil)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case evt := <-controlCh:
		if evt.Type != event.TypeSessionCreated {
			t.Fatalf("event type=%q want %q", evt.Type, event.TypeSessionCreated)
		}
		if evt.SessionID == nil || session.ID(*evt.SessionID) != sid {
			t.Fatalf("event session=%v want %v", evt.SessionID, sid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session_created on control stream")
	}
}

func TestRuntime_SubscribeControlEvents_ReceivesSessionDeleted(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	controlCh, unsubscribe := rt.SubscribeControlEvents(8)
	defer unsubscribe()

	sid, err := rt.CreateWorkerSession(ctx, "delete me", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-controlCh // session_created

	if err := rt.DeleteSession(ctx, sid); err != nil {
		t.Fatal(err)
	}

	select {
	case evt := <-controlCh:
		if evt.Type != event.TypeSessionDeleted {
			t.Fatalf("event type=%q want %q", evt.Type, event.TypeSessionDeleted)
		}
		if evt.SessionID == nil || session.ID(*evt.SessionID) != sid {
			t.Fatalf("event session=%v want %v", evt.SessionID, sid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session_deleted on control stream")
	}
}

func TestRuntime_ContinueSession_WhileRunning_DoesNotEmitContinueDelivered(t *testing.T) {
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

	sid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.SpawnAgent(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.ContinueSession(ctx, sid); err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}

	time.Sleep(150 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evts {
		if e.Type == event.TypeContinueDelivered {
			t.Fatalf("unexpected ContinueDelivered while session was already running: %+v", e)
		}
	}
}

func TestRuntime_CheckSession_AfterStop_StillReachesPausedAgent(t *testing.T) {
	ctx := context.Background()

	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(ctx, "stopped-check", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	eventsCh, unsubscribe := rt.SubscribeSessionEvents(sid, 128)
	defer unsubscribe()
	if err := rt.StopSession(ctx, sid, "pause"); err != nil {
		t.Fatalf("StopSession: %v", err)
	}

	if err := rt.CheckSession(ctx, sid); err != nil {
		t.Fatalf("CheckSession: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case evt := <-eventsCh:
			if evt.Type != event.TypeSessionInfo {
				continue
			}
			var payload event.SessionInfoPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				t.Fatalf("Unmarshal session info payload: %v", err)
			}
			if payload.Text != "" && evt.SessionID != nil && session.ID(*evt.SessionID) == sid {
				return
			}
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	t.Fatal("expected CheckSession after STOP to still emit a diagnostic session info event")
}
