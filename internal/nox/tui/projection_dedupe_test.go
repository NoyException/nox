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

	// Older seq should be ignored too.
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
