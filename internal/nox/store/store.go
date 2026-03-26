package store

import (
	"encoding/json"
	"fmt"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

type MemStore struct {
	Graph  *session.Graph
	Agents map[agent.AgentID]session.ID
}

func NewMemStore() *MemStore {
	return &MemStore{Graph: session.NewGraph(), Agents: map[agent.AgentID]session.ID{}}
}

// AgentForSession finds the agent currently bound to a session.
// Returns (0,false) if none exists.
func (s *MemStore) AgentForSession(sid session.ID) (agent.AgentID, bool) {
	for aid, bound := range s.Agents {
		if bound == sid {
			return aid, true
		}
	}
	return 0, false
}

// SessionForAgent returns the session currently bound to an agent.
func (s *MemStore) SessionForAgent(aid agent.AgentID) (session.ID, bool) {
	tid, ok := s.Agents[aid]
	return tid, ok
}

// Apply replays an event into the in-memory state.
//
// Notes:
// - Events are expected to be applied in seq order.
// - Unknown event types are ignored for forward-compatibility.
func (s *MemStore) Apply(evt event.Event) error {
	if s == nil {
		return fmt.Errorf("store is nil")
	}
	if s.Graph == nil {
		s.Graph = session.NewGraph()
	}
	if s.Agents == nil {
		s.Agents = map[agent.AgentID]session.ID{}
	}

	switch evt.Type {
	case event.TypeSessionCreated:
		if evt.SessionID == nil {
			return fmt.Errorf("session_created missing session_id")
		}
		// Decode payload as {"session": { ...session.Session... }}.
		var p struct {
			Session session.Session `json:"session"`
		}
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		if p.Session.ID == 0 {
			p.Session.ID = session.ID(*evt.SessionID)
		}
		// If the event contains a status, keep it; otherwise infer based on deps.
		if p.Session.Status == "" {
			p.Session.Status = session.StatusPending
		}
		if p.Session.Parent != nil {
			return s.Graph.AddChild(*p.Session.Parent, &p.Session)
		}
		return s.Graph.Add(&p.Session)

	case event.TypeSessionDeleted:
		if evt.SessionID == nil {
			return fmt.Errorf("session_deleted missing session_id")
		}
		var p event.SessionDeletedPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		deleteIDs := make([]session.ID, 0, len(p.DeletedSessionIDs))
		for _, rawID := range p.DeletedSessionIDs {
			if rawID == 0 {
				continue
			}
			deleteIDs = append(deleteIDs, session.ID(rawID))
		}
		if len(deleteIDs) == 0 {
			deleteIDs = append(deleteIDs, session.ID(*evt.SessionID))
		}
		if err := s.Graph.DeleteSessions(deleteIDs); err != nil {
			return err
		}
		deleteSet := make(map[session.ID]struct{}, len(deleteIDs))
		for _, tid := range deleteIDs {
			deleteSet[tid] = struct{}{}
		}
		for aid, bound := range s.Agents {
			if _, ok := deleteSet[bound]; ok {
				delete(s.Agents, aid)
			}
		}
		return nil

	case event.TypeSessionStatusChanged:
		if evt.SessionID == nil {
			return fmt.Errorf("session_status_changed missing session_id")
		}
		t, ok := s.Graph.Get(session.ID(*evt.SessionID))
		if !ok {
			return fmt.Errorf("unknown session %d", *evt.SessionID)
		}
		var p event.SessionStatusChangedPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		t.Status = session.Status(p.To)
		return nil

	case event.TypeSessionApprovalBlocked:
		if evt.SessionID == nil {
			return fmt.Errorf("session_blocked missing session_id")
		}
		if _, ok := s.Graph.Get(session.ID(*evt.SessionID)); !ok {
			return fmt.Errorf("unknown session %d", *evt.SessionID)
		}
		return nil

	case event.TypeSessionApprovalUnblocked:
		if evt.SessionID == nil {
			return fmt.Errorf("session_unblocked missing session_id")
		}
		if _, ok := s.Graph.Get(session.ID(*evt.SessionID)); !ok {
			return fmt.Errorf("unknown session %d", *evt.SessionID)
		}
		return nil

	case event.TypePatchApplied:
		if evt.SessionID == nil {
			return fmt.Errorf("patch_applied missing session_id")
		}
		var p struct {
			Patch session.Patch `json:"patch"`
		}
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		return s.Graph.PatchSession(session.ID(*evt.SessionID), p.Patch)

	case event.TypeAgentSpawned:
		if evt.AgentID == nil {
			return fmt.Errorf("agent_spawned missing agent_id")
		}
		var p event.AgentSpawnedPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		s.Agents[agent.AgentID(*evt.AgentID)] = session.ID(p.SessionID)
		return nil
	default:
		return nil
	}
}

func (s *MemStore) ReadySessions() []*session.Session {
	var out []*session.Session
	for _, t := range s.Graph.Sessions {
		if t.Status == session.StatusPending && s.Graph.DepsFinished(t) {
			out = append(out, t)
		}
	}
	return out
}
