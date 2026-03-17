package llmreply

import (
	"strings"
	"testing"
)

func TestExtractWorkingMemory(t *testing.T) {
	in := "<working_memory>\nkeep the verified facts\nnext: continue from the latest filesystem result\n</working_memory>\n<status>\nstate: idle\nsummary: hello\n</status>"
	mem, rest, err := ExtractWorkingMemory(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !strings.Contains(mem, "keep the verified facts") || !strings.Contains(mem, "next: continue") {
		t.Fatalf("working_memory=%q", mem)
	}
	if rest == "" || !strings.Contains(rest, "<status>") {
		t.Fatalf("rest=%q", rest)
	}
}

func TestExtractStatus(t *testing.T) {
	in := "<status>\nstate: idle\nsummary: hello\nspeech: finished current step and waiting for more input\n</status>\n<cancel>none</cancel>"
	s, rest, err := ExtractStatus(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s.State != "idle" {
		t.Fatalf("state=%q", s.State)
	}
	if s.Summary != "hello" {
		t.Fatalf("summary=%q", s.Summary)
	}
	if s.Speech != "finished current step and waiting for more input" {
		t.Fatalf("speech=%q", s.Speech)
	}
	if rest == "" {
		t.Fatalf("rest empty")
	}
}

func TestExtractStatus_InvalidState(t *testing.T) {
	in := "<status>\nstate: blocked\nsummary: hello\nspeech: need help\n</status>"
	_, _, err := ExtractStatus(in)
	if err == nil || !strings.Contains(err.Error(), "invalid status.state") {
		t.Fatalf("expected invalid state error, got %v", err)
	}
}

func TestExtractStatus_WorkingAllowsEmptyReasoning(t *testing.T) {
	in := "<status>\nstate: working\nsummary: still executing the previous plan\nspeech:\n</status>"
	s, _, err := ExtractStatus(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s.State != StateWorking {
		t.Fatalf("state=%q", s.State)
	}
	if s.Speech != "" {
		t.Fatalf("speech=%q, want empty", s.Speech)
	}
}

func TestExtractStatus_AllowsOmittedReasoning(t *testing.T) {
	in := "<status>\nstate: idle\nsummary: waiting for input\n</status>"
	s, _, err := ExtractStatus(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s.State != StateIdle {
		t.Fatalf("state=%q", s.State)
	}
	if s.Speech != "" {
		t.Fatalf("speech=%q, want empty", s.Speech)
	}
}

func TestReasoningMem_SkipsEmptyWorkingReasoning(t *testing.T) {
	var mem ReasoningMem
	mem.AppendLLMReply(&LLMReply{
		Status: Status{
			State:   StateWorking,
			Summary: "still executing the previous plan",
			Speech:  "",
		},
	}, replyEnvelope("keep plan", "working", "still executing the previous plan", "", "1s", "none", ""), 1710000000, 1)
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
	}, "<working_memory>\nbad\n</working_memory>", 1710000001, 1)
	if len(mem.Entries) != 0 {
		t.Fatalf("entries=%#v, want empty", mem.Entries)
	}
}

func TestReasoningMem_SkipsRepliesWithOmittedReasoning(t *testing.T) {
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
	reply := mustParseReply(t, replyEnvelope(
		"implemented the requested change and the next turn can stay idle unless a new request arrives.",
		"finished",
		"mock response",
		"implemented the requested change and verified it.",
		"1s",
		"none",
		"",
	))
	if !reply.WorkingMemorySet || !strings.Contains(reply.WorkingMemory, "implemented the requested change") {
		t.Fatalf("working_memory=%q set=%v", reply.WorkingMemory, reply.WorkingMemorySet)
	}
	if reply.Script != "" {
		t.Fatalf("script=%q, want empty", reply.Script)
	}
	for _, err := range reply.ParseErrors {
		if strings.Contains(err, "no script tail found") {
			t.Fatalf("unexpected script parse error: %#v", reply.ParseErrors)
		}
	}
}
