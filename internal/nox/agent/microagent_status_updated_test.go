package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestFormatDiagnosticSnapshot_IsHumanReadable(t *testing.T) {
	msg := formatDiagnosticSnapshot(7, 11, "openai", "gpt-4o-mini", event.AgentDiagnosticSnapshotPayload{
		RequestID:       "req-1",
		Blocked:         true,
		StatusBlocked:   true,
		ApprovalBlocked: false,
		LLMInFlight:     true,
		LocalContext: LocalContext{
			SelfStatus:     llmreply.AgentStatus{State: llmreply.StateIdle, Target: "waiting for parent"},
			LLMParseErrors: []string{"missing `state:` line"},
		},
	})

	wants := []string{
		"diagnostic: agent check",
		"request_id: req-1",
		"session: 7",
		"agent: 11",
		"provider: openai",
		"model: gpt-4o-mini",
		"blocked: true",
		"status_blocked: true",
		"approval_blocked: false",
		"llm_in_flight: true",
		"self: idle - waiting for parent",
		"llm_parse_error: missing `state:` line",
	}
	for _, want := range wants {
		if !strings.Contains(msg, want) {
			t.Fatalf("diagnostic missing %q in %q", want, msg)
		}
	}
	if strings.Contains(msg, `{"`) {
		t.Fatalf("diagnostic should not look like raw json: %q", msg)
	}
}
