package protocol

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nox/internal/nox/action"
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
