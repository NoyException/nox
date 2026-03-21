package llmreply

import (
	"strings"
	"testing"
)

func TestParseLLMReply_InvalidState(t *testing.T) {
	reply := ParseLLMReply("<reply>\n<state>blocked</state>\n<target>hello</target>\n<speak_ab12>\nneed help\n</speak_ab12>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "invalid status.state") {
		t.Fatalf("expected invalid state error, got %#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_AllowsOmittedSpeakForWorking(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>working</state>\n<target>hello</target>\n<script_cd34 lang=\"starlark\">\nprint(\"ok\")\n</script_cd34>\n</reply>")
	if reply.Status.Speech != "" {
		t.Fatalf("speech=%q, want empty", reply.Status.Speech)
	}
	if !strings.Contains(reply.Script, "print(\"ok\")") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestReasoningMem_SkipsEmptyWorkingSpeech(t *testing.T) {
	var mem ReasoningMem
	mem.AppendLLMReply(&LLMReply{
		Status: Status{
			State:  StateWorking,
			Target: "still executing the previous plan",
			Speech: "",
		},
	}, replyEnvelope("", "working", "still executing the previous plan", "", "", "", ""), 1710000000, 1)
	if len(mem.Entries) != 1 {
		t.Fatalf("entries=%#v, want one preserved assistant reply", mem.Entries)
	}
}

func TestReasoningMem_SkipsRepliesWithParseErrors(t *testing.T) {
	var mem ReasoningMem
	mem.AppendLLMReply(&LLMReply{
		Status: Status{
			State:  StateFinished,
			Target: "mock response",
		},
		ParseErrors: []string{"status: some parse error"},
	}, "<reply>\n<state>nope</state>\n</reply>", 1710000001, 1)
	if len(mem.Entries) != 0 {
		t.Fatalf("entries=%#v, want empty", mem.Entries)
	}
}

func TestReasoningMem_SkipsRepliesWithOmittedContent(t *testing.T) {
	var mem ReasoningMem
	mem.AppendLLMReply(&LLMReply{
		Status: Status{
			State:  StateIdle,
			Target: "waiting for input",
		},
	}, "", 1710000002, 1)
	if len(mem.Entries) != 0 {
		t.Fatalf("entries=%#v, want empty", mem.Entries)
	}
}

func TestParseLLMReply_FinishedWithoutScriptDoesNotReportScriptParseError(t *testing.T) {
	reply := mustParseReply(t, replyEnvelope("", "finished", "mock response", "implemented the requested change and verified it.", "", "", ""))
	if reply.Script != "" {
		t.Fatalf("script=%q, want empty", reply.Script)
	}
	for _, err := range reply.ParseErrors {
		if strings.Contains(err, "script") {
			t.Fatalf("unexpected script parse error: %#v", reply.ParseErrors)
		}
	}
}
