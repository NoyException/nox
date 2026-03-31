package runtime

import (
	"sort"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) Overview() *session.Overview {
	graph := session.NewGraph()
	if r != nil && r.store != nil && r.store.Graph != nil {
		graph = r.store.Graph.Clone()
	}
	agentStatuses := make(map[session.ID]llmreply.AgentStatus)
	sessionLastInputAt := map[session.ID]time.Time{}
	if r != nil {
		r.mu.Lock()
		for sid, st := range r.agentStatuses {
			agentStatuses[sid] = st
		}
		for sid, ts := range r.sessionLastInputAt {
			sessionLastInputAt[sid] = ts
		}
		r.mu.Unlock()
	}
	return &session.Overview{
		Graph:         graph,
		AgentStatuses: agentStatuses,
		SessionOrder:  sessionOrderFromLastInputMap(graph, sessionLastInputAt),
	}
}

func (r *Runtime) agentIDForSession(sid session.ID) (agent.AgentID, bool) {
	if r == nil || sid == 0 {
		return 0, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store == nil {
		return 0, false
	}
	aid, ok := r.store.AgentForSession(sid)
	return aid, ok
}

func sessionOrderFromLastInputRecords(graph *session.Graph, records []persist.SessionRecord) []session.ID {
	if graph == nil || len(graph.Sessions) == 0 {
		return nil
	}
	lastInputAt := make(map[session.ID]time.Time, len(records))
	for _, record := range records {
		sid := session.ID(record.SessionID)
		if sid == 0 {
			continue
		}
		if _, ok := graph.Get(sid); !ok {
			continue
		}
		if current := lastInputAt[sid]; current.Before(record.LastUserInputAt) {
			lastInputAt[sid] = record.LastUserInputAt
		}
	}
	return sessionOrderFromLastInputMap(graph, lastInputAt)
}

func runtimeSessionOrderLess(sessionLastInputAt map[session.ID]time.Time, left session.ID, right session.ID) bool {
	leftAt := sessionLastInputAt[left]
	rightAt := sessionLastInputAt[right]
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

func sessionOrderFromLastInputMap(graph *session.Graph, lastInputAt map[session.ID]time.Time) []session.ID {
	if graph == nil || len(graph.Sessions) == 0 {
		return nil
	}
	order := make([]session.ID, 0, len(graph.Sessions))
	for sid := range graph.Sessions {
		order = append(order, sid)
	}
	sort.Slice(order, func(i, j int) bool {
		return runtimeSessionOrderLess(lastInputAt, order[i], order[j])
	})
	return order
}
