package store

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestApply_ReplaySessionFinishKeepsDependentsPendingButMakesThemSpawnable(t *testing.T) {
	s := NewMemStore()
	a := session.Session{ID: 1, Status: session.StatusPending, Summary: "A"}
	b := session.Session{ID: 2, Status: session.StatusPending, Summary: "B", Deps: []session.ID{1}}

	mk := func(seq uint64, typ string, tid uint64, payload any) event.Event {
		return event.Event{Seq: event.Seq(seq), ID: "x", TS: time.Now(), Type: typ, Actor: "t", SessionID: &tid, Payload: event.MustMarshalPayload(payload)}
	}

	if err := s.Apply(mk(1, event.TypeSessionCreated, 1, struct {
		Session session.Session `json:"session"`
	}{Session: a})); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(mk(2, event.TypeSessionCreated, 2, struct {
		Session session.Session `json:"session"`
	}{Session: b})); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(mk(3, event.TypeSessionStatusChanged, 1, event.SessionStatusChangedPayload{From: string(session.StatusPending), To: string(session.StatusFinished)})); err != nil {
		t.Fatal(err)
	}
	if s.Graph.Sessions[2].Status != session.StatusPending {
		t.Fatalf("expected B pending, got %s", s.Graph.Sessions[2].Status)
	}
	ready := s.ReadySessions()
	if len(ready) != 1 || ready[0].ID != 2 {
		t.Fatalf("expected session 2 to be spawnable, got %+v", ready)
	}
}

func TestApply_SessionBlockedAndUnblocked_DoNotMutatePrimarySessionStatus(t *testing.T) {
	s := NewMemStore()

	mk := func(seq uint64, typ string, sid uint64, payload any) event.Event {
		return event.Event{Seq: event.Seq(seq), ID: "x", TS: time.Now(), Type: typ, Actor: "t", SessionID: &sid, Payload: event.MustMarshalPayload(payload)}
	}

	if err := s.Apply(mk(1, event.TypeSessionCreated, 2, struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 2, Status: session.StatusRunning, Summary: "t"}})); err != nil {
		t.Fatal(err)
	}

	if err := s.Apply(mk(2, event.TypeSessionApprovalBlocked, 2, event.SessionApprovalBlockedPayload{Reason: "manual"})); err != nil {
		t.Fatal(err)
	}
	if s.Graph.Sessions[2].Status != session.StatusRunning {
		t.Fatalf("expected running to remain unchanged while blocked, got %s", s.Graph.Sessions[2].Status)
	}

	if err := s.Apply(mk(3, event.TypeSessionApprovalUnblocked, 2, event.SessionApprovalUnblockedPayload{Reason: "manual"})); err != nil {
		t.Fatal(err)
	}
	if s.Graph.Sessions[2].Status != session.StatusRunning {
		t.Fatalf("expected running to remain unchanged after unblock, got %s", s.Graph.Sessions[2].Status)
	}
}
