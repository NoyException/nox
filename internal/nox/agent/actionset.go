package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
)

// ActionID identifies an executable action available to an agent.
//
// It intentionally maps 1:1 to a real runtime-executable action kind. For tools,
// the Name is the tool name.
type ActionID struct {
	Kind action.ActionKind `json:"kind"`
	Name string            `json:"name"`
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
	as.Allow(ActionID{Kind: action.KindPatch, Name: "patch"})
	as.Allow(ActionID{Kind: action.KindAddChild, Name: "add_child"})

	// HACP actions: parent -> child / user -> agent.
	as.Allow(ActionID{Kind: action.KindSay, Name: "say"})
	as.Allow(ActionID{Kind: action.KindStop, Name: "stop"})
	as.Allow(ActionID{Kind: action.KindKill, Name: "kill"})

	// Tools are optional and can be revoked.
	if tools != nil {
		if _, ok := tools.GetSpec("filesystem"); ok {
			as.Allow(ActionID{Kind: action.KindFilesystem, Name: "filesystem"})
		}
		if _, ok := tools.GetSpec("terminal"); ok {
			as.Allow(ActionID{Kind: action.KindTerminal, Name: "terminal"})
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

func (s *ActionSet) Allows(kind action.ActionKind, name string) bool {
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
	if strings.TrimSpace(string(act.Kind)) == "" {
		return fmt.Errorf("action kind is empty")
	}

	switch act.Kind {
	case action.KindFinish:
		if !s.Allows(action.KindFinish, "finish") {
			return fmt.Errorf("finish not allowed")
		}
		return nil
	case action.KindFilesystem:
		if act.Filesystem == nil {
			return fmt.Errorf("filesystem payload is nil")
		}
		if !s.Allows(action.KindFilesystem, "filesystem") {
			return fmt.Errorf("filesystem not allowed")
		}
		if strings.TrimSpace(act.Filesystem.Method) == "" {
			return fmt.Errorf("filesystem.method is empty")
		}
		if strings.TrimSpace(act.Filesystem.Path) == "" {
			return fmt.Errorf("filesystem.path is empty")
		}
		return nil
	case action.KindTerminal:
		if act.Terminal == nil {
			return fmt.Errorf("terminal payload is nil")
		}
		if !s.Allows(action.KindTerminal, "terminal") {
			return fmt.Errorf("terminal not allowed")
		}
		if strings.TrimSpace(act.Terminal.Content) == "" {
			return fmt.Errorf("terminal.content is empty")
		}
		hasPID := act.Terminal.PID > 0
		hasType := strings.TrimSpace(act.Terminal.TerminalType) != ""
		if hasPID == hasType {
			return fmt.Errorf("terminal requires exactly one of pid or terminal_type")
		}
		return nil
	case action.KindPatch:
		if !s.Allows(action.KindPatch, "patch") {
			return fmt.Errorf("patch not allowed")
		}
		if act.Patch == nil || act.Patch.TaskID == 0 {
			return fmt.Errorf("patch task_id is 0")
		}
		return nil
	case action.KindAddChild:
		if !s.Allows(action.KindAddChild, "add_child") {
			return fmt.Errorf("add_child not allowed")
		}
		if act.AddChild == nil || strings.TrimSpace(act.AddChild.Summary) == "" {
			return fmt.Errorf("add_child summary is empty")
		}
		return nil
	case action.KindSay:
		if !s.Allows(action.KindSay, "say") {
			return fmt.Errorf("say not allowed")
		}
		if act.Say == nil || strings.TrimSpace(act.Say.Message) == "" {
			return fmt.Errorf("say.message is empty")
		}
		return nil
	case action.KindStop:
		if !s.Allows(action.KindStop, "stop") {
			return fmt.Errorf("stop not allowed")
		}
		return nil
	case action.KindKill:
		if !s.Allows(action.KindKill, "kill") {
			return fmt.Errorf("kill not allowed")
		}
		return nil
	default:
		return fmt.Errorf("unknown action kind: %s", act.Kind)
	}
}
