package llmreply

import (
	"strings"
	"testing"
)

func TestParseLLMReply_ParsesWorkingReplyWithScript(t *testing.T) {
	reply := mustParseReply(t, replyEnvelope("", "working", "inspecting current file state", "", "", "", "text = fs.read_text(\"go.mod\")\nprint(text)"))
	if reply.Status.State != StateWorking {
		t.Fatalf("state=%q", reply.Status.State)
	}
	if !strings.Contains(reply.Script, "fs.read_text(\"go.mod\")") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestParseLLMReply_RequiresSpeakForNonWorkingStates(t *testing.T) {
	reply := ParseLLMReply("state: idle\nsummary: waiting for input")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "speak") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsScriptForNonWorkingStates(t *testing.T) {
	reply := ParseLLMReply("state: idle\nsummary: waiting\nspeak: waiting\n[starlark_begin]\nprint(\"nope\")")
	if len(reply.ParseErrors) == 0 || !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "[starlark_begin]") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsUnexpectedTrailingContent(t *testing.T) {
	reply := ParseLLMReply("state: working\nsummary: ok\nextra: nope")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "speak") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}
