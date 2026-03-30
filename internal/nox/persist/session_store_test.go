package persist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestMetadataRoot_UsesWorkspaceNoxDir(t *testing.T) {
	dir := t.TempDir()
	got := MetadataRoot(dir)
	want := filepath.Join(dir, metadataDirName)
	if got != want {
		t.Fatalf("MetadataRoot() = %q, want %q", got, want)
	}
}

func TestDefaultLogPath_UsesWorkspaceNoxEvents(t *testing.T) {
	dir := t.TempDir()
	got := DefaultLogPath(dir)
	want := filepath.Join(dir, metadataDirName, sessionEventsRelPath)
	if got != want {
		t.Fatalf("DefaultLogPath() = %q, want %q", got, want)
	}
}

func TestSessionStateRoot_NoxEventsPathUsesMetadataDir(t *testing.T) {
	got := SessionStateRoot(filepath.Join("repo", metadataDirName, sessionEventsRelPath))
	want := filepath.Join("repo", metadataDirName)
	if got != want {
		t.Fatalf("SessionStateRoot() = %q, want %q", got, want)
	}
}

func TestSessionStateRoot_LegacyEventsPathUsesParentDir(t *testing.T) {
	got := SessionStateRoot(filepath.Join("runs", "20240101", "events.jsonl"))
	want := filepath.Join("runs", "20240101")
	if got != want {
		t.Fatalf("SessionStateRoot() = %q, want %q", got, want)
	}
}

func TestSessionStateRoot_ArbitraryLogFileUsesSiblingSessionStateDir(t *testing.T) {
	got := SessionStateRoot(filepath.Join("runs", "20240101", "custom.jsonl"))
	want := filepath.Join("runs", "20240101", sessionStateDirName)
	if got != want {
		t.Fatalf("SessionStateRoot() = %q, want %q", got, want)
	}
}

func TestSessionStateRoot_DevNullDisablesPersistence(t *testing.T) {
	if got := SessionStateRoot("NUL"); got != "" {
		t.Fatalf("SessionStateRoot(NUL) = %q, want empty", got)
	}
}

func TestSessionStore_AppendEventWritesPerSessionLog(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, "events.jsonl"))
	sid := uint64(7)
	evt := event.Event{
		Seq:       1,
		ID:        "1",
		TS:        time.Now(),
		Type:      event.TypeSessionCreated,
		Actor:     "runtime",
		SessionID: &sid,
		Payload:   event.MustMarshalPayload(map[string]any{"session_id": sid}),
	}
	if err := store.AppendEvent(evt); err != nil {
		t.Fatal(err)
	}
	evts, err := event.ReadFile(store.SessionEventsPath(7))
	if err != nil {
		t.Fatal(err)
	}
	if len(evts) != 1 || evts[0].Seq != 1 {
		t.Fatalf("unexpected events: %+v", evts)
	}
}

func TestSessionStore_AppendEventSkipsTransientApprovalEvents(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, "events.jsonl"))
	sid := uint64(7)
	created := event.Event{
		Seq:       1,
		ID:        "1",
		TS:        time.Now(),
		Type:      event.TypeSessionCreated,
		Actor:     "runtime",
		SessionID: &sid,
		Payload:   event.MustMarshalPayload(map[string]any{"session_id": sid}),
	}
	approval := event.Event{
		Seq:       2,
		ID:        "2",
		TS:        time.Now(),
		Type:      event.TypeUserApprovalRequested,
		Actor:     "runtime",
		SessionID: &sid,
		Payload:   event.MustMarshalPayload(event.UserApprovalRequestedPayload{ActionID: 9, Tool: "terminal", Reason: "needs approval"}),
	}
	if err := store.AppendEvent(created); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendEvent(approval); err != nil {
		t.Fatal(err)
	}
	evts, err := event.ReadFile(store.SessionEventsPath(7))
	if err != nil {
		t.Fatal(err)
	}
	if len(evts) != 1 || evts[0].Type != event.TypeSessionCreated {
		t.Fatalf("unexpected persisted events: %+v", evts)
	}
}

