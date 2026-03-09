package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestAgent_SayAndOverview_DoNotCrash(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(1)
	a := NewAgentWithTools(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}}, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "hello from parent"})}

	select {
	case call := <-requester.ch:
		if call.aid != 1 || call.tid != 1 {
			t.Fatalf("unexpected llm request routing: %+v", call)
		}
		if len(call.req.Messages) == 0 {
			t.Fatalf("expected llm request messages, got %+v", call.req)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}
}

func TestAgent_Wake_WaitsWithoutIncomingPrompt(t *testing.T) {
	a := NewAgent(1, task.TaskID(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(_ action.Action) {})

	select {
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_StaysIdleUntilSay(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(1)
	a := NewAgentWithTools(1, task.TaskID(1), staticOverviewProvider{overview: &task.Overview{Graph: g}}, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(_ action.Action) {})

	select {
	case call := <-requester.ch:
		t.Fatalf("expected no llm request while startup remains idle, got %+v", call)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_RequestsLLMAfterOverviewAndSay(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(1)
	a := NewAgentWithTools(1, task.TaskID(1), staticOverviewProvider{overview: &task.Overview{Graph: g}}, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(_ action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case call := <-requester.ch:
		if call.aid != 1 || call.tid != 1 {
			t.Fatalf("unexpected llm request routing: %+v", call)
		}
		if len(call.req.Messages) == 0 {
			t.Fatalf("expected llm request messages, got %+v", call.req)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}
}
