package agent

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
)

func TestParseLLMReplyToActions_MultipleBlocks(t *testing.T) {
	reply := "" +
		"```tool\n" +
		"{\"name\":\"echo\",\"input\":{\"method\":\"echo\",\"text\":\"hi\"}}\n" +
		"```\n" +
		"```finish\n" +
		"{\"reason\":\"done\"}\n" +
		"```\n"

	acts, err := ParseLLMReplyToActions(reply)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(acts) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(acts))
	}
	toolAct, ok := acts[0].(action.ToolAction)
	if !ok {
		t.Fatalf("expected ToolAction, got %T", acts[0])
	}
	if toolAct.Request.Name != "echo" {
		t.Fatalf("expected tool name echo, got %q", toolAct.Request.Name)
	}
	if _, ok := acts[1].(action.FinishAction); !ok {
		t.Fatalf("expected FinishAction, got %T", acts[1])
	}
}

func TestParseLLMReplyToActions_ToolRequiresTopLevelName(t *testing.T) {
	reply := "```tool\n{\"input\":{\"method\":\"list\"}}\n```"
	_, err := ParseLLMReplyToActions(reply)
	if err == nil {
		t.Fatal("expected error for missing name")
	}
	if !strings.Contains(err.Error(), "tool json: name is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseLLMReplyToActions_ToolRejectsWrappedRequestShape(t *testing.T) {
	reply := "```tool\n{\"request\":{\"name\":\"echo\",\"input\":{}}}\n```"
	_, err := ParseLLMReplyToActions(reply)
	if err == nil {
		t.Fatal("expected error for wrapped request shape")
	}
	if !strings.Contains(err.Error(), "tool json: name is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExtractLogCleanup_RemovesBlockAndParsesIDs(t *testing.T) {
	reply := "" +
		"<status_summary>\nstate: working\nsummary: 已完成整理并准备继续执行下一步动作。\n</status_summary>\n" +
		"<next_wake>2s</next_wake>\n" +
		"<log_cleanup>d2, r1, m3, d2</log_cleanup>\n" +
		"```finish\n{\"reason\":\"done\"}\n```\n"

	dropIDs, rest, err := ExtractLogCleanup(reply)
	if err != nil {
		t.Fatalf("ExtractLogCleanup: %v", err)
	}
	if !reflect.DeepEqual(dropIDs, []string{"d2", "m3", "r1"}) {
		t.Fatalf("unexpected drop ids: %#v", dropIDs)
	}
	if strings.Contains(rest, "<log_cleanup>") || strings.Contains(rest, "d2, r1") {
		t.Fatalf("expected log_cleanup block removed, got %q", rest)
	}
}

func TestExtractLogCleanup_AcceptsNone(t *testing.T) {
	dropIDs, rest, err := ExtractLogCleanup("<log_cleanup>none</log_cleanup>\n```finish\n{}\n```")
	if err != nil {
		t.Fatalf("ExtractLogCleanup: %v", err)
	}
	if len(dropIDs) != 0 {
		t.Fatalf("expected no drop ids, got %#v", dropIDs)
	}
	if !strings.Contains(rest, "```finish") {
		t.Fatalf("expected remaining action block, got %q", rest)
	}
}

func TestExtractLogCleanup_AcceptsLegacyDropPrefix(t *testing.T) {
	dropIDs, _, err := ExtractLogCleanup("<log_cleanup>drop: d2, r1, m3, d2</log_cleanup>")
	if err != nil {
		t.Fatalf("ExtractLogCleanup legacy compatibility: %v", err)
	}
	if !reflect.DeepEqual(dropIDs, []string{"d2", "m3", "r1"}) {
		t.Fatalf("unexpected legacy drop ids: %#v", dropIDs)
	}
}

func TestExtractLogCleanup_RejectsInvalidID(t *testing.T) {
	_, _, err := ExtractLogCleanup("<log_cleanup>x1</log_cleanup>")
	if err == nil {
		t.Fatal("expected error for invalid cleanup id")
	}
	if !strings.Contains(err.Error(), "invalid log_cleanup id") {
		t.Fatalf("unexpected error: %v", err)
	}
}
