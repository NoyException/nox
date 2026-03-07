package llmreply

type ActionKind string

const (
	KindFinish   ActionKind = "finish"
	KindTool     ActionKind = "tool"
	KindSpawn    ActionKind = "spawn"
	KindPatch    ActionKind = "patch"
	KindAddChild ActionKind = "add_child"
	KindStatus   ActionKind = "status"

	// HACP (Agent Control Protocol) actions.
	KindSay  ActionKind = "say"
	KindStop ActionKind = "stop"
	KindKill ActionKind = "kill"

	KindLLM ActionKind = "llm"
)

type FinishPayload struct {
	Reason string `json:"reason,omitempty"`
}

// ToolPayload is the canonical, versionable schema for tool invocation.
//
// Canonical action block shape:
// {"name":"filesystem","input":{"method":"list","path":"."}}
//
// Notes:
// - ID is optional; runtime will generate one if empty.
// - Timeout is optional; runtime will apply a default if zero.
// - Input should be JSON-friendly values.
// - Tool-specific method selection belongs inside Input (for example input.method).
//
// This exists to avoid protocol drift as tools expand.
type ToolPayload struct {
	ID string `json:"id,omitempty"`

	// Name is the registered tool name.
	Name string `json:"name"`

	// Input is tool-specific JSON-friendly args.
	Input map[string]any `json:"input,omitempty"`

	// TimeoutMS is an optional timeout in milliseconds.
	// Runtime applies a default when zero.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

type SpawnPayload struct {
	TaskID uint64 `json:"task_id"`
}

type PatchPayload struct {
	TaskID uint64 `json:"task_id"`
	Patch  any    `json:"patch"`
}

type SayPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Message      string `json:"message"`
}

type StatusUpdatePayload struct {
	Status  Status `json:"status"`
	Blocked bool   `json:"blocked,omitempty"`
}

type StopPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type KillPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type LLMMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type LLMPayload struct {
	RequestID string `json:"request_id,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	Stream    bool   `json:"stream,omitempty"`

	Messages []LLMMessage `json:"messages,omitempty"`

	Temperature float64        `json:"temperature,omitempty"`
	TopP        float64        `json:"top_p,omitempty"`
	MaxTokens   int            `json:"max_tokens,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	TimeoutMS   int64          `json:"timeout_ms,omitempty"`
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

type Action struct {
	RawText string     `json:"raw_text,omitempty"`
	Kind    ActionKind `json:"kind"`

	Finish   *FinishPayload       `json:"finish,omitempty"`
	Tool     *ToolPayload         `json:"tool,omitempty"`
	Spawn    *SpawnPayload        `json:"spawn,omitempty"`
	Patch    *PatchPayload        `json:"patch,omitempty"`
	AddChild *AddChildPayload     `json:"add_child,omitempty"`
	Status   *StatusUpdatePayload `json:"status,omitempty"`
	Say      *SayPayload          `json:"say,omitempty"`
	Stop     *StopPayload         `json:"stop,omitempty"`
	Kill     *KillPayload         `json:"kill,omitempty"`
	LLM      *LLMPayload          `json:"llm,omitempty"`
}

func (a Action) Audit() any {
	out := struct {
		Kind     ActionKind           `json:"kind"`
		RawText  string               `json:"raw_text,omitempty"`
		Finish   *FinishPayload       `json:"finish,omitempty"`
		Tool     *ToolPayload         `json:"tool,omitempty"`
		Spawn    *SpawnPayload        `json:"spawn,omitempty"`
		Patch    *PatchPayload        `json:"patch,omitempty"`
		AddChild *AddChildPayload     `json:"add_child,omitempty"`
		Status   *StatusUpdatePayload `json:"status,omitempty"`
		Say      *SayPayload          `json:"say,omitempty"`
		Stop     *StopPayload         `json:"stop,omitempty"`
		Kill     *KillPayload         `json:"kill,omitempty"`
		LLM      *LLMPayload          `json:"llm,omitempty"`
	}{Kind: a.Kind, RawText: a.RawText, Finish: a.Finish, Tool: a.Tool, Spawn: a.Spawn, Patch: a.Patch, AddChild: a.AddChild, Status: a.Status, Say: a.Say, Stop: a.Stop, Kill: a.Kill, LLM: a.LLM}
	return out
}

func NewFinishAction(reason string) Action {
	return Action{Kind: KindFinish, Finish: &FinishPayload{Reason: reason}}
}

func NewToolAction(payload ToolPayload) Action {
	return Action{Kind: KindTool, Tool: &payload}
}

func NewSpawnAction(taskID uint64) Action {
	return Action{Kind: KindSpawn, Spawn: &SpawnPayload{TaskID: taskID}}
}

func NewPatchAction(taskID uint64, patch any) Action {
	return Action{Kind: KindPatch, Patch: &PatchPayload{TaskID: taskID, Patch: patch}}
}

func NewSayAction(targetTaskID uint64, message string) Action {
	return Action{Kind: KindSay, Say: &SayPayload{TargetTaskID: targetTaskID, Message: message}}
}

func NewStatusUpdateAction(status Status, blocked bool) Action {
	return Action{Kind: KindStatus, Status: &StatusUpdatePayload{Status: status, Blocked: blocked}}
}

func NewStopAction(targetTaskID uint64, reason string) Action {
	return Action{Kind: KindStop, Stop: &StopPayload{TargetTaskID: targetTaskID, Reason: reason}}
}

func NewKillAction(targetTaskID uint64, reason string) Action {
	return Action{Kind: KindKill, Kill: &KillPayload{TargetTaskID: targetTaskID, Reason: reason}}
}

func NewLLMRequestAction(payload LLMPayload) Action {
	return Action{Kind: KindLLM, LLM: &payload}
}

func NewAddChildAction(payload AddChildPayload) Action {
	return Action{Kind: KindAddChild, AddChild: &payload}
}
