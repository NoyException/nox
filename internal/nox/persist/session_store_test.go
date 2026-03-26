package persist

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
)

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
	if err := store.WriteIndex([]SessionRecord{{SessionID: sid7}, {SessionID: sid3}}); err != nil {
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