func TestSessionStore_ReadAllEventsSortsAcrossSessions(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, "events.jsonl"))
	sid7 := uint64(7)
	sid3 := uint64(3)
	events := []event.Event{
		{Seq: 2, ID: "2", TS: time.Now(), Type: event.TypeSessionInfo, Actor: "runtime", SessionID: &sid7, Payload: event.MustMarshalPayload(map[string]any{"text": "b"})},
		{Seq: 1, ID: "1", TS: time.Now(), Type: event.TypeSessionInfo, Actor: "runtime", SessionID: &sid3, Payload: event.MustMarshalPayload(map[string]any{"text": "a"})},
	}
	for _, evt := range events {
		if err := store.AppendEvent(evt); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.WriteSessionRecords([]SessionRecord{{SessionID: sid7}, {SessionID: sid3}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.ReadAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 events, got %d", len(got))
	}
	if got[0].Seq != 1 || got[1].Seq != 2 {
		t.Fatalf("expected seq order [1 2], got [%d %d]", got[0].Seq, got[1].Seq)
	}
}

func TestSessionStore_ReadAllEvents_FallsBackToSessionDirsWithoutIndex(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, "events.jsonl"))
	sid7 := uint64(7)
	sid3 := uint64(3)
	events := []event.Event{
		{Seq: 2, ID: "2", TS: time.Now(), Type: event.TypeSessionInfo, Actor: "runtime", SessionID: &sid7, Payload: event.MustMarshalPayload(map[string]any{"text": "b"})},
		{Seq: 1, ID: "1", TS: time.Now(), Type: event.TypeSessionInfo, Actor: "runtime", SessionID: &sid3, Payload: event.MustMarshalPayload(map[string]any{"text": "a"})},
	}
	for _, evt := range events {
		if err := store.AppendEvent(evt); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.ReadAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 events, got %d", len(got))
	}
	if got[0].Seq != 1 || got[1].Seq != 2 {
		t.Fatalf("expected seq order [1 2], got [%d %d]", got[0].Seq, got[1].Seq)
	}
}

func TestSessionStore_HasData(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, metadataDirName, sessionEventsRelPath))
	if got, err := store.HasData(); err != nil || got {
		t.Fatalf("HasData() = (%v, %v), want (false, nil)", got, err)
	}
	if err := store.WriteSessionRecords([]SessionRecord{{SessionID: 7}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.HasData()
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatal("expected HasData() to report true after index write")
	}
}

func TestSessionStore_SessionIssueReportsInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, metadataDirName, sessionEventsRelPath))
	sessionDir := filepath.Join(store.RootDir(), "sessions", "7")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, sessionEventsRelPath), []byte("{invalid json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	issue := store.SessionIssue(session.ID(7))
	if !strings.Contains(issue, "session 7 persisted data is invalid") {
		t.Fatalf("SessionIssue() = %q", issue)
	}
}

func TestSessionStore_WriteSessionRecords_WritesPerSessionContextFiles(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, metadataDirName, sessionEventsRelPath))

	records := []SessionRecord{
		{SessionID: 7, Status: "running"},
		{SessionID: 3, Status: "aborted"},
	}
	if err := store.WriteSessionRecords(records); err != nil {
		t.Fatal(err)
	}
	for _, sid := range []session.ID{3, 7} {
		if _, err := os.Stat(store.SessionContextPath(sid)); err != nil {
			t.Fatalf("stat context for %d: %v", sid, err)
		}
	}
}

