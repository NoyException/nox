package session

import (
	"sort"
	"time"

	"github.com/nox/internal/nox/llmreply"
)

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

func OrderLess(lastInputAt map[ID]time.Time, left ID, right ID) bool {
	leftAt := lastInputAt[left]
	rightAt := lastInputAt[right]
	leftHasTS := !leftAt.IsZero()
	rightHasTS := !rightAt.IsZero()
	if leftHasTS != rightHasTS {
		return !leftHasTS
	}
	if leftHasTS && !leftAt.Equal(rightAt) {
		return leftAt.After(rightAt)
	}
	return left > right
}

func OrderFromLastInputMap(graph *Graph, lastInputAt map[ID]time.Time) []ID {
	if graph == nil || len(graph.Sessions) == 0 {
		return nil
	}
	order := make([]ID, 0, len(graph.Sessions))
	for sid := range graph.Sessions {
		order = append(order, sid)
	}
	sort.Slice(order, func(i, j int) bool {
		return OrderLess(lastInputAt, order[i], order[j])
	})
	return order
}
