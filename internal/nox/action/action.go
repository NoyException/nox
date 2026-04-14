package action

import "time"

type ActionKind string

type ActionClass string

type ActionExecutionMode string

type ActionVisibility string

type ActionClosePolicy string

const (
	ClassRuntime ActionClass = "runtime"
	ClassTool    ActionClass = "tool"
)

const (
	ExecutionInline ActionExecutionMode = "inline"
	ExecutionAsync  ActionExecutionMode = "async"
)

const (
	VisibilityEphemeral ActionVisibility = "ephemeral"
	VisibilityAttached  ActionVisibility = "attached"
)

const (
	ClosePolicyNotClosable ActionClosePolicy = "not_closable"
	ClosePolicyManual      ActionClosePolicy = "manual"
	ClosePolicyAuto        ActionClosePolicy = "auto"
)

const (
	KindScript     ActionKind = "script"
	KindSession    ActionKind = "session"
	KindSay        ActionKind = "say"
	KindStop       ActionKind = "stop"
	KindInterrupt  ActionKind = "interrupt"
	KindDurable    ActionKind = "durable"
	KindApplyPatch ActionKind = "apply_patch"
	KindCodeWrite  ActionKind = "code_write"
	KindCodeMove   ActionKind = "code_move"
	KindFilesystem ActionKind = "filesystem"
	KindWeb        ActionKind = "web"
	KindTerminal   ActionKind = "terminal"
)

type Spec struct {
	Kind          ActionKind          `json:"kind"`
	Class         ActionClass         `json:"class"`
	ExecutionMode ActionExecutionMode `json:"execution_mode"`
	Visibility    ActionVisibility    `json:"visibility"`
	ClosePolicy   ActionClosePolicy   `json:"close_policy"`
	Description   string              `json:"description,omitempty"`
}

func (s Spec) UsesTrackedExecution() bool {
	switch s.ExecutionMode {
	case ExecutionAsync:
		return true
	default:
		return false
	}
}

func (s Spec) IsAttachedInCurrentState() bool {
	return s.Visibility == VisibilityAttached
}

