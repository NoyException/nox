package agent

import (
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

type TaskSnapshot struct {
	Graph       *task.Graph                    `json:"graph"`
	AgentStates map[task.TaskID]llmreply.State `json:"agent_states"`
}
