package task

import "github.com/nox/internal/nox/llmreply"

type Overview struct {
	Graph         *Graph                     `json:"graph"`
	AgentStatuses map[TaskID]llmreply.Status `json:"agent_statuses"`
}

func (o Overview) DisplayStatus(tid TaskID) string {
	if o.Graph == nil {
		return ""
	}
	t, ok := o.Graph.Get(tid)
	if !ok {
		return ""
	}
	if t.Status != StatusRunning {
		return string(t.Status)
	}
	if o.AgentStatuses == nil {
		return string(t.Status)
	}
	s, ok := o.AgentStatuses[tid]
	if !ok || s.State == "" {
		return string(t.Status)
	}
	return string(s.State)
}

type OverviewProvider interface {
	Overview() *Overview
	UpdateAgentStatus(tid TaskID, status llmreply.Status, blocked bool) error
}
