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
	go a.Run(ctx, func(act action.Action) { got <- act })

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		RequestID: "req-1",
		Text:      "<status>\nstate: idle\nsummary: waiting for parent\nreasoning: current work is complete and no further safe action exists before parent guidance arrives\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>\n```patch\n{\"task_id\":1,\"patch\":{\"append_notes\":[\"waiting for parent guidance\"]}}\n```",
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

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		RequestID: "req-2",
		Text:      "<status>\nstate: request_decision\nsummary: choose strategy\nreasoning: there are two viable strategies with different risk and cost profiles, so parent input is needed before proceeding\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>\n```patch\n{\"task_id\":1,\"patch\":{}}\n```",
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
