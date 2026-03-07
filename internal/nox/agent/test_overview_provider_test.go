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
