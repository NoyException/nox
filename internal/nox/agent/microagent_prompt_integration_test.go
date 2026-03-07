package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestAgent_SayAndSnapshot_DoNotCrash(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 1)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case got <- act:
		default:
		}
	})

	// SAY and snapshot are Runtime concern for prompt assembly; agent should tolerate events.
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "hello from parent"})}
	g := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning, Summary: "t"}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: g})}

	// After SAY + snapshot, agent-owned timer should trigger an action soon.
	select {
	case act := <-got:
		switch act.(type) {
		case llmreply.LLMRequestAction:
		default:
			t.Fatalf("unexpected action %T", act)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for action")
	}
}

func TestAgent_Wake_WaitsForSnapshotWithoutPanicking(t *testing.T) {
	a := NewAgent(1, task.TaskID(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 1)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case got <- act:
		default:
		}
	})

	select {
	case act := <-got:
		t.Fatalf("expected no action before snapshot, got %T", act)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_StaysIdleAfterSnapshotUntilSay(t *testing.T) {
	a := NewAgent(1, task.TaskID(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 1)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case got <- act:
		default:
		}
	})

	g := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning, Summary: "t"}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: g})}

	select {
	case act := <-got:
		t.Fatalf("expected no action after snapshot while startup remains idle, got %T", act)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_RequestsLLMAfterSnapshotAndSay(t *testing.T) {
	a := NewAgent(1, task.TaskID(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 1)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case got <- act:
		default:
		}
	})

	g := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning, Summary: "t"}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: g})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case act := <-got:
		if _, ok := act.(llmreply.LLMRequestAction); !ok {
			t.Fatalf("expected LLMRequestAction, got %T", act)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for action")
	}
}
