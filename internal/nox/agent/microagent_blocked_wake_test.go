package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestAgent_BlockedPauseAndPreemptWakeUsesMinRemainingOr250ms(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 16)
	go a.Run(ctx, func(act llmreply.Action) { got <- act })

	waitForBlocked := func(want bool, wait time.Duration) {
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) {
			if a.blocked == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		if a.blocked != want {
			t.Fatalf("expected blocked=%v, got %v", want, a.blocked)
		}
	}
	nextLLM := func(wait time.Duration) llmreply.Action {
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) {
			select {
			case act := <-got:
				if act.Kind == llmreply.KindLLM && act.LLM != nil {
					return act
				}
			default:
				time.Sleep(10 * time.Millisecond)
			}
		}
		t.Fatal("expected LLM action")
		return llmreply.Action{}
	}
	drain := func(wait time.Duration) {
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) {
			select {
			case <-got:
			default:
				time.Sleep(10 * time.Millisecond)
			}
		}
	}

	graphReady := task.Graph{Tasks: map[task.TaskID]*task.Task{1: {ID: 1, Status: task.StatusRunning}}}
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: graphReady})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	nextLLM(800 * time.Millisecond)

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: "<status>\nstate: request_decision\nsummary: waiting for approval to continue processing safely\nreasoning: the next step could proceed soon but still depends on external approval, so the wake should stay paused while blocked\n</status>\n<next_wake>1s</next_wake>\n<log_cleanup>none</log_cleanup>\n```finish\n{\"reason\":\"done\"}\n```"})}
	waitForBlocked(true, 500*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	if a.blockedWakeFor < 900*time.Millisecond || a.blockedWakeFor > 1100*time.Millisecond {
		t.Fatalf("expected paused wake to remain near original 1s while blocked, got %v", a.blockedWakeFor)
	}

	preemptAt := time.Now()
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{TargetTaskID: 1, Message: "continue"})}
	waitForBlocked(false, 500*time.Millisecond)
	if a.wakeDeadline.IsZero() {
		t.Fatal("expected wake timer to be armed after unblock")
	}
	remaining := time.Until(a.wakeDeadline)
	if remaining < 150*time.Millisecond || remaining > 350*time.Millisecond {
		t.Fatalf("expected preempt to clamp remaining wake to about 250ms, got %v", remaining)
	}
	nextLLM(500 * time.Millisecond)
	elapsed := time.Since(preemptAt)
	if elapsed < 180*time.Millisecond || elapsed > 420*time.Millisecond {
		t.Fatalf("expected preempt wake around 250ms after SAY, got %v", elapsed)
	}
	drain(50 * time.Millisecond)
}
