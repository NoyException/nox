package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestAgent_LLMInFlight_BlocksUntilLLMResponse(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgentWithTools(1, 1, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case call := <-requester.ch:
		if call.aid != 1 || call.tid != 1 || len(call.req.Messages) == 0 {
			t.Fatalf("expected initial llm request, got %+v", call)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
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
	requester := newRecordingLLMRequester(8)
	a := NewAgentWithTools(1, 1, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{ActionID: 1, Tool: "terminal", Reason: "approved"})}
	time.Sleep(100 * time.Millisecond)
	if !a.llmInFlight || !a.blocked {
		t.Fatalf("expected non-LLM events not to clear llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "req-1", Text: "<working_memory>\nuncertainty resolved; continue the planned patch now and verify the outcome next turn.\n</working_memory>\n<status>\nstate: working\nsummary: resumed after llm response\nspeech: the response removed the temporary uncertainty, so execution can continue immediately with the next planned step\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>\n```task\nmethod: patch\ntask_id: 1\nnote: llm response received\n```"})}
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
	requester := newRecordingLLMRequester(8)
	a := NewAgentWithTools(1, 1, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: "req-2", Text: "<working_memory>\nawait the parent choice; once it arrives, continue from the selected branch.\n</working_memory>\n<status>\nstate: request_decision\nsummary: need parent choice\nspeech: the next step depends on a parent decision between multiple valid paths, so the agent should block after the response\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>\n```task\nmethod: patch\ntask_id: 1\nnote: need parent choice\n```"})}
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
		case <-requester.ch:
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !a.llmInFlight || !a.blocked {
		t.Fatalf("expected follow-up LLM request to restore llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
	}
}

func TestAgent_LLMFailed_TimeoutAbortsAndEmptySayRecovers(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgentWithTools(1, 1, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(event.LLMFailedPayload{
		RequestID: "req-timeout",
		Provider:  "openai",
		Model:     "gpt-4o-mini",
		Reason:    "context deadline exceeded",
		Retryable: true,
	})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && a.blocked && a.local.SelfStatus.State == llmreply.StateIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.llmInFlight || !a.blocked || a.local.SelfStatus.State != llmreply.StateIdle {
		t.Fatalf("expected timeout to clear llmInFlight and leave agent idle-blocked, got blocked=%v llmInFlight=%v state=%q", a.blocked, a.llmInFlight, a.local.SelfStatus.State)
	}

	before := len(a.local.ReasoningMem.Entries)
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: ""})}

	deadline = time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.local.SelfStatus.State == llmreply.StateWorking {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.local.SelfStatus.State != llmreply.StateWorking {
		t.Fatalf("expected empty SAY to recover idle-blocked agent to working, got %q", a.local.SelfStatus.State)
	}
	if len(a.local.ReasoningMem.Entries) != before {
		t.Fatalf("expected empty SAY not to append dialogue history, got before=%d after=%d", before, len(a.local.ReasoningMem.Entries))
	}
}
