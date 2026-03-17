package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestAgent_BlockedPauseAndPreemptWakeUsesMinRemainingOr250ms(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning})
	requester := newRecordingLLMRequester(16)
	a := NewAgentWithTools(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}}, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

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
	nextLLM := func(wait time.Duration) llmRequestCall {
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) {
			select {
			case call := <-requester.ch:
				return call
			default:
				time.Sleep(10 * time.Millisecond)
			}
		}
		t.Fatal("expected LLM request")
		return llmRequestCall{}
	}
	drain := func(wait time.Duration) {
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) {
			select {
			case <-requester.ch:
			default:
				time.Sleep(10 * time.Millisecond)
			}
		}
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	nextLLM(800 * time.Millisecond)

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: "<working_memory>\nwaiting for approval; if it arrives, continue from the pending task patch immediately.\n</working_memory>\n<status>\nstate: request_decision\nsummary: waiting for approval to continue processing safely\nspeech: the next step could proceed soon but still depends on external approval, so the wake should stay paused while blocked\n</status>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\n```task\nmethod: patch\ntask_id: 1\nnote: waiting for approval\n```"})}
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

func TestAgent_ZeroNextWakeDoesNotBeatQueuedActionEventsOrApprovalBlocking(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "root"})
	requester := newRecordingLLMRequester(16)
	a := NewAgentWithTools(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}}, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	actionID := uint64(0)
	go a.Run(ctx, func(act action.Action) {
		actionID++
		switch act.Kind {
		case action.KindTask:
			a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
				Kind:     string(act.Kind),
				ActionID: actionID,
				Name:     "task",
				Status:   "completed",
				Summary:  "task patch applied",
			})}
		case action.KindApplyPatch:
			a.Mailbox() <- event.Event{Type: event.TypePermissionRequested, Payload: event.MustMarshalPayload(event.PermissionRequestedPayload{
				ActionID: actionID,
				Tool:     "apply_patch",
				Reason:   "write access denied by scope",
				Target:   "user",
			})}
		}
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "start"})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: "<working_memory>\napply the regular update, then wait for the patch permission.\n</working_memory>\n<status>\nstate: working\nsummary: mixed actions\nspeech: regular task update can complete now, while apply_patch must wait for permission\n</status>\n<next_wake>0</next_wake>\n<cancel>none</cancel>\n```task\nmethod: patch\ntask_id: 1\nnote: update note\n```\n```apply_patch\ncontent: |\n|*** Begin Patch\n|*** Update File: foo.txt\n|@@\n|-old\n|+new\n|*** End Patch\n```"})}

	time.Sleep(150 * time.Millisecond)
	if got := len(requester.Calls()); got != 1 {
		t.Fatalf("expected no second llm request before 250ms clamp, got %d calls", got)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.approvalBlocked && a.blocked && hasActionEventSummary(a.local.FlattenActionEvents(), ActionEventKindResult, "task patch applied") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.approvalBlocked || !a.blocked {
		t.Fatalf("expected approval blocking after apply_patch permission request, got blocked=%v approvalBlocked=%v", a.blocked, a.approvalBlocked)
	}
	if !hasActionEventSummary(a.local.FlattenActionEvents(), ActionEventKindResult, "task patch applied") {
		t.Fatalf("expected normal action result event to land before next llm, got %#v", a.local.FlattenActionEvents())
	}

	time.Sleep(200 * time.Millisecond)
	if got := len(requester.Calls()); got != 1 {
		t.Fatalf("expected blocked agent not to issue second llm request after clamp window, got %d calls", got)
	}
}

func hasActionEventSummary(items []ActionEventEntry, kind ActionEventKind, needle string) bool {
	for _, item := range items {
		if item.EventKind == kind && strings.Contains(item.Summary, needle) {
			return true
		}
	}
	return false
}