func TestSessionStore_WriteSessionRecords_WritesGroupedContextJSON(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, metadataDirName, sessionEventsRelPath))
	record := SessionRecord{
		SessionID: 7,
		Status:    "running",
		Session: &session.Session{
			ID:      7,
			Status:  session.StatusRunning,
			Summary: "grouped",
		},
		LLMConfig: SessionLLMConfig{
			ProviderName: "demo",
		},
		AgentID:     9,
		AgentStatus: llmreply.Status{State: "idle", Target: "waiting"},
		AgentMeta: agent.PersistedMeta{
			Blocked:       true,
			StopRequested: true,
			StopReason:    "paused",
		},
	}
	if err := store.WriteSessionRecords([]SessionRecord{record}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.SessionContextPath(7))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{`"session"`, `"llm"`, `"agent"`, `"provider_name": "demo"`, `"id": 9`, `"meta"`} {
		if !strings.Contains(content, want) {
			t.Fatalf("context.json missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, `"llm_config"`) || strings.Contains(content, `"agent_status"`) || strings.Contains(content, `"agent_meta"`) {
		t.Fatalf("context.json should use grouped blocks, got:\n%s", content)
	}
}

func TestSessionStore_ReadSessionRecord_ReadsContextFile(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, metadataDirName, sessionEventsRelPath))
	want := SessionRecord{
		SessionID:        7,
		Status:           "running",
		SessionOrderRank: 2,
		LastUserInputAt:  time.Date(2026, 3, 29, 13, 45, 0, 0, time.UTC),
		LLMConfig: SessionLLMConfig{
			ProviderName: "mock",
		},
		AgentMeta: agent.PersistedMeta{
			Blocked:                  true,
			StatusBlocked:            true,
			StopRequested:            true,
			StopReason:               "paused",
			PendingApprovalActionIDs: []uint64{9, 11},
			PendingActionIDs:         []uint64{21},
		},
	}
	if err := store.WriteSessionRecords([]SessionRecord{want}); err != nil {
		t.Fatal(err)
	}
	got, err := store.ReadSessionRecord(7)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != want.SessionID || got.Status != want.Status {
		t.Fatalf("ReadSessionRecord() = %+v, want %+v", got, want)
	}
	if got.SessionOrderRank != want.SessionOrderRank {
		t.Fatalf("ReadSessionRecord() session_order_rank = %d, want %d", got.SessionOrderRank, want.SessionOrderRank)
	}
	if !got.LastUserInputAt.Equal(want.LastUserInputAt) {
		t.Fatalf("ReadSessionRecord() last_user_input_at = %s, want %s", got.LastUserInputAt, want.LastUserInputAt)
	}
	if got.LLMConfig != want.LLMConfig {
		t.Fatalf("ReadSessionRecord() llm_config = %+v, want %+v", got.LLMConfig, want.LLMConfig)
	}
	if got.AgentMeta.StopReason != want.AgentMeta.StopReason || len(got.AgentMeta.PendingApprovalActionIDs) != len(want.AgentMeta.PendingApprovalActionIDs) {
		t.Fatalf("ReadSessionRecord() agent_meta = %+v, want %+v", got.AgentMeta, want.AgentMeta)
	}
}

func TestSessionStore_DeleteSessionData_RemovesSessionDirectory(t *testing.T) {
	dir := t.TempDir()
	store := NewSessionStoreFromLogPath(filepath.Join(dir, metadataDirName, sessionEventsRelPath))
	sid := uint64(7)
	evt := event.Event{
		Seq:       1,
		ID:        "1",
		TS:        time.Now(),
		Type:      event.TypeSessionCreated,
		Actor:     "runtime",
		SessionID: &sid,
		Payload:   event.MustMarshalPayload(map[string]any{"session_id": sid}),
	}
	if err := store.AppendEvent(evt); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteSessionRecords([]SessionRecord{{SessionID: sid, Status: "pending"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.SessionEventsPath(7)); err != nil {
		t.Fatalf("stat events before delete: %v", err)
	}
	if _, err := os.Stat(store.SessionContextPath(7)); err != nil {
		t.Fatalf("stat context before delete: %v", err)
	}

	if err := store.DeleteSessionData([]session.ID{7}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(store.SessionEventsPath(7))); !os.IsNotExist(err) {
		t.Fatalf("session dir still exists after delete, err=%v", err)
	}
}
