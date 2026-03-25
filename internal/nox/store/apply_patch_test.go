package store

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestApply_PatchApplied_UpdatesSession(t *testing.T) {
	s := NewMemStore()

	mk := func(seq uint64, typ string, tid uint64, payload any) event.Event {
		return event.Event{Seq: event.Seq(seq), ID: "x", TS: time.Now(), Type: typ, Actor: "t", SessionID: &tid, Payload: event.MustMarshalPayload(payload)}
	}

	if err := s.Apply(mk(1, event.TypeSessionCreated, 1, struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 1, Status: session.StatusPending, Summary: "old"}})); err != nil {
		t.Fatal(err)
	}

	newSummary := "new"
	patch := session.Patch{Summary: &newSummary}
	if err := s.Apply(mk(2, event.TypePatchApplied, 1, event.PatchAppliedPayload{Patch: patch})); err != nil {
		t.Fatal(err)
	}

	if s.Graph.Sessions[1].Summary != "new" {
		t.Fatalf("expected new summary, got %q", s.Graph.Sessions[1].Summary)
	}
}
