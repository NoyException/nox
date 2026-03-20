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
	if !strings.Contains(rendered, "### task") || !strings.Contains(rendered, "task.add_child(") {
		t.Fatalf("expected task docs in actions, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "task.add_child(summary: str") || !strings.Contains(rendered, "task.patch(task_id: int") || !strings.Contains(rendered, "task.delete(task_id: int)") {
		t.Fatalf("expected typed task command signatures in actions, got:\n%s", rendered)
	}
	if !strings.Contains(lower, "splittable: bool | none") || !strings.Contains(lower, "deps: list[int] | none") || !strings.Contains(lower, "scope: dict | none") {
		t.Fatalf("expected typed task argument docs in actions, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "`priority` accepts `P0`, `P1`, `P2`, `P3`") {
		t.Fatalf("expected task field notes for priority levels, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Do not create a child task for small, linear work") {
		t.Fatalf("expected task section to explain when not to create child tasks, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Use `durable` for long-lived memory that must survive later prompt compression") {
		t.Fatalf("expected durable section to explain long-term memory purpose, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "code.transcode(path: str, encoding: str) -> (changed: bool, err: str)") || !strings.Contains(rendered, "`utf-8`, `utf-8-bom`, `utf-16le`, `utf-16le-bom`, `utf-16be`, `utf-16be-bom`, `gbk`") {
		t.Fatalf("expected code.transcode docs with supported encodings, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Treat `code.replace_all(...)` as high risk; use `code.apply_patch(...)` first unless a narrow deterministic replacement is clearly safer.") {
		t.Fatalf("expected code section to warn that replace_all is high risk, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "code.replace(path: str, old: str | pattern, new: str) -> (changed: bool, err: str)") || !strings.Contains(rendered, "code.replace_all(path: str, old: str | pattern, new: str) -> (changed: bool, err: str)") {
		t.Fatalf("expected code.replace docs to allow pattern old values, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "durable.validate_assumption(assumption_id: str) -> err: str") || !strings.Contains(rendered, "durable.resolve_thread(thread_id: str, resolution: str) -> err: str") {
		t.Fatalf("expected durable variants to be expanded explicitly, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "### quota") || !strings.Contains(rendered, "quota.limit(name: str) -> int | None") || !strings.Contains(rendered, "quota.groups() -> list[str]") {
		t.Fatalf("expected quota inspection library docs, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "### matcher") || !strings.Contains(rendered, "matcher.matches(pattern: str | pattern, text: str) -> bool") {
		t.Fatalf("expected matcher helper docs, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "fs.unpin") {
		t.Fatalf("did not expect deprecated fs.unpin docs, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "## Script Rules") || !strings.Contains(rendered, "Methods that may fail return zero or more normal values followed by `err: str` as the last return value.") || !strings.Contains(rendered, "If a failed call should stop the script, call `fail(err)` yourself.") {
		t.Fatalf("expected compact script rules guidance, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "`nox.update_status(...)` is for runtime/supervisor state only.") || !strings.Contains(rendered, "If the user spoke in this exchange, you must reply with `nox.speak(...)`.") {
		t.Fatalf("expected concise nox guidance, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "If the project includes tests, use `term.*` to verify before handing off.") || !strings.Contains(rendered, "Within the step budget and method quotas, prefer executing as much independent useful work as you can in one script.") {
		t.Fatalf("expected term and budget guidance in script rules, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Built in by default: `math`") || !strings.Contains(rendered, "`json` for `json.encode`, `json.decode`, `json.indent`") {
		t.Fatalf("expected built-in math/json docs, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "load(\"regex\", \"regex\")") {
		t.Fatalf("did not expect deprecated regex load docs, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Other libraries and direct external access are disabled.") {
		t.Fatalf("expected library restriction guidance, got:\n%s", rendered)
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
