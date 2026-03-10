package store

import (
	"encoding/json"
	"fmt"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

type MemStore struct {
	Graph  *task.Graph
	Agents map[agent.AgentID]task.TaskID
}

func NewMemStore() *MemStore {
	return &MemStore{Graph: task.NewGraph(), Agents: map[agent.AgentID]task.TaskID{}}
}

// AgentForTask finds the agent currently bound to a task.
// Returns (0,false) if none exists.
func (s *MemStore) AgentForTask(tid task.TaskID) (agent.AgentID, bool) {
	for aid, bound := range s.Agents {
		if bound == tid {
			return aid, true
		}
	}
	return 0, false
}

// TaskForAgent returns the task currently bound to an agent.
func (s *MemStore) TaskForAgent(aid agent.AgentID) (task.TaskID, bool) {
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
		s.Graph = task.NewGraph()
	}
	if s.Agents == nil {
		s.Agents = map[agent.AgentID]task.TaskID{}
	}

	switch evt.Type {
	case event.TypeTaskCreated:
		if evt.TaskID == nil {
			return fmt.Errorf("task_created missing task_id")
		}
		// Decode payload as {"task": { ...task.Task... }}.
		var p struct {
			Task task.Task `json:"task"`
		}
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		if p.Task.ID == 0 {
			p.Task.ID = task.TaskID(*evt.TaskID)
		}
		// If the event contains a status, keep it; otherwise infer based on deps.
		if p.Task.Status == "" {
			p.Task.Status = task.StatusPending
		}
		if p.Task.Parent != nil {
			return s.Graph.AddChild(*p.Task.Parent, &p.Task)
		}
		return s.Graph.Add(&p.Task)

	case event.TypeTaskDeleted:
		if evt.TaskID == nil {
			return fmt.Errorf("task_deleted missing task_id")
		}
		tid := task.TaskID(*evt.TaskID)
		if err := s.Graph.DeleteTask(tid); err != nil {
			return err
		}
		for aid, bound := range s.Agents {
			if bound == tid {
				delete(s.Agents, aid)
			}
		}
		return nil

	case event.TypeTaskStatusChanged:
		if evt.TaskID == nil {
			return fmt.Errorf("task_status_changed missing task_id")
		}
		t, ok := s.Graph.Get(task.TaskID(*evt.TaskID))
		if !ok {
			return fmt.Errorf("unknown task %d", *evt.TaskID)
		}
		var p event.TaskStatusChangedPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		t.Status = task.Status(p.To)
		return nil

	case event.TypeTaskApprovalBlocked:
		if evt.TaskID == nil {
			return fmt.Errorf("task_blocked missing task_id")
		}
		if _, ok := s.Graph.Get(task.TaskID(*evt.TaskID)); !ok {
			return fmt.Errorf("unknown task %d", *evt.TaskID)
		}
		return nil

	case event.TypeTaskApprovalUnblocked:
		if evt.TaskID == nil {
			return fmt.Errorf("task_unblocked missing task_id")
		}
		if _, ok := s.Graph.Get(task.TaskID(*evt.TaskID)); !ok {
			return fmt.Errorf("unknown task %d", *evt.TaskID)
		}
		return nil

	case event.TypePatchApplied:
		if evt.TaskID == nil {
			return fmt.Errorf("patch_applied missing task_id")
		}
		var p struct {
			Patch task.Patch `json:"patch"`
		}
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		return s.Graph.PatchTask(task.TaskID(*evt.TaskID), p.Patch)

	case event.TypeAgentSpawned:
		if evt.AgentID == nil {
			return fmt.Errorf("agent_spawned missing agent_id")
		}
		var p event.AgentSpawnedPayload
		if err := json.Unmarshal(evt.Payload, &p); err != nil {
			return err
		}
		s.Agents[agent.AgentID(*evt.AgentID)] = task.TaskID(p.TaskID)
		return nil
	default:
		return nil
	}
}

func (s *MemStore) ReadyTasks() []*task.Task {
	var out []*task.Task
	for _, t := range s.Graph.Tasks {
		if t.Status == task.StatusPending && s.Graph.DepsFinished(t) {
			out = append(out, t)
		}
	}
	return out
}
