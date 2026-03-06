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
			if len(p.Task.Deps) == 0 {
				p.Task.Status = task.StatusReady
			} else {
				p.Task.Status = task.StatusPending
			}
		}
		if err := s.Graph.Add(&p.Task); err != nil {
			return err
		}
		// If deps are already finished at replay time, surface as ready.
		if p.Task.Status == task.StatusPending {
			if t, ok := s.Graph.Get(p.Task.ID); ok && s.Graph.DepsFinished(t) {
				t.Status = task.StatusReady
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
		// When a task finishes, update ready statuses.
		if t.Status == task.StatusFinished {
			for _, other := range s.Graph.Tasks {
				if other.Status == task.StatusPending && s.Graph.DepsFinished(other) {
					other.Status = task.StatusReady
				}
			}
		}
		return nil

	case event.TypeTaskBlocked:
		if evt.TaskID == nil {
			return fmt.Errorf("task_blocked missing task_id")
		}
		t, ok := s.Graph.Get(task.TaskID(*evt.TaskID))
		if !ok {
			return fmt.Errorf("unknown task %d", *evt.TaskID)
		}
		t.Status = task.StatusBlocked
		return nil

	case event.TypeTaskUnblocked:
		if evt.TaskID == nil {
			return fmt.Errorf("task_unblocked missing task_id")
		}
		t, ok := s.Graph.Get(task.TaskID(*evt.TaskID))
		if !ok {
			return fmt.Errorf("unknown task %d", *evt.TaskID)
		}
		t.Status = task.StatusRunning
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
		if err := s.Graph.PatchTask(task.TaskID(*evt.TaskID), p.Patch); err != nil {
			return err
		}
		// Patch might change deps; if task is pending/ready, re-derive.
		t, _ := s.Graph.Get(task.TaskID(*evt.TaskID))
		if t.Status == task.StatusPending || t.Status == task.StatusReady {
			if s.Graph.DepsFinished(t) {
				t.Status = task.StatusReady
			} else {
				t.Status = task.StatusPending
			}
		}
		return nil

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
		if t.Status == task.StatusReady {
			out = append(out, t)
		}
	}
	return out
}
