package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestAgent_SayAndOverview_DoNotCrash(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 1)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case got <- act:
		default:
		}
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "hello from parent"})}

	select {
	case act := <-got:
		if act.Kind != llmreply.KindLLM || act.LLM == nil {
			t.Fatalf("unexpected action %#v", act)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for action")
	}
}

func TestAgent_Wake_WaitsWithoutIncomingPrompt(t *testing.T) {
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
		t.Fatalf("expected no action before say, got %T", act)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_StaysIdleUntilSay(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	a := NewAgent(1, task.TaskID(1), staticOverviewProvider{overview: &task.Overview{Graph: g}})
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
		t.Fatalf("expected no action while startup remains idle, got %T", act)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_RequestsLLMAfterOverviewAndSay(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	a := NewAgent(1, task.TaskID(1), staticOverviewProvider{overview: &task.Overview{Graph: g}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 1)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case got <- act:
		default:
		}
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case act := <-got:
		if act.Kind != llmreply.KindLLM || act.LLM == nil {
			t.Fatalf("unexpected action %#v", act)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for action")
	}
}
