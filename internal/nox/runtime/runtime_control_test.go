package runtime_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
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
	defer func() { _ = rt.Close() }()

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

	// After stop, session should be aborted.
	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session")
	}
	if got.Status != session.StatusAborted {
		t.Fatalf("expected aborted after stop, got %s", got.Status)
	}

	if err := rt.InterruptSession(ctx, sid, "interrupt"); err != nil {
		t.Fatalf("InterruptSession: %v", err)
	}
	t.Log("interrupted")
	got, _ = rt.SessionByID(sid)
	if got.Status != session.StatusAborted {
		t.Fatalf("expected aborted after interrupt, got %s", got.Status)
	}

	_ = rt.Close() // ensure file is closed before read on Windows

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	// Assert the key event types exist in order.
	var types []string
	for _, e := range evts {
		types = append(types, e.Type)
	}

	wantInOrder := []string{
		event.TypeSessionCreated,
		event.TypeAgentSpawned,
		event.TypeSayRequested,
		event.TypeSayDelivered,
		event.TypeStopRequested,
		event.TypeSessionStatusChanged,
		event.TypeStopApplied,
		event.TypeInterruptRequested,
		event.TypeSessionStatusChanged,
		event.TypeInterruptApplied,
	}

	idx := 0
	for _, typ := range types {
		if idx < len(wantInOrder) && typ == wantInOrder[idx] {
			idx++
		}
	}
	if idx != len(wantInOrder) {
		t.Fatalf("missing expected event sequence. got=%v want=%v", types, wantInOrder)
	}
}

func TestRuntime_ContinueSession_RevivesAbortedSessionWithoutRespawningAgent(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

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

	got, ok := rt.SessionByID(sid)
	if !ok || got.Status != session.StatusAborted {
		t.Fatalf("expected session to be aborted after STOP and before SAY, got %+v ok=%v", got, ok)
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
	defer func() { _ = rt.Close() }()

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
	defer func() { _ = rt.Close() }()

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
	defer func() { _ = rt.Close() }()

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
	defer func() { _ = rt.Close() }()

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
	defer func() { _ = rt.Close() }()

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
	core, logs := observer.New(zap.InfoLevel)
	logger := zap.New(core)
	prev := zap.L()
	zap.ReplaceGlobals(logger)
	defer func() {
		_ = logger.Sync()
		zap.ReplaceGlobals(prev)
	}()

	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	sid, err := rt.CreateWorkerSession(ctx, "stopped-check", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := rt.StopSession(ctx, sid, "pause"); err != nil {
		t.Fatalf("StopSession: %v", err)
	}

	before := logs.Len()
	if err := rt.CheckSession(ctx, sid); err != nil {
		t.Fatalf("CheckSession: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	wantSession := fmt.Sprintf("session: %d", sid)
	for time.Now().Before(deadline) {
		entries := logs.All()
		if len(entries) > before {
			for _, entry := range entries[before:] {
				if strings.Contains(entry.Message, "agent diagnostic") && strings.Contains(entry.Message, wantSession) {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected CheckSession after STOP to still reach the paused agent; logs=%v", logs.All())
}
