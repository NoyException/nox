package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestAgent_DirectUserApprovalToolAction_RequiresApprovalEventToUnblock(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 16)
	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, got, nil))

	time.Sleep(50 * time.Millisecond)
	for {
		select {
		case <-got:
		default:
			goto sendLLM
		}
	}

sendLLM:
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\nwait for user approval on the terminal step; after approval, run it and inspect the output.\n</working_memory>\n<status>\n<state>working</state>\n<summary>need approval</summary>\n</status>\n<speech>the next action is useful but requires direct user approval before it can be executed safely</speech>\n<next_wake>5s</next_wake>\n<cancel>none</cancel>\nterm.run(content=\"dir\", terminal_type=\"powershell.exe\")")))}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{ActionID: 1, Tool: "terminal", Reason: "needs approval"})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.approvalBlocked {
			break
		}
		select {
		case <-got:
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.approvalBlocked {
		t.Fatal("expected agent to enter approval-blocked state when LLM requests direct user approval")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{TargetSessionID: 1, Parts: []content.Part{content.TextPart("continue")}})}
	time.Sleep(100 * time.Millisecond)
	if !a.blocked || !a.approvalBlocked {
		t.Fatal("expected SAY not to clear approval blocking")
	}

	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{ActionID: 1, Tool: "terminal", Reason: "approved"})}
	deadline = time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.blocked && !a.approvalBlocked {
			return
		}
		select {
		case <-got:
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("expected agent to clear approval blocking only after approval event")
}

func TestAgent_ApprovalAndStatusBlocking_BothMustClearBeforeResume(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\nthere are two blockers: user approval and supervisor guidance; wait for both before resuming execution.\n</working_memory>\n<status>\n<state>request_decision</state>\n<summary>need approval and guidance</summary>\n</status>\n<speech>execution also requires user approval and supervisor guidance, so both blocking sources must remain active until each is resolved</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")))}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{ActionID: 2, Tool: "terminal", Reason: "needs approval"})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && a.approvalBlocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.statusBlocked || !a.approvalBlocked {
		t.Fatal("expected both status and approval blocking to be active")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{TargetSessionID: 1, Parts: []content.Part{content.TextPart("guidance")}})}
	time.Sleep(100 * time.Millisecond)
	if !a.blocked || a.statusBlocked || !a.approvalBlocked {
		t.Fatal("expected SAY to clear only status blocking while approval blocking remains")
	}

	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRejected, Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{ActionID: 2, Tool: "terminal", Reason: "too risky"})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.blocked && !a.statusBlocked && !a.approvalBlocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.blocked || a.statusBlocked || a.approvalBlocked {
		t.Fatal("expected agent to resume only after both blocking sources are cleared")
	}
}

func TestAgent_MultipleApprovalRequests_StayBlockedUntilAllResolved(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{TargetSessionID: 1, Parts: []content.Part{content.TextPart("start")}})}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{ActionID: 1, Tool: "terminal", Reason: "first"})}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{ActionID: 2, Tool: "terminal", Reason: "second"})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.approvalBlocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.approvalBlocked {
		t.Fatal("expected agent to block while multiple approval requests are pending")
	}

	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{ActionID: 1, Tool: "terminal", Reason: "approved"})}
	time.Sleep(100 * time.Millisecond)
	if !a.blocked || !a.approvalBlocked {
		t.Fatal("expected remaining pending approval to keep agent blocked")
	}

	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{ActionID: 2, Tool: "terminal", Reason: "approved"})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.blocked && !a.approvalBlocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected agent to unblock only after all approval requests are resolved")
}

func TestAgent_InterruptRequested_ClearsApprovalBlockingImmediately(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{ActionID: 9, Tool: "terminal", Reason: "needs approval"})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.approvalBlocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.approvalBlocked {
		t.Fatal("expected agent to enter approval-blocked state")
	}

	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "force stop"})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && !a.approvalBlocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected interrupt to clear approval blocking, got blocked=%v statusBlocked=%v approvalBlocked=%v", a.blocked, a.statusBlocked, a.approvalBlocked)
}

func TestAgent_InterruptRequested_DoesNotAdvertiseResume(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})
	before := a.Status()
	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked {
			if got := a.Status(); got != before {
				t.Fatalf("interrupt should preserve semantic status, got %+v want %+v", got, before)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected interrupt to block agent at a safepoint")
}

func TestAgent_InterruptApplied_PreservesSemanticStatusAfterConvergence(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})
	before := a.Status()
	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}
	a.Mailbox() <- event.Event{Type: event.TypeInterruptApplied, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if got := a.Status(); got == before && a.blocked && a.statusBlocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("interrupt_applied should preserve semantic status, got %+v want %+v", a.Status(), before)
}
