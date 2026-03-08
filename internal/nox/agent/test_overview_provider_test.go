package agent

import (
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

type staticOverviewProvider struct {
	overview *task.Overview
}

func (p staticOverviewProvider) Overview() *task.Overview {
	if p.overview == nil {
		return &task.Overview{Graph: task.NewGraph(), AgentStatuses: map[task.TaskID]llmreply.Status{}}
	}
	return p.overview
}

func (p staticOverviewProvider) UpdateAgentStatus(tid task.TaskID, status llmreply.Status, _ bool) error {
	overview := p.Overview()
	if overview.AgentStatuses == nil {
		overview.AgentStatuses = map[task.TaskID]llmreply.Status{}
	}
	overview.AgentStatuses[tid] = status
	return nil
}
