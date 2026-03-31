package agent

import (
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type staticOverviewProvider struct {
	overview *session.Overview
}

func (p staticOverviewProvider) Overview() *session.Overview {
	if p.overview == nil {
		return &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}
	}
	return p.overview
}

func (p staticOverviewProvider) UpdateAgentStatus(sid session.ID, status llmreply.AgentStatus, _ bool, _ bool) error {
	overview := p.Overview()
	if overview.AgentStatuses == nil {
		overview.AgentStatuses = map[session.ID]llmreply.AgentStatus{}
	}
	overview.AgentStatuses[sid] = status
	return nil
}
