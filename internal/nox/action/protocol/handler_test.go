package protocol

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestInvocationEmitFailed_UsesMultilineReasonAsDisplay(t *testing.T) {
	var emitted event.ActionProgressPayload
	var delivered event.ActionProgressPayload
	tid := task.TaskID(1)
	aid := agent.AgentID(2)
	inv := Invocation{
		Events: EventSink{
			Emit: func(_ context.Context, typ, _ string, _ *task.TaskID, _ *agent.AgentID, payload any) (event.Event, error) {
				if typ == event.TypeActionProgress {
					emitted = payload.(event.ActionProgressPayload)
				}
				return event.Event{}, nil
			},
			DeliverAgent: func(_ agent.AgentID, evt event.Event) {
				if evt.Type == event.TypeActionProgress {
					_ = json.Unmarshal(evt.Payload, &delivered)
				}
			},
		},
		AgentID:  aid,
		TaskID:   tid,
		ActionID: 7,
		Action:   action.Action{Kind: action.KindApplyPatch},
		Spec: action.Spec{
			Kind:       action.KindApplyPatch,
			Visibility: action.VisibilityEphemeral,
		},
	}

	reason := "apply_patch failed\n\nProblem:\na patch hunk could not be located\n\nHow to fix:\n- Read the file again."
	inv.EmitFailed(context.Background(), 7, "apply_patch", reason)

	if emitted.Display != reason {
		t.Fatalf("emitted display = %q, want full multiline reason", emitted.Display)
	}
	if delivered.Display != reason {
		t.Fatalf("delivered display = %q, want full multiline reason", delivered.Display)
	}
}

func TestEmitDetachedProgress_PreservesDetachedActionSpecFields(t *testing.T) {
	var emitted event.ActionProgressPayload
	var delivered event.ActionProgressPayload
	tid := task.TaskID(1)
	aid := agent.AgentID(2)
	rec := DetachedActionRecord{
		ActionID:  9,
		Kind:      action.KindTerminal,
		TaskID:    tid,
		AgentID:   aid,
		Name:      "terminal",
		StartedAt: time.Now(),
		UpdatedAt: time.Now(),
		Spec: action.Spec{
			Kind:          action.KindTerminal,
			ExecutionMode: action.ExecutionGraceAsync,
			Visibility:    action.VisibilityAttached,
			ClosePolicy:   action.ClosePolicyManual,
		},
		State: tool.State{
			ActionID:  9,
			Name:      "terminal",
			RenderKey: "terminal:123",
			Status:    tool.StatusRunning,
			Summary:   "terminal pid=123 running",
		},
	}

	EmitDetachedProgress(context.Background(), EventSink{
		Emit: func(_ context.Context, typ, _ string, _ *task.TaskID, _ *agent.AgentID, payload any) (event.Event, error) {
			if typ == event.TypeActionProgress {
				emitted = payload.(event.ActionProgressPayload)
			}
			return event.Event{}, nil
		},
		DeliverAgent: func(_ agent.AgentID, evt event.Event) {
			if evt.Type == event.TypeActionProgress {
				_ = json.Unmarshal(evt.Payload, &delivered)
			}
		},
	}, rec, action.Rendered{
		ActionID:  9,
		RenderKey: "terminal:123",
		Summary:   "terminal pid=123 running",
		Display:   "[received] < (no output yet)\n[status] still running",
		Output:    map[string]any{"pid": 123},
	})

	if emitted.Visibility != string(action.VisibilityAttached) || delivered.Visibility != string(action.VisibilityAttached) {
		t.Fatalf("visibility lost in detached progress: emitted=%q delivered=%q", emitted.Visibility, delivered.Visibility)
	}
	if emitted.ExecutionMode != string(action.ExecutionGraceAsync) || delivered.ExecutionMode != string(action.ExecutionGraceAsync) {
		t.Fatalf("execution mode lost in detached progress: emitted=%q delivered=%q", emitted.ExecutionMode, delivered.ExecutionMode)
	}
	if emitted.ClosePolicy != string(action.ClosePolicyManual) || delivered.ClosePolicy != string(action.ClosePolicyManual) {
		t.Fatalf("close policy lost in detached progress: emitted=%q delivered=%q", emitted.ClosePolicy, delivered.ClosePolicy)
	}
}
