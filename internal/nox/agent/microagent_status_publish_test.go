package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type countingOverviewProvider struct {
	staticOverviewProvider
	calls       int
	speechCalls int
	infoCalls   int
	lastSpeech  string
	lastInfo    string
}

func (p *countingOverviewProvider) UpdateAgentStatus(sid session.ID, status llmreply.Status, blocked bool, safePoint bool) error {
	p.calls++
	return p.staticOverviewProvider.UpdateAgentStatus(sid, status, blocked, safePoint)
}

func (p *countingOverviewProvider) EmitAgentSpeech(_ session.ID, speech string) error {
	p.speechCalls++
	p.lastSpeech = speech
	return nil
}

func (p *countingOverviewProvider) EmitSessionInfo(_ session.ID, text string) error {
	p.infoCalls++
	p.lastInfo = text
	return nil
}

func TestAgent_PublishStatus_DedupesUnchangedStatus(t *testing.T) {
	provider := &countingOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{
			overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.Status{}},
		},
	}
	a := NewAgentWithTools(1, 1, provider)

	a.publishStatus(true)
	if provider.calls != 0 {
		t.Fatalf("initial unchanged status should not republish, got %d calls", provider.calls)
	}

	a.local.SelfStatus = llmreply.Status{State: llmreply.StateWorking, Target: "working", Speech: "started"}
	a.publishStatus(false)
	a.publishStatus(false)

	if provider.calls != 1 {
		t.Fatalf("unchanged status should publish once, got %d calls", provider.calls)
	}
}

func TestAgent_PublishSpeech_UsesSeparateEmitter(t *testing.T) {
	provider := &countingOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{
			overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.Status{}},
		},
	}
	a := NewAgentWithTools(1, 1, provider)
	a.publishSpeech("hello")
	if provider.speechCalls != 1 {
		t.Fatalf("speech calls=%d want 1", provider.speechCalls)
	}
	if provider.lastSpeech != "hello" {
		t.Fatalf("speech=%q", provider.lastSpeech)
	}
}

func TestAgent_LogDiagnosticSnapshot_PublishesReadableDiagnosticWithProvider(t *testing.T) {
	provider := &countingOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{
			overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.Status{}},
		},
	}
	if err := provider.overview.Graph.Add(&session.Session{
		ID:       1,
		Status:   session.StatusRunning,
		Summary:  "t",
		Provider: "openai",
		Model:    "gpt-4o-mini",
	}); err != nil {
		t.Fatalf("add session: %v", err)
	}
	a := NewAgentWithTools(1, 1, provider)
	a.logDiagnosticSnapshot("req-1")
	if provider.infoCalls != 1 {
		t.Fatalf("info calls=%d want 1", provider.infoCalls)
	}
	for _, want := range []string{
		"diagnostic: agent check",
		"request_id: req-1",
		"provider: openai",
		"model: gpt-4o-mini",
		"blocked: true",
	} {
		if !strings.Contains(provider.lastInfo, want) {
			t.Fatalf("diagnostic info missing %q:\n%s", want, provider.lastInfo)
		}
	}
}
