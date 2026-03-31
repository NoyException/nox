package llmreply

import "fmt"

type AgentState string

const (
	StateWorking         AgentState = "working"
	StateIdle            AgentState = "idle"
	StateFinished        AgentState = "finished"
	StateRequestDecision AgentState = "request_decision"
)

func (s AgentState) IsValid() bool {
	switch s {
	case StateWorking, StateIdle, StateFinished, StateRequestDecision:
		return true
	default:
		return false
	}
}

func ParseStatusState(v string) (AgentState, error) {
	s := AgentState(v)
	if !s.IsValid() {
		return "", fmt.Errorf("invalid status state %q", v)
	}
	return s, nil
}

type AgentStatus struct {
	State  AgentState `json:"state"`
	Target string     `json:"target,omitempty"`
	Speech string     `json:"speech,omitempty"`
}
