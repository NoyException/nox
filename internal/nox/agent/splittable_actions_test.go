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

func TestRenderAvailableActions_IncludesAddChildAndPatchSchema(t *testing.T) {
	as := NewActionSetDefault(nil)
	rendered := RenderAvailableActions(as)
	lower := strings.ToLower(rendered)
	if !strings.Contains(rendered, "```task") || !strings.Contains(lower, "method(string, required): one of add_child, patch, delete.") {
		t.Fatalf("expected task docs in actions, got:\n%s", rendered)
	}
	if !strings.Contains(lower, "task_id(int, patch/delete only)") || !strings.Contains(lower, "dep_refs(comma-separated strings, add_child only)") || !strings.Contains(lower, "splittable(bool, optional)") {
		t.Fatalf("expected unified task docs in actions, got:\n%s", rendered)
	}
}

func TestAgent_TaskOverviewHidesPatchAndAddChildWhenNotSplittable(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "focus", Splittable: false})
	requester := newRecordingLLMRequester(1)
	a := NewAgentWithTools(1, 1, staticOverviewProvider{overview: &task.Overview{Graph: g}}, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "continue"})}

	select {
	case call := <-requester.ch:
		if call.aid != 1 || call.tid != 1 || len(call.req.Messages) == 0 {
			t.Fatalf("expected llm request, got %+v", call)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}

	if a.actionSet.Allows(action.KindTask, "task") {
		t.Fatalf("task should be hidden for non-splittable task")
	}
}
