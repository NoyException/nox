package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestAgent_LLMInFlight_BlocksUntilLLMResponse(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) { got <- act })

	graphReady := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: graphReady})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case act := <-got:
		if _, ok := act.(llmreply.LLMRequestAction); !ok {
			t.Fatalf("expected initial LLMRequestAction, got %T", act)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial LLMRequestAction")
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.llmInFlight && a.blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected llmInFlight to act as blocking source, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
}

func TestAgent_LLMInFlight_IsOnlyClearedByLLMResponse(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) { got <- act })

	graphReady := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: graphReady})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	select {
	case <-got:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial LLMRequestAction")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{RequestID: "r1", Tool: "terminal_input", Reason: "approved"})}
	time.Sleep(100 * time.Millisecond)
	if !a.llmInFlight || !a.blocked {
		t.Fatalf("expected non-LLM events not to clear llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "req-1", Text: "<status>\nstate: working\nsummary: resumed after llm response\nreasoning: the response removed the temporary uncertainty, so execution can continue immediately with the next planned step\n</status>\n<next_wake>1s</next_wake>\n<log_cleanup>none</log_cleanup>\n```finish\n{}\n```"})}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && !a.blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected llm response to clear llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
}

func TestAgent_LLMInFlight_StacksWithOtherBlockingSources(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) { got <- act })

	graphReady := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: graphReady})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	select {
	case <-got:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial LLMRequestAction")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "req-2", Text: "<status>\nstate: request_decision\nsummary: need parent choice\nreasoning: the next step depends on a parent decision between multiple valid paths, so the agent should block after the response\n</status>\n<next_wake>1s</next_wake>\n<log_cleanup>none</log_cleanup>\n```finish\n{}\n```"})}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.statusBlocked && a.blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.statusBlocked || !a.blocked {
		t.Fatalf("expected status blocking after llm response, got blocked=%v statusBlocked=%v", a.blocked, a.statusBlocked)
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.llmInFlight {
			break
		}
		select {
		case <-got:
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !a.llmInFlight || !a.blocked {
		t.Fatalf("expected follow-up LLM request to restore llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
	}
}
