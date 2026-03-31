package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_ReplayThenContinue_AppendsNewEventsAndKeepsIDsMonotonic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	log1 := filepath.Join(dir, "events1.jsonl")
	log2 := filepath.Join(dir, "events2.jsonl")

	rt1, err := newRuntimeForTest(log1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt1.ForceExit(context.Background(), "cleanup") }()

	a, err := rt1.CreateWorkerSession(ctx, "A", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt1.CreateWorkerSession(ctx, "B", []session.ID{a})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		_ = rt1.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	_, _ = rt1.ForceExit(context.Background(), "cleanup")

	rt2, err := newRuntimeForTest(log2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	if _, err := rt2.Replay(ctx, log1); err != nil {
		t.Fatal(err)
	}

	// Create another session after replay; ID should be >2 (monotonic).
	c, err := rt2.CreateWorkerSession(ctx, "C", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c <= 2 {
		t.Fatalf("expected session id > 2 after replay, got %d", c)
	}

	for i := 0; i < 3; i++ {
		_ = rt2.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	_, _ = rt2.ForceExit(context.Background(), "cleanup")

	// Replay the continuation log and ensure session C exists.
	rt3, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt3.ForceExit(context.Background(), "cleanup") }()

	s3, err := rt3.Replay(ctx, log2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s3.Graph.Get(c); !ok {
		t.Fatalf("expected replay of continuation log to include session %d", c)
	}
}

func TestRuntime_Replay_FallsBackToPerSessionLogsWithoutGlobalLog(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt1.ForceExit(context.Background(), "cleanup") }()

	a, err := rt1.CreateWorkerSession(ctx, "A", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := rt1.CreateWorkerSession(ctx, "B", []session.ID{a})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rt1.ForceExit(context.Background(), "cleanup")

	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeForTest(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	replayed, err := rt2.Replay(ctx, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := replayed.Graph.Get(a); !ok {
		t.Fatalf("expected replay to include session %d from per-session logs", a)
	}
	if _, ok := replayed.Graph.Get(b); !ok {
		t.Fatalf("expected replay to include session %d from per-session logs", b)
	}
}

func TestRuntime_Restore_SaySessionRevivesLiveAgentForRestoredRunningSession(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := rt1.CreateWorkerSession(ctx, "restored running", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.SpawnAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
	if _, err := rt2.Restore(ctx, logPath); err != nil {
		t.Fatal(err)
	}

	if got := rt2.RegisteredAgentCount(); got != 0 {
		t.Fatalf("registered agents=%d want 0 before revival", got)
	}
	if err := rt2.SaySession(ctx, sid, "resume after restore"); err != nil {
		t.Fatalf("SaySession: %v", err)
	}
	if got := rt2.RegisteredAgentCount(); got != 1 {
		t.Fatalf("registered agents=%d want 1 after revival", got)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, evt := range evts {
			if evt.Type == event.TypeSayDelivered && evt.SessionID != nil && session.ID(*evt.SessionID) == sid {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected restored running session to deliver SAY after reviving a live agent")
}

func TestRuntime_Restore_SaySessionSurvivesCallerContextCancellationAfterRevival(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := rt1.CreateWorkerSession(ctx, "restored running", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.SpawnAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
	if _, err := rt2.Restore(ctx, logPath); err != nil {
		t.Fatal(err)
	}

	sayCtx, cancel := context.WithCancel(context.Background())
	if err := rt2.SaySession(sayCtx, sid, "first after restore"); err != nil {
		cancel()
		t.Fatalf("first SaySession: %v", err)
	}
	cancel()

	time.Sleep(100 * time.Millisecond)
	if got := rt2.RegisteredAgentCount(); got != 1 {
		t.Fatalf("registered agents=%d want 1 after caller context cancellation", got)
	}

	if err := rt2.SaySession(context.Background(), sid, "second after cancel"); err != nil {
		t.Fatalf("second SaySession: %v", err)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		delivered := 0
		for _, evt := range evts {
			if evt.Type == event.TypeSayDelivered && evt.SessionID != nil && session.ID(*evt.SessionID) == sid {
				delivered++
			}
		}
		if delivered >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected restored session to keep delivering SAY after caller context cancellation")
}

func TestRuntime_Restore_ContinueSessionRevivesLiveAgentForRestoredAbortedSession(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := rt1.CreateWorkerSession(ctx, "restored aborted", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.SpawnAgent(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := rt1.StopSession(ctx, sid, "pause before shutdown"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
	if _, err := rt2.Restore(ctx, logPath); err != nil {
		t.Fatal(err)
	}

	if err := rt2.ContinueSession(ctx, sid); err != nil {
		t.Fatalf("ContinueSession: %v", err)
	}
	if got := rt2.RegisteredAgentCount(); got != 1 {
		t.Fatalf("registered agents=%d want 1 after continue revival", got)
	}
	restored, ok := rt2.SessionByID(sid)
	if !ok {
		t.Fatal("missing restored session")
	}
	if restored.Status != session.StatusRunning {
		t.Fatalf("session status=%s want %s", restored.Status, session.StatusRunning)
	}
}

func TestRuntime_Restore_RestoresPersistedSessionLLMConfig(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{{
		Name:  "demo",
		Type:  "mock",
		Model: "model-a",
	}}); err != nil {
		t.Fatal(err)
	}

	rt1, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
		LLMProvider:   "human",
		LLMModel:      "model-default-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid, err := rt1.CreateSession(ctx, "persist provider config", session.RoleWorker, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
		LLMProvider:   "human",
		LLMModel:      "model-default-b",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
	if _, err := rt2.Restore(ctx, logPath); err != nil {
		t.Fatal(err)
	}

	providerName, model := rt2.DiagnosticProviderModel(sid)
	if providerName != "demo" {
		t.Fatalf("provider=%q want %q", providerName, "demo")
	}
	if model != "model-a" {
		t.Fatalf("model=%q want %q", model, "model-a")
	}
}

func TestRuntime_ForceExitAndReplay_DoNotClearPerSessionEventLog(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	rt1, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	sid, err := rt1.CreateWorkerSession(ctx, "persist session events", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt1.SaySession(ctx, sid, "hello before close"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	store := persist.NewSessionStoreFromLogPath(logPath)
	if store == nil {
		t.Fatal("expected session store")
	}
	sessionEventsPath := store.SessionEventsPath(sid)
	before, err := os.Stat(sessionEventsPath)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() == 0 {
		t.Fatalf("expected non-empty session events at %s", sessionEventsPath)
	}

	rt2, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt2.Replay(ctx, logPath); err != nil {
		t.Fatal(err)
	}
	if _, err := rt2.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	after, err := os.Stat(sessionEventsPath)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() < before.Size() {
		t.Fatalf("session events log shrank: before=%d after=%d", before.Size(), after.Size())
	}
}

func TestRuntime_Replay_DoesNotFallBackToSnapshotOnlyState(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	rt1, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.CreateWorkerSession(ctx, "snapshot-only", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	store := persist.NewSessionStoreFromLogPath(logPath)
	if store == nil {
		t.Fatal("expected session store")
	}
	records, err := store.ReadAllRecords()
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range records {
		sid := session.ID(record.SessionID)
		eventsPath := store.SessionEventsPath(sid)
		if eventsPath == "" {
			continue
		}
		if err := os.Remove(eventsPath); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if err := os.Remove(logPath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	rt2, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	if _, err := rt2.Replay(ctx, logPath); !os.IsNotExist(err) {
		t.Fatalf("Replay error=%v want %v", err, os.ErrNotExist)
	}
}

func TestRuntime_Replay_InvalidEventLogDoesNotFallBackToSnapshot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	rt1, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.CreateWorkerSession(ctx, "corrupted replay", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(logPath, []byte("{not-json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt2, err := newRuntimeWithConfigForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	if _, err := rt2.Replay(ctx, logPath); err == nil {
		t.Fatal("expected Replay to fail on invalid event log")
	}
}
