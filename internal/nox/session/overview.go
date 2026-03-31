package session

import "github.com/nox/internal/nox/llmreply"

type Overview struct {
	Graph         *Graph                      `json:"graph"`
	AgentStatuses map[ID]llmreply.AgentStatus `json:"agent_statuses"`
	SessionOrder  []ID                        `json:"session_order,omitempty"`
}

func (o Overview) DisplayStatus(sid ID) string {
	if o.Graph == nil {
		return ""
	}
	t, ok := o.Graph.Get(sid)
	if !ok {
		return ""
	}
	if t.Status != StatusRunning {
		return string(t.Status)
	}
	if o.AgentStatuses == nil {
		return string(t.Status)
	}
	s, ok := o.AgentStatuses[sid]
	if !ok || s.State == "" {
		return string(t.Status)
	}
	return string(s.State)
}

type OverviewSource interface {
	Overview() *Overview
}

type OverviewProvider interface {
	Overview() *Overview
	UpdateAgentStatus(sid ID, status llmreply.AgentStatus, blocked bool, safePoint bool) error
}
