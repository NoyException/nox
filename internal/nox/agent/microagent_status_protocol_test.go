package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestAgent_BlocksOnIdleUntilSay(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, autoCompleteReplyScripts(t, a, got, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		RequestID: "req-1",
		Text:      reply("<working_memory>\ncurrent work is complete; if parent guidance arrives next turn, continue from that instruction.\n</working_memory>\n<status>\n<state>idle</state>\n<summary>waiting for parent</summary>\n</status>\n<speech>current work is complete and no further safe action exists before parent guidance arrives</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\ntask.patch(task_id=1, note=\"waiting for parent guidance\")"),
	})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.local.SelfStatus.Summary == "waiting for parent" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked {
		t.Fatalf("expected agent to block on idle status")
	}

	select {
	case <-got:
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("expected parsed action to be emitted before blocking")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected SAY to unblock agent")
}

func TestAgent_BlocksOnRequestParentDecision(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		RequestID: "req-2",
		Text:      reply("<working_memory>\nawait a strategy choice; once chosen, continue from that branch without re-evaluating the whole split.\n</working_memory>\n<status>\n<state>request_decision</state>\n<summary>choose strategy</summary>\n</status>\n<speech>there are two viable strategies with different risk and cost profiles, so parent input is needed before proceeding</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\ntask.patch(task_id=1)"),
	})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.local.SelfStatus.State == llmreply.StateRequestDecision {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected agent to block on request_decision")
}
