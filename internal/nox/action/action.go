package action

import "time"

type ActionKind string

type ActionClass string

type ActionLifecycle string

const (
	ClassRuntime ActionClass = "runtime"
	ClassTool    ActionClass = "tool"
)

const (
	LifecycleInstant  ActionLifecycle = "instant"
	LifecycleDetached ActionLifecycle = "detached"
)

const (
	KindFinish     ActionKind = "finish"
	KindPatch      ActionKind = "patch"
	KindAddChild   ActionKind = "add_child"
	KindSay        ActionKind = "say"
	KindStop       ActionKind = "stop"
	KindKill       ActionKind = "kill"
	KindFilesystem ActionKind = "filesystem"
	KindTerminal   ActionKind = "terminal"
)

type Spec struct {
	Kind        ActionKind      `json:"kind"`
	Class       ActionClass     `json:"class"`
	Lifecycle   ActionLifecycle `json:"lifecycle"`
	Description string          `json:"description,omitempty"`
}

type Rendered struct {
	ActionID  uint64         `json:"action_id,omitempty"`
	RenderKey string         `json:"render_key,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Display   string         `json:"display,omitempty"`
	Output    map[string]any `json:"output,omitempty"`
}

type ActionRequest struct {
	Kind                ActionKind    `json:"kind"`
	ActionID            uint64        `json:"action_id"`
	Timeout             time.Duration `json:"timeout,omitempty"`
	Action              Action        `json:"action"`
	SkipUserApproval    bool          `json:"skip_user_approval,omitempty"`
	SkipPermissionCheck bool          `json:"skip_permission_check,omitempty"`
}

type FinishPayload struct {
	Reason string `json:"reason,omitempty"`
}

type PatchPayload struct {
	TaskID uint64 `json:"task_id"`
	Patch  any    `json:"patch"`
}

type SayPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Message      string `json:"message"`
}

type StopPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type KillPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type AddChildPayload struct {
	Summary    string   `json:"summary"`
	Acceptance string   `json:"acceptance,omitempty"`
	Priority   string   `json:"priority,omitempty"`
	Deps       []uint64 `json:"deps,omitempty"`
	Scope      any      `json:"scope,omitempty"`
	Notes      []string `json:"notes,omitempty"`
	Splittable *bool    `json:"splittable,omitempty"`
}

type FilesystemPayload struct {
	Method        string `json:"method"`
	Path          string `json:"path"`
	StartLine     int    `json:"start_line,omitempty"`
	LineCount     int    `json:"line_count,omitempty"`
	FilenameRegex string `json:"filename_regex,omitempty"`
	Content       string `json:"content,omitempty"`
	MaxResults    int    `json:"max_results,omitempty"`
}

type TerminalPayload struct {
	Content      string `json:"content"`
	PID          int    `json:"pid,omitempty"`
	TerminalType string `json:"terminal_type,omitempty"`
}

type Action struct {
	RawText string     `json:"raw_text,omitempty"`
	Kind    ActionKind `json:"kind"`

	Finish     *FinishPayload     `json:"finish,omitempty"`
	Patch      *PatchPayload      `json:"patch,omitempty"`
	AddChild   *AddChildPayload   `json:"add_child,omitempty"`
	Say        *SayPayload        `json:"say,omitempty"`
	Stop       *StopPayload       `json:"stop,omitempty"`
	Kill       *KillPayload       `json:"kill,omitempty"`
	Filesystem *FilesystemPayload `json:"filesystem,omitempty"`
	Terminal   *TerminalPayload   `json:"terminal,omitempty"`
}

func (a Action) Audit() any {
	out := struct {
		Kind       ActionKind         `json:"kind"`
		RawText    string             `json:"raw_text,omitempty"`
		Finish     *FinishPayload     `json:"finish,omitempty"`
		Patch      *PatchPayload      `json:"patch,omitempty"`
		AddChild   *AddChildPayload   `json:"add_child,omitempty"`
		Say        *SayPayload        `json:"say,omitempty"`
		Stop       *StopPayload       `json:"stop,omitempty"`
		Kill       *KillPayload       `json:"kill,omitempty"`
		Filesystem *FilesystemPayload `json:"filesystem,omitempty"`
		Terminal   *TerminalPayload   `json:"terminal,omitempty"`
	}{
		Kind:       a.Kind,
		RawText:    a.RawText,
		Finish:     a.Finish,
		Patch:      a.Patch,
		AddChild:   a.AddChild,
		Say:        a.Say,
		Stop:       a.Stop,
		Kill:       a.Kill,
		Filesystem: a.Filesystem,
		Terminal:   a.Terminal,
	}
	return out
}

func NewFinishAction(reason string) Action {
	return Action{Kind: KindFinish, Finish: &FinishPayload{Reason: reason}}
}

func NewPatchAction(taskID uint64, patch any) Action {
	return Action{Kind: KindPatch, Patch: &PatchPayload{TaskID: taskID, Patch: patch}}
}

func NewSayAction(targetTaskID uint64, message string) Action {
	return Action{Kind: KindSay, Say: &SayPayload{TargetTaskID: targetTaskID, Message: message}}
}

func NewStopAction(targetTaskID uint64, reason string) Action {
	return Action{Kind: KindStop, Stop: &StopPayload{TargetTaskID: targetTaskID, Reason: reason}}
}

func NewKillAction(targetTaskID uint64, reason string) Action {
	return Action{Kind: KindKill, Kill: &KillPayload{TargetTaskID: targetTaskID, Reason: reason}}
}

func NewAddChildAction(payload AddChildPayload) Action {
	return Action{Kind: KindAddChild, AddChild: &payload}
}

func NewFilesystemAction(payload FilesystemPayload) Action {
	return Action{Kind: KindFilesystem, Filesystem: &payload}
}

func NewTerminalAction(payload TerminalPayload) Action {
	return Action{Kind: KindTerminal, Terminal: &payload}
}
