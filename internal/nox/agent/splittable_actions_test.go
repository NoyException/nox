package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestRenderAvailableActions_IncludesAddChildAndPatchSchema(t *testing.T) {
	as := NewActionSetDefault(nil)
	rendered := RenderAvailableActions(as, nil)
	if !strings.Contains(rendered, "```add_child") || !strings.Contains(rendered, "splittable(optional") {
		t.Fatalf("expected add_child docs in actions, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "patch schema is task.Patch") || !strings.Contains(rendered, "splittable") {
		t.Fatalf("expected patch splittable docs in actions, got:\n%s", rendered)
	}
}

func TestAgent_TaskSnapshotHidesPatchAndAddChildWhenNotSplittable(t *testing.T) {
	a := NewAgentWithTools(1, 1, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	emitted := make(chan llmreply.Action, 4)
	go a.Run(ctx, func(act llmreply.Action) {
		select {
		case emitted <- act:
		default:
		}
	})

	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "focus", Splittable: false})
	a.Mailbox() <- event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: g})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case act := <-emitted:
		if act.Kind != llmreply.KindLLM {
			t.Fatalf("expected llm request, got %#v", act)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}

	if a.actionSet.Allows(llmreply.KindPatch, "patch") {
		t.Fatalf("patch should be hidden for non-splittable task")
	}
	if a.actionSet.Allows(llmreply.KindAddChild, "add_child") {
		t.Fatalf("add_child should be hidden for non-splittable task")
	}
}
