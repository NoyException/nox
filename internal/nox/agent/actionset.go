package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/tool"
)

// ActionID identifies an executable action available to an agent.
//
// It intentionally maps 1:1 to a real runtime-executable action kind. For tools,
// the Name is the tool name.
type ActionID struct {
	Kind action.Kind `json:"kind"`
	Name string      `json:"name"`
}

func (id ActionID) Key() string {
	return string(id.Kind) + ":" + id.Name
}

// ActionSet is an agent-local, dynamically updatable set of executable actions.
//
// Runtime uses it to validate inbound actions. The agent uses it to render prompts.
// This is *not* a global registry; each agent may have different allowed actions.
type ActionSet struct {
	allowed map[string]ActionID
}

func NewActionSetDefault(tools *tool.Registry) *ActionSet {
	as := &ActionSet{allowed: map[string]ActionID{}}
	// Minimal control actions always available.
	as.Allow(ActionID{Kind: action.KindFinish, Name: "finish"})
	as.Allow(ActionID{Kind: action.KindSpawn, Name: "spawn"})
	as.Allow(ActionID{Kind: action.KindPatch, Name: "patch"})

	// HACP actions: parent -> child / user -> agent.
	as.Allow(ActionID{Kind: action.KindSay, Name: "say"})
	as.Allow(ActionID{Kind: action.KindStop, Name: "stop"})
	as.Allow(ActionID{Kind: action.KindKill, Name: "kill"})

	// Tools are optional and can be revoked.
	if tools != nil {
		for _, sp := range tools.List() {
			as.Allow(ActionID{Kind: action.KindTool, Name: sp.Name})
		}
	}
	return as
}

func (s *ActionSet) Allow(id ActionID) {
	if s == nil {
		return
	}
	if s.allowed == nil {
		s.allowed = map[string]ActionID{}
	}
	if strings.TrimSpace(string(id.Kind)) == "" || strings.TrimSpace(id.Name) == "" {
		return
	}
	s.allowed[id.Key()] = id
}

func (s *ActionSet) Deny(id ActionID) {
	if s == nil || s.allowed == nil {
		return
	}
	delete(s.allowed, id.Key())
}

func (s *ActionSet) Allows(kind action.Kind, name string) bool {
	if s == nil {
		return false
	}
	if s.allowed == nil {
		return false
	}
	_, ok := s.allowed[string(kind)+":"+name]
	return ok
}

func (s *ActionSet) List() []ActionID {
	if s == nil || s.allowed == nil {
		return nil
	}
	out := make([]ActionID, 0, len(s.allowed))
	for _, id := range s.allowed {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *ActionSet) ValidateAction(act action.Action) error {
	if s == nil {
		return fmt.Errorf("actionset is nil")
	}
	if act == nil {
		return fmt.Errorf("action is nil")
	}

	switch a := act.(type) {
	case action.FinishAction:
		if !s.Allows(action.KindFinish, "finish") {
			return fmt.Errorf("finish not allowed")
		}
		return nil
	case action.ToolAction:
		name := strings.TrimSpace(a.Request.Name)
		if name == "" {
			return fmt.Errorf("tool name is empty")
		}
		if !s.Allows(action.KindTool, name) {
			return fmt.Errorf("tool %q not allowed", name)
		}
		return nil
	case action.SpawnAction:
		if !s.Allows(action.KindSpawn, "spawn") {
			return fmt.Errorf("spawn not allowed")
		}
		if a.TaskID == 0 {
			return fmt.Errorf("spawn task_id is 0")
		}
		return nil
	case action.PatchAction:
		if !s.Allows(action.KindPatch, "patch") {
			return fmt.Errorf("patch not allowed")
		}
		if a.TaskID == 0 {
			return fmt.Errorf("patch task_id is 0")
		}
		return nil
	case action.StatusUpdateAction:
		if !s.Allows(action.KindStatus, "status") {
			return fmt.Errorf("status not allowed")
		}
		if strings.TrimSpace(string(a.Status.State)) == "" {
			return fmt.Errorf("status.state is empty")
		}
		return nil
	case action.SayAction:
		if !s.Allows(action.KindSay, "say") {
			return fmt.Errorf("say not allowed")
		}
		if strings.TrimSpace(a.Message) == "" {
			return fmt.Errorf("say.message is empty")
		}
		return nil
	case action.StopAction:
		if !s.Allows(action.KindStop, "stop") {
			return fmt.Errorf("stop not allowed")
		}
		// reason can be empty; it's still meaningful.
		return nil
	case action.KillAction:
		if !s.Allows(action.KindKill, "kill") {
			return fmt.Errorf("kill not allowed")
		}
		return nil
	default:
		return fmt.Errorf("unknown action kind: %s", act.Kind())
	}
}
