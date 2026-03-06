package agent

import (
	"strings"
	"testing"
)

func TestExtractStatusSummary(t *testing.T) {
	in := "<status_summary>\nstate: idle\nsummary: hello\n</status_summary>\n```finish\n{}\n```"
	s, rest, err := ExtractStatusSummary(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s.State != "idle" {
		t.Fatalf("state=%q", s.State)
	}
	if s.Summary != "hello" {
		t.Fatalf("summary=%q", s.Summary)
	}
	if rest == "" {
		t.Fatalf("rest empty")
	}
}

func TestExtractStatusSummary_InvalidState(t *testing.T) {
	in := "<status_summary>\nstate: blocked\nsummary: hello\n</status_summary>"
	_, _, err := ExtractStatusSummary(in)
	if err == nil || !strings.Contains(err.Error(), "invalid status_summary.state") {
		t.Fatalf("expected invalid state error, got %v", err)
	}
}
