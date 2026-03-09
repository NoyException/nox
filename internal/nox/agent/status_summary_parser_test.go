package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/llmreply"
)

func TestExtractStatus(t *testing.T) {
	in := "<status>\nstate: idle\nsummary: hello\nreasoning: finished current step and waiting for more input\n</status>\n<close>none</close>"
	s, rest, err := llmreply.ExtractStatus(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s.State != "idle" {
		t.Fatalf("state=%q", s.State)
	}
	if s.Summary != "hello" {
		t.Fatalf("summary=%q", s.Summary)
	}
	if s.Reasoning != "finished current step and waiting for more input" {
		t.Fatalf("reasoning=%q", s.Reasoning)
	}
	if rest == "" {
		t.Fatalf("rest empty")
	}
}

func TestExtractStatus_InvalidState(t *testing.T) {
	in := "<status>\nstate: blocked\nsummary: hello\nreasoning: need help\n</status>"
	_, _, err := llmreply.ExtractStatus(in)
	if err == nil || !strings.Contains(err.Error(), "invalid status.state") {
		t.Fatalf("expected invalid state error, got %v", err)
	}
}

func TestExtractStatus_WorkingAllowsEmptyReasoning(t *testing.T) {
	in := "<status>\nstate: working\nsummary: still executing the previous plan\nreasoning:\n</status>"
	s, _, err := llmreply.ExtractStatus(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s.State != llmreply.StateWorking {
		t.Fatalf("state=%q", s.State)
	}
	if s.Reasoning != "" {
		t.Fatalf("reasoning=%q, want empty", s.Reasoning)
	}
}

func TestReasoningMem_SkipsEmptyWorkingReasoning(t *testing.T) {
	var mem llmreply.ReasoningMem
	mem.AppendLLMReply(&llmreply.LLMReply{
		Status: llmreply.Status{
			State:     llmreply.StateWorking,
			Summary:   "still executing the previous plan",
			Reasoning: "",
		},
	}, 1710000000)
	if len(mem.Entries) != 0 {
		t.Fatalf("entries=%#v, want empty", mem.Entries)
	}
}

func TestReasoningMem_SkipsRepliesWithParseErrors(t *testing.T) {
	var mem llmreply.ReasoningMem
	mem.AppendLLMReply(&llmreply.LLMReply{
		Status: llmreply.Status{
			State:   llmreply.StateFinished,
			Summary: "mock response",
		},
		ParseErrors: []string{"status: status.reasoning is required unless state is working"},
	}, 1710000001)
	if len(mem.Entries) != 0 {
		t.Fatalf("entries=%#v, want empty", mem.Entries)
	}
}

func TestParseLLMReply_FinishedWithoutActionsDoesNotReportActionParseError(t *testing.T) {
	reply := llmreply.ParseLLMReply("" +
		"<status>\nstate: finished\nsummary: mock response\nreasoning: implemented the requested change and verified it.\n</status>\n" +
		"<next_wake>1s</next_wake>\n" +
		"<close>none</close>\n")
	if len(reply.Actions) != 0 {
		t.Fatalf("actions=%#v, want empty", reply.Actions)
	}
	for _, err := range reply.ParseErrors {
		if strings.Contains(err, "no fenced action blocks found") {
			t.Fatalf("unexpected action parse error: %#v", reply.ParseErrors)
		}
	}
}
