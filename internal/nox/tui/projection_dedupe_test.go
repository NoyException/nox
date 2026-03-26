package tui

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
)

func TestProjectionApply_DedupBySeq(t *testing.T) {
	p := NewProjection(10, 0)
	base := time.Date(2026, 3, 5, 20, 28, 21, 0, time.UTC)

	e1 := event.Event{Seq: 1, ID: "1", TS: base, Type: event.TypeLLMResponded, Payload: []byte(`{"request_id":"r","text":"mock response"}`)}
	p.Apply(e1)
	p.Apply(e1) // duplicate

	if got := len(p.SnapshotEvents()); got != 1 {
		t.Fatalf("expected 1 event after duplicate apply, got %d", got)
	}

	// The same event should still be ignored when re-read later.
	e0 := event.Event{Seq: 1, ID: "1", TS: base, Type: event.TypeLLMResponded, Payload: []byte(`{"request_id":"r","text":"mock response"}`)}
	p.Apply(e0)
	if got := len(p.SnapshotEvents()); got != 1 {
		t.Fatalf("expected still 1 event, got %d", got)
	}

	// Newer seq should be accepted.
	e2 := event.Event{Seq: 2, ID: "2", TS: base.Add(time.Second), Type: event.TypeLLMResponded, Payload: []byte(`{"request_id":"r2","text":"mock response 2"}`)}
	p.Apply(e2)
	if got := len(p.SnapshotEvents()); got != 2 {
		t.Fatalf("expected 2 events after new seq, got %d", got)
	}
}

func TestProjectionApplyIfNew_AcceptsUnseenOlderSeqFromLazyLoadedSessionHistory(t *testing.T) {
	p := NewProjection(10, 0)
	base := time.Date(2026, 3, 5, 20, 28, 21, 0, time.UTC)

	newer := event.Event{Seq: 10, ID: "10", TS: base.Add(10 * time.Second), Type: event.TypeLLMResponded, Payload: []byte(`{"request_id":"newer","text":"newer"}`)}
	if !p.ApplyIfNew(newer) {
		t.Fatal("expected newer event to apply")
	}

	olderUnseen := event.Event{Seq: 3, ID: "3", TS: base.Add(3 * time.Second), Type: event.TypeLLMResponded, Payload: []byte(`{"request_id":"older","text":"older"}`)}
	if !p.ApplyIfNew(olderUnseen) {
		t.Fatal("expected unseen older historical event to apply")
	}

	if got := len(p.SnapshotEvents()); got != 2 {
		t.Fatalf("expected 2 events after loading unseen older history, got %d", got)
	}
}
