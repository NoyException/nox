package store

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestApply_PatchApplied_UpdatesTask(t *testing.T) {
	s := NewMemStore()

	mk := func(seq uint64, typ string, tid uint64, payload any) event.Event {
		return event.Event{Seq: event.Seq(seq), ID: "x", TS: time.Now(), Type: typ, Actor: "t", TaskID: &tid, Payload: event.MustMarshalPayload(payload)}
	}

	if err := s.Apply(mk(1, event.TypeTaskCreated, 1, struct {
		Task task.Task `json:"task"`
	}{Task: task.Task{ID: 1, Status: task.StatusPending, Summary: "old"}})); err != nil {
		t.Fatal(err)
	}

	newSummary := "new"
	patch := task.Patch{Summary: &newSummary}
	if err := s.Apply(mk(2, event.TypePatchApplied, 1, event.PatchAppliedPayload{Patch: patch})); err != nil {
		t.Fatal(err)
	}

	if s.Graph.Tasks[1].Summary != "new" {
		t.Fatalf("expected new summary, got %q", s.Graph.Tasks[1].Summary)
	}
}
