package llmreply

import (
	"strings"
	"testing"
)

func TestExtractStatus(t *testing.T) {
	in := "state: idle\nsummary: hello\nspeak: finished current step\n[starlark_begin]\nprint(\"unused\")"
	s, rest, err := ExtractStatus(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	speech, rest, err := ExtractSpeech(rest)
	if err != nil {
		t.Fatalf("unexpected speech err: %v", err)
	}
	s.Speech = speech
	if s.State != StateIdle {
		t.Fatalf("state=%q", s.State)
	}
	if s.Summary != "hello" {
		t.Fatalf("summary=%q", s.Summary)
	}
	if s.Speech != "finished current step" {
		t.Fatalf("speech=%q", s.Speech)
	}
	if !strings.Contains(rest, starlarkBeginMarker) {
		t.Fatalf("rest=%q", rest)
	}
}

func TestExtractStatus_InvalidState(t *testing.T) {
	in := "state: blocked\nsummary: hello\nspeak: need help"
	_, _, err := ExtractStatus(in)
	if err == nil || !strings.Contains(err.Error(), "invalid status.state") {
		t.Fatalf("expected invalid state error, got %v", err)
	}
}

func TestExtractSpeech_AllowsOmissionForWorking(t *testing.T) {
	speech, rest, err := ExtractSpeech("[starlark_begin]\nprint(\"ok\")")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if speech != "" {
		t.Fatalf("speech=%q, want empty", speech)
	}
	if !strings.Contains(rest, starlarkBeginMarker) {
		t.Fatalf("rest=%q", rest)
	}
}

func TestReasoningMem_SkipsEmptyWorkingSpeech(t *testing.T) {
	var mem ReasoningMem
	mem.AppendLLMReply(&LLMReply{
		Status: Status{
			State:   StateWorking,
			Summary: "still executing the previous plan",
			Speech:  "",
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
			State:   StateFinished,
			Summary: "mock response",
		},
		ParseErrors: []string{"status: some parse error"},
	}, "state: nope", 1710000001, 1)
	if len(mem.Entries) != 0 {
		t.Fatalf("entries=%#v, want empty", mem.Entries)
	}
}

func TestReasoningMem_SkipsRepliesWithOmittedContent(t *testing.T) {
	var mem ReasoningMem
	mem.AppendLLMReply(&LLMReply{
		Status: Status{
			State:   StateIdle,
			Summary: "waiting for input",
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
