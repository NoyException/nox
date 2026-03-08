package llmreply

import (
	"testing"

	"github.com/nox/internal/nox/action"
)

func TestParseLLMReplyToActions_AddChild(t *testing.T) {
	actions, err := ParseLLMReplyToActions("```add_child\n{\"summary\":\"拆分子任务\",\"deps\":[1,2],\"splittable\":true}\n```")
	if err != nil {
		t.Fatalf("ParseLLMReplyToActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(actions))
	}
	act := actions[0]
	if act.Kind != action.KindAddChild || act.AddChild == nil {
		t.Fatalf("expected add_child action, got %#v", act)
	}
	if act.AddChild.Summary != "拆分子任务" {
		t.Fatalf("summary = %q", act.AddChild.Summary)
	}
	if len(act.AddChild.Deps) != 2 || act.AddChild.Deps[0] != 1 || act.AddChild.Deps[1] != 2 {
		t.Fatalf("deps = %#v", act.AddChild.Deps)
	}
	if act.AddChild.Splittable == nil || !*act.AddChild.Splittable {
		t.Fatalf("splittable = %#v", act.AddChild.Splittable)
	}
}

func TestParseLLMReplyToActions_AddChildRequiresSummary(t *testing.T) {
	_, err := ParseLLMReplyToActions("```add_child\n{\"deps\":[1]}\n```")
	if err == nil {
		t.Fatalf("expected parse error for missing summary")
	}
}
