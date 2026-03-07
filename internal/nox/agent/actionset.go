package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/tool"
)

// ActionID identifies an executable action available to an agent.
//
// It intentionally maps 1:1 to a real runtime-executable action kind. For tools,
// the Name is the tool name.
type ActionID struct {
	Kind llmreply.ActionKind `json:"kind"`
	Name string              `json:"name"`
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
	as.Allow(ActionID{Kind: llmreply.KindFinish, Name: "finish"})
	as.Allow(ActionID{Kind: llmreply.KindSpawn, Name: "spawn"})
	as.Allow(ActionID{Kind: llmreply.KindPatch, Name: "patch"})
	as.Allow(ActionID{Kind: llmreply.KindAddChild, Name: "add_child"})

	// HACP actions: parent -> child / user -> agent.
	as.Allow(ActionID{Kind: llmreply.KindSay, Name: "say"})
	as.Allow(ActionID{Kind: llmreply.KindStop, Name: "stop"})
	as.Allow(ActionID{Kind: llmreply.KindKill, Name: "kill"})

	// Tools are optional and can be revoked.
	if tools != nil {
		for _, sp := range tools.List() {
			as.Allow(ActionID{Kind: llmreply.KindTool, Name: sp.Name})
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

func (s *ActionSet) Allows(kind llmreply.ActionKind, name string) bool {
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

func (s *ActionSet) ValidateAction(act llmreply.Action) error {
	if s == nil {
		return fmt.Errorf("actionset is nil")
	}
	if strings.TrimSpace(string(act.Kind)) == "" {
		return fmt.Errorf("action kind is empty")
	}

	switch act.Kind {
	case llmreply.KindFinish:
		if !s.Allows(llmreply.KindFinish, "finish") {
			return fmt.Errorf("finish not allowed")
		}
		return nil
	case llmreply.KindTool:
		if act.Tool == nil {
			return fmt.Errorf("tool payload is nil")
		}
		name := strings.TrimSpace(act.Tool.Name)
		if name == "" {
			return fmt.Errorf("tool name is empty")
		}
		if !s.Allows(llmreply.KindTool, name) {
			return fmt.Errorf("tool %q not allowed", name)
		}
		return nil
	case llmreply.KindSpawn:
		if !s.Allows(llmreply.KindSpawn, "spawn") {
			return fmt.Errorf("spawn not allowed")
		}
		if act.Spawn == nil || act.Spawn.TaskID == 0 {
			return fmt.Errorf("spawn task_id is 0")
		}
		return nil
	case llmreply.KindPatch:
		if !s.Allows(llmreply.KindPatch, "patch") {
			return fmt.Errorf("patch not allowed")
		}
		if act.Patch == nil || act.Patch.TaskID == 0 {
			return fmt.Errorf("patch task_id is 0")
		}
		return nil
	case llmreply.KindAddChild:
		if !s.Allows(llmreply.KindAddChild, "add_child") {
			return fmt.Errorf("add_child not allowed")
		}
		if act.AddChild == nil || strings.TrimSpace(act.AddChild.Summary) == "" {
			return fmt.Errorf("add_child summary is empty")
		}
		return nil
	case llmreply.KindStatus:
		if !s.Allows(llmreply.KindStatus, "status") {
			return fmt.Errorf("status not allowed")
		}
		if act.Status == nil || strings.TrimSpace(string(act.Status.Status.State)) == "" {
			return fmt.Errorf("status.state is empty")
		}
		return nil
	case llmreply.KindSay:
		if !s.Allows(llmreply.KindSay, "say") {
			return fmt.Errorf("say not allowed")
		}
		if act.Say == nil || strings.TrimSpace(act.Say.Message) == "" {
			return fmt.Errorf("say.message is empty")
		}
		return nil
	case llmreply.KindStop:
		if !s.Allows(llmreply.KindStop, "stop") {
			return fmt.Errorf("stop not allowed")
		}
		return nil
	case llmreply.KindKill:
		if !s.Allows(llmreply.KindKill, "kill") {
			return fmt.Errorf("kill not allowed")
		}
		return nil
	default:
		return fmt.Errorf("unknown action kind: %s", act.Kind)
	}
}
