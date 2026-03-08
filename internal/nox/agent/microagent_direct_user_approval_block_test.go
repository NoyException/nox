package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	tool2 "github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestAgent_DirectUserApprovalToolAction_RequiresApprovalEventToUnblock(t *testing.T) {
	reg := tool2.NewRegistry()
	if err := reg.Register(tool2.NewTerminalInputForRuntime(tool2.NewTerminalManagerForRuntime())); err != nil {
		t.Fatalf("register terminal_input: %v", err)
	}

	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	a := NewAgentWithTools(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}}, reg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 16)
	go a.Run(ctx, func(act action.Action) { got <- act })

	time.Sleep(50 * time.Millisecond)
	for {
		select {
		case <-got:
		default:
			goto sendLLM
		}
	}

sendLLM:
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: "<status>\nstate: working\nsummary: need approval\nreasoning: the next action is useful but requires direct user approval before it can be executed safely\n</status>\n<next_wake>5s</next_wake>\n<log_cleanup>none</log_cleanup>\n```tool\n{\"name\":\"terminal_input\",\"input\":{\"pid\":1234,\"text\":\"dir\"}}\n```"})}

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

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{TargetTaskID: 1, Message: "continue"})}
	time.Sleep(100 * time.Millisecond)
	if !a.blocked || !a.approvalBlocked {
		t.Fatal("expected SAY not to clear approval blocking")
	}

	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{RequestID: "req-1", Tool: "terminal_input", Reason: "approved"})}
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
	reg := tool2.NewRegistry()
	if err := reg.Register(tool2.NewTerminalInputForRuntime(tool2.NewTerminalManagerForRuntime())); err != nil {
		t.Fatalf("register terminal_input: %v", err)
	}

	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})
	a := NewAgentWithTools(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}}, reg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: "<status>\nstate: request_decision\nsummary: need approval and guidance\nreasoning: execution also requires user approval and supervisor guidance, so both blocking sources must remain active until each is resolved\n</status>\n<next_wake>1s</next_wake>\n<log_cleanup>none</log_cleanup>\n```tool\n{\"name\":\"terminal_input\",\"input\":{\"pid\":1234,\"text\":\"dir\"}}\n```"})}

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

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{TargetTaskID: 1, Message: "guidance"})}
	time.Sleep(100 * time.Millisecond)
	if !a.blocked || a.statusBlocked || !a.approvalBlocked {
		t.Fatal("expected SAY to clear only status blocking while approval blocking remains")
	}

	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalRejected, Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{RequestID: "req-2", Tool: "terminal_input", Reason: "too risky"})}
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
