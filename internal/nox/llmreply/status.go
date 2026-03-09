package llmreply

import "fmt"

type State string

const (
	StateWorking         State = "working"
	StateIdle            State = "idle"
	StateFinished        State = "finished"
	StateRequestDecision State = "request_decision"
)

func (s State) IsValid() bool {
	switch s {
	case StateWorking, StateIdle, StateFinished, StateRequestDecision:
		return true
	default:
		return false
	}
}

func ParseStatusState(v string) (State, error) {
	s := State(v)
	if !s.IsValid() {
		return "", fmt.Errorf("invalid status state %q", v)
	}
	return s, nil
}

type Status struct {
	State     State  `json:"state"`
	Summary   string `json:"summary,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
}
