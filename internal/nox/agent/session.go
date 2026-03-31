package agent

import (
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type SessionSnapshot struct {
	Graph       *session.Graph                     `json:"graph"`
	AgentStates map[session.ID]llmreply.AgentState `json:"agent_states"`
}
