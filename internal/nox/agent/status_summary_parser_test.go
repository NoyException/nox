package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/llmreply"
)

func TestExtractStatus(t *testing.T) {
	in := "<status>\nstate: idle\nsummary: hello\nreasoning: finished current step and waiting for more input\n</status>\n```finish\n{}\n```"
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
