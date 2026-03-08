package agent

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/llmreply"
)

func TestParseLLMReplyToActions_MultipleBlocks(t *testing.T) {
	reply := "" +
		"```tool\n" +
		"{\"name\":\"echo\",\"input\":{\"method\":\"echo\",\"text\":\"hi\"}}\n" +
		"```\n" +
		"```finish\n" +
		"{\"reason\":\"done\"}\n" +
		"```\n"

	acts, err := llmreply.ParseLLMReplyToActions(reply)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(acts) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(acts))
	}
	if acts[0].Kind != action.KindTool || acts[0].Tool == nil {
		t.Fatalf("expected tool action, got %#v", acts[0])
	}
	if acts[0].Tool.Name != "echo" {
		t.Fatalf("expected tool name echo, got %q", acts[0].Tool.Name)
	}
	if acts[1].Kind != action.KindFinish || acts[1].Finish == nil {
		t.Fatalf("expected finish action, got %#v", acts[1])
	}
	if acts[1].Finish.Reason != "done" {
		t.Fatalf("expected finish reason done, got %#v", acts[1].Finish)
	}
	if !strings.Contains(acts[0].RawText, "```tool") || !strings.Contains(acts[1].RawText, "```finish") {
		t.Fatalf("expected raw fenced text on parsed actions, got %#v %#v", acts[0].RawText, acts[1].RawText)
	}
}

func TestParseLLMReplyToActions_ToolRequiresTopLevelName(t *testing.T) {
	reply := "```tool\n{\"input\":{\"method\":\"list\"}}\n```"
	_, err := llmreply.ParseLLMReplyToActions(reply)
	if err == nil {
		t.Fatal("expected error for missing name")
	}
	if !strings.Contains(err.Error(), "tool json: name is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseLLMReplyToActions_ToolRejectsWrappedRequestShape(t *testing.T) {
	reply := "```tool\n{\"request\":{\"name\":\"echo\",\"input\":{}}}\n```"
	_, err := llmreply.ParseLLMReplyToActions(reply)
	if err == nil {
		t.Fatal("expected error for wrapped request shape")
	}
	if !strings.Contains(err.Error(), "tool json: name is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExtractLogCleanup_RemovesBlockAndParsesIDs(t *testing.T) {
	reply := "" +
		"<status>\nstate: working\nsummary: 已完成整理。\nreasoning: 已完成整理并准备继续执行下一步动作。\n</status>\n" +
		"<next_wake>2s</next_wake>\n" +
		"<log_cleanup>d2, r1, e3, d2</log_cleanup>\n" +
		"```finish\n{\"reason\":\"done\"}\n```\n"

	dropIDs, rest, err := llmreply.ExtractLogCleanup(reply)
	if err != nil {
		t.Fatalf("ExtractLogCleanup: %v", err)
	}
	if !reflect.DeepEqual(dropIDs, []string{"d2", "e3", "r1"}) {
		t.Fatalf("unexpected drop ids: %#v", dropIDs)
	}
	if strings.Contains(rest, "<log_cleanup>") || strings.Contains(rest, "d2, r1") {
		t.Fatalf("expected log_cleanup block removed, got %q", rest)
	}
}

func TestExtractLogCleanup_AcceptsNone(t *testing.T) {
	dropIDs, rest, err := llmreply.ExtractLogCleanup("<log_cleanup>none</log_cleanup>\n```finish\n{}\n```")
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

func TestExtractLogCleanup_RejectsInvalidID(t *testing.T) {
	_, _, err := llmreply.ExtractLogCleanup("<log_cleanup>x1</log_cleanup>")
	if err == nil {
		t.Fatal("expected error for invalid cleanup id")
	}
	if !strings.Contains(err.Error(), "invalid log_cleanup id") {
		t.Fatalf("unexpected error: %v", err)
	}
}
