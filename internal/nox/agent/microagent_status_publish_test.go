package agent

import (
	"testing"

	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type countingOverviewProvider struct {
	staticOverviewProvider
	calls       int
	speechCalls int
	lastSpeech  string
}

func (p *countingOverviewProvider) UpdateAgentStatus(sid session.ID, status llmreply.Status, blocked bool) error {
	p.calls++
	return p.staticOverviewProvider.UpdateAgentStatus(sid, status, blocked)
}

func (p *countingOverviewProvider) EmitAgentSpeech(_ session.ID, speech string) error {
	p.speechCalls++
	p.lastSpeech = speech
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
