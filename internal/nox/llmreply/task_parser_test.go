package llmreply

import (
	"testing"

	"github.com/nox/internal/nox/action"
)

func TestParseLLMReplyToActions_TaskAddChild(t *testing.T) {
	actions, err := ParseLLMReplyToActions("```task\nmethod: add_child\nsummary: split subtask\ndeps: 1, 2\nsplittable: true\n```")
	if err != nil {
		t.Fatalf("ParseLLMReplyToActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(actions))
	}
	act := actions[0]
	if act.Kind != action.KindTask || act.Task == nil {
		t.Fatalf("expected task action, got %#v", act)
	}
	if act.Task.Method != "add_child" {
		t.Fatalf("method = %q", act.Task.Method)
	}
	if act.Task.Summary != "split subtask" {
		t.Fatalf("summary = %q", act.Task.Summary)
	}
	if len(act.Task.Deps) != 2 || act.Task.Deps[0] != 1 || act.Task.Deps[1] != 2 {
		t.Fatalf("deps = %#v", act.Task.Deps)
	}
	if act.Task.Splittable == nil || !*act.Task.Splittable {
		t.Fatalf("splittable = %#v", act.Task.Splittable)
	}
}

func TestParseLLMReplyToActions_TaskAddChildRequiresSummary(t *testing.T) {
	_, err := ParseLLMReplyToActions("```task\nmethod: add_child\ndeps: 1\n```")
	if err == nil {
		t.Fatalf("expected parse error for missing summary")
	}
}
