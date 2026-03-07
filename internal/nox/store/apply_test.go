package store

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestApply_ReplayTaskFinishKeepsDependentsPendingButMakesThemSpawnable(t *testing.T) {
	s := NewMemStore()
	a := task.Task{ID: 1, Status: task.StatusPending, Summary: "A"}
	b := task.Task{ID: 2, Status: task.StatusPending, Summary: "B", Deps: []task.TaskID{1}}

	mk := func(seq uint64, typ string, tid uint64, payload any) event.Event {
		return event.Event{Seq: event.Seq(seq), ID: "x", TS: time.Now(), Type: typ, Actor: "t", TaskID: &tid, Payload: event.MustMarshalPayload(payload)}
	}

	if err := s.Apply(mk(1, event.TypeTaskCreated, 1, struct {
		Task task.Task `json:"task"`
	}{Task: a})); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(mk(2, event.TypeTaskCreated, 2, struct {
		Task task.Task `json:"task"`
	}{Task: b})); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(mk(3, event.TypeTaskStatusChanged, 1, event.TaskStatusChangedPayload{From: string(task.StatusPending), To: string(task.StatusFinished)})); err != nil {
		t.Fatal(err)
	}
	if s.Graph.Tasks[2].Status != task.StatusPending {
		t.Fatalf("expected B pending, got %s", s.Graph.Tasks[2].Status)
	}
	ready := s.ReadyTasks()
	if len(ready) != 1 || ready[0].ID != 2 {
		t.Fatalf("expected task 2 to be spawnable, got %+v", ready)
	}
}

func TestApply_TaskBlockedThenUnblocked_MapsToAbortedThenRunning(t *testing.T) {
	s := NewMemStore()

	mk := func(seq uint64, typ string, tid uint64, payload any) event.Event {
		return event.Event{Seq: event.Seq(seq), ID: "x", TS: time.Now(), Type: typ, Actor: "t", TaskID: &tid, Payload: event.MustMarshalPayload(payload)}
	}

	// dep(1) finished
	if err := s.Apply(mk(1, event.TypeTaskCreated, 1, struct {
		Task task.Task `json:"task"`
	}{Task: task.Task{ID: 1, Status: task.StatusPending, Summary: "dep"}})); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(mk(2, event.TypeTaskStatusChanged, 1, event.TaskStatusChangedPayload{From: string(task.StatusPending), To: string(task.StatusFinished)})); err != nil {
		t.Fatal(err)
	}

	// task(2) depends on 1
	if err := s.Apply(mk(3, event.TypeTaskCreated, 2, struct {
		Task task.Task `json:"task"`
	}{Task: task.Task{ID: 2, Status: task.StatusPending, Summary: "t", Deps: []task.TaskID{1}}})); err != nil {
		t.Fatal(err)
	}

	// block it
	if err := s.Apply(mk(4, event.TypeTaskBlocked, 2, event.TaskBlockedPayload{Reason: "manual"})); err != nil {
		t.Fatal(err)
	}
	if s.Graph.Tasks[2].Status != task.StatusAborted {
		t.Fatalf("expected aborted, got %s", s.Graph.Tasks[2].Status)
	}

	// unblock resumes running
	if err := s.Apply(mk(5, event.TypeTaskUnblocked, 2, event.TaskUnblockedPayload{Reason: "manual"})); err != nil {
		t.Fatal(err)
	}
	if s.Graph.Tasks[2].Status != task.StatusRunning {
		t.Fatalf("expected running after unblock, got %s", s.Graph.Tasks[2].Status)
	}
}