func (s Spec) AllowsExplicitClose() bool {
	switch s.ClosePolicy {
	case ClosePolicyManual, ClosePolicyAuto:
		return true
	default:
		return false
	}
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

type SessionPayload struct {
	Method     string   `json:"method"`
	SessionID  uint64   `json:"session_id,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Acceptance string   `json:"acceptance,omitempty"`
	Priority   string   `json:"priority,omitempty"`
	Deps       []uint64 `json:"deps,omitempty"`
	DepRefs    []string `json:"dep_refs,omitempty"`
	Ref        string   `json:"ref,omitempty"`
	Scope      any      `json:"scope,omitempty"`
	Notes      []string `json:"notes,omitempty"`
	Splittable *bool    `json:"splittable,omitempty"`
}

type ScriptPayload struct {
	Source string           `json:"source"`
	Plan   []ScriptPlanItem `json:"plan,omitempty"`
}

type ScriptPlanItem struct {
	Step   string `json:"step,omitempty"`
	Status string `json:"status,omitempty"`
	Note   string `json:"note,omitempty"`
}

type SayPayload struct {
	TargetSessionID uint64 `json:"target_session_id,omitempty"`
	Message         string `json:"message"`
}

type StopPayload struct {
	TargetSessionID uint64 `json:"target_session_id,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type InterruptPayload struct {
	TargetSessionID uint64 `json:"target_session_id,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type FilesystemPayload struct {
	Method         string   `json:"method"`
	Path           string   `json:"path"`
	Paths          []string `json:"paths,omitempty"`
	StartLine      int      `json:"start_line,omitempty"`
	LineCount      int      `json:"line_count,omitempty"`
	FilenameRegex  string   `json:"filename_regex,omitempty"`
	Contents       []string `json:"contents,omitempty"`
	ContentRegexes []string `json:"content_regexes,omitempty"`
	Excludes       []string `json:"excludes,omitempty"`
	Recurse        *bool    `json:"recurse,omitempty"`
}

type WebPayload struct {
	Method    string `json:"method,omitempty"`
	Query     string `json:"query,omitempty"`
	URL       string `json:"url,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	MaxChars  int    `json:"max_chars,omitempty"`
	TimeoutMS int64  `json:"timeout_ms,omitempty"`
}

type TerminalPayload struct {
	Method       string   `json:"method,omitempty"`
	Content      string   `json:"content"`
	PID          int      `json:"pid,omitempty"`
	TerminalType string   `json:"terminal_type,omitempty"`
	Cmd          string   `json:"cmd,omitempty"`
	Args         []string `json:"args,omitempty"`
	CWD          string   `json:"cwd,omitempty"`
	EnvAllowlist []string `json:"env_allowlist,omitempty"`
	TimeoutMS    int64    `json:"timeout_ms,omitempty"`
}

type ApplyPatchPayload struct {
	Content string `json:"content"`
}

type CodeWritePayload struct {
	Method       string `json:"method,omitempty"`
	Path         string `json:"path"`
	Content      string `json:"content,omitempty"`
	Old          string `json:"old,omitempty"`
	New          string `json:"new,omitempty"`
	PatternKind  string `json:"pattern_kind,omitempty"`
	PatternValue string `json:"pattern_value,omitempty"`
	Encoding     string `json:"encoding,omitempty"`
}

type CodeMovePayload struct {
	FromPath string `json:"from_path"`
	ToPath   string `json:"to_path"`
}

type DurableMethod string

const (
	DurableMethodSetSpokenLanguage    DurableMethod = "set_spoken_language"
	DurableMethodSetObjective         DurableMethod = "set_objective"
	DurableMethodAddAssumption        DurableMethod = "add_assumption"
	DurableMethodValidateAssumption   DurableMethod = "validate_assumption"
	DurableMethodInvalidateAssumption DurableMethod = "invalidate_assumption"
	DurableMethodAcceptDecision       DurableMethod = "accept_decision"
	DurableMethodRejectDecision       DurableMethod = "reject_decision"
	DurableMethodRetractDecision      DurableMethod = "retract_decision"
	DurableMethodAddThread            DurableMethod = "add_thread"
	DurableMethodResolveThread        DurableMethod = "resolve_thread"
	DurableMethodDropThread           DurableMethod = "drop_thread"
)

type DurablePayload struct {
	Method         DurableMethod `json:"method,omitempty"`
	SpokenLanguage string        `json:"spoken_language,omitempty"`
	Objective      string        `json:"objective,omitempty"`
	AssumptionID   string        `json:"assumption_id,omitempty"`
	DecisionID     string        `json:"decision_id,omitempty"`
	ThreadID       string        `json:"thread_id,omitempty"`
	Text           string        `json:"text,omitempty"`
	Basis          string        `json:"basis,omitempty"`
	Reason         string        `json:"reason,omitempty"`
	Resolution     string        `json:"resolution,omitempty"`
}

type Action struct {
	RawText string     `json:"raw_text,omitempty"`
	Kind    ActionKind `json:"kind"`
	BatchID string     `json:"-"`

	Script     *ScriptPayload     `json:"script,omitempty"`
	Session    *SessionPayload    `json:"session,omitempty"`
	Say        *SayPayload        `json:"say,omitempty"`
	Stop       *StopPayload       `json:"stop,omitempty"`
	Interrupt  *InterruptPayload  `json:"interrupt,omitempty"`
	Durable    *DurablePayload    `json:"durable,omitempty"`
	ApplyPatch *ApplyPatchPayload `json:"apply_patch,omitempty"`
	CodeWrite  *CodeWritePayload  `json:"code_write,omitempty"`
	CodeMove   *CodeMovePayload   `json:"code_move,omitempty"`
	Filesystem *FilesystemPayload `json:"filesystem,omitempty"`
	Web        *WebPayload        `json:"web,omitempty"`
	Terminal   *TerminalPayload   `json:"terminal,omitempty"`
}

func (a Action) Audit() any {
	out := struct {
		Kind       ActionKind         `json:"kind"`
		RawText    string             `json:"raw_text,omitempty"`
		Script     *ScriptPayload     `json:"script,omitempty"`
		Session    *SessionPayload    `json:"session,omitempty"`
		Say        *SayPayload        `json:"say,omitempty"`
		Stop       *StopPayload       `json:"stop,omitempty"`
		Interrupt  *InterruptPayload  `json:"interrupt,omitempty"`
		Durable    *DurablePayload    `json:"durable,omitempty"`
		ApplyPatch *ApplyPatchPayload `json:"apply_patch,omitempty"`
		CodeWrite  *CodeWritePayload  `json:"code_write,omitempty"`
		CodeMove   *CodeMovePayload   `json:"code_move,omitempty"`
		Filesystem *FilesystemPayload `json:"filesystem,omitempty"`
		Web        *WebPayload        `json:"web,omitempty"`
		Terminal   *TerminalPayload   `json:"terminal,omitempty"`
	}{
		Kind:       a.Kind,
		RawText:    a.RawText,
		Script:     a.Script,
		Session:    a.Session,
		Say:        a.Say,
		Stop:       a.Stop,
		Interrupt:  a.Interrupt,
		Durable:    a.Durable,
		ApplyPatch: a.ApplyPatch,
		CodeWrite:  a.CodeWrite,
		CodeMove:   a.CodeMove,
		Filesystem: a.Filesystem,
		Web:        a.Web,
		Terminal:   a.Terminal,
	}
	return out
}

func NewScriptAction(source string) Action {
	return Action{Kind: KindScript, Script: &ScriptPayload{Source: source}}
}

func NewScriptActionWithPlan(source string, plan []ScriptPlanItem) Action {
	cp := append([]ScriptPlanItem(nil), plan...)
	return Action{Kind: KindScript, Script: &ScriptPayload{Source: source, Plan: cp}}
}

func NewCodeMoveAction(fromPath, toPath string) Action {
	return Action{
		Kind: KindCodeMove,
		CodeMove: &CodeMovePayload{
			FromPath: fromPath,
			ToPath:   toPath,
		},
	}
}

func NewSayAction(targetSessionID uint64, message string) Action {
	return Action{Kind: KindSay, Say: &SayPayload{TargetSessionID: targetSessionID, Message: message}}
}

func NewStopAction(targetSessionID uint64, reason string) Action {
	return Action{Kind: KindStop, Stop: &StopPayload{TargetSessionID: targetSessionID, Reason: reason}}
}

func NewInterruptAction(targetSessionID uint64, reason string) Action {
	return Action{Kind: KindInterrupt, Interrupt: &InterruptPayload{TargetSessionID: targetSessionID, Reason: reason}}
}

func NewDurableAction(payload DurablePayload) Action {
	return Action{Kind: KindDurable, Durable: &payload}
}

func NewSessionAction(payload SessionPayload) Action {
	return Action{Kind: KindSession, Session: &payload}
}

func NewFilesystemAction(payload FilesystemPayload) Action {
	return Action{Kind: KindFilesystem, Filesystem: &payload}
}

func NewWebAction(payload WebPayload) Action {
	return Action{Kind: KindWeb, Web: &payload}
}

func NewTerminalAction(payload TerminalPayload) Action {
	return Action{Kind: KindTerminal, Terminal: &payload}
}

func NewApplyPatchAction(content string) Action {
	return Action{Kind: KindApplyPatch, ApplyPatch: &ApplyPatchPayload{Content: content}}
}

func NewCodeWriteAction(payload CodeWritePayload) Action {
	return Action{Kind: KindCodeWrite, CodeWrite: &payload}
}
