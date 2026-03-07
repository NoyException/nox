package llmreply

type ActionKind string

const (
	KindFinish ActionKind = "finish"
	KindTool   ActionKind = "tool"
	KindSpawn  ActionKind = "spawn"
	KindPatch  ActionKind = "patch"
	KindStatus ActionKind = "status"

	// HACP (Agent Control Protocol) actions.
	KindSay  ActionKind = "say"
	KindStop ActionKind = "stop"
	KindKill ActionKind = "kill"

	KindLLM ActionKind = "llm"
)

type Action interface {
	Kind() ActionKind
}

type FinishAction struct {
	Reason string
}

func (FinishAction) Kind() ActionKind { return KindFinish }

func (a FinishAction) Audit() any {
	return struct {
		Kind   ActionKind `json:"kind"`
		Reason string     `json:"reason"`
	}{Kind: KindFinish, Reason: a.Reason}
}

// ToolRequest is the canonical, versionable schema for tool invocation.
//
// Canonical action block shape:
// {"request":{"name":"filesystem","input":{"method":"list","path":"."}}}
//
// Notes:
// - ID is optional; runtime will generate one if empty.
// - Timeout is optional; runtime will apply a default if zero.
// - Input should be JSON-friendly values.
// - Tool-specific method selection belongs inside Input (for example input.method).
//
// This exists to avoid protocol drift as tools expand.
type ToolRequest struct {
	ID string `json:"id,omitempty"`

	// Name is the registered tool name.
	Name string `json:"name"`

	// Input is tool-specific JSON-friendly args.
	Input map[string]any `json:"input,omitempty"`

	// TimeoutMS is an optional timeout in milliseconds.
	// Runtime applies a default when zero.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// ToolAction requests a tool invocation.
// The JSON payload must wrap the request object under the "request" field.
type ToolAction struct {
	Request ToolRequest `json:"request"`
}

func (ToolAction) Kind() ActionKind { return KindTool }

func (a ToolAction) Audit() any {
	return struct {
		Kind    ActionKind  `json:"kind"`
		Request ToolRequest `json:"request"`
	}{Kind: KindTool, Request: a.Request}
}

// SpawnAction requests spawning a new agent for an existing task.
// The runtime is responsible for validating the task and ensuring idempotency.
type SpawnAction struct {
	TaskID uint64 `json:"task_id"`
}

func (SpawnAction) Kind() ActionKind { return KindSpawn }

func (a SpawnAction) Audit() any {
	return struct {
		Kind   ActionKind `json:"kind"`
		TaskID uint64     `json:"task_id"`
	}{Kind: KindSpawn, TaskID: a.TaskID}
}

// PatchAction requests a patch to the task graph.
//
// NOTE: patch payload is intentionally JSON-friendly and loosely typed at the action layer.
// Runtime normalizes and validates it against task.Patch.
type PatchAction struct {
	TaskID uint64 `json:"task_id"`
	Patch  any    `json:"patch"`
}

func (PatchAction) Kind() ActionKind { return KindPatch }

func (a PatchAction) Audit() any {
	return struct {
		Kind   ActionKind `json:"kind"`
		TaskID uint64     `json:"task_id"`
		Patch  any        `json:"patch"`
	}{Kind: KindPatch, TaskID: a.TaskID, Patch: a.Patch}
}

// SayAction is a reply or hint from parent/supervisor/user to a child agent.
// It corresponds to HACP SAY (parent -> child).
//
// NOTE: Leaf agents typically should NOT emit this upward; use AskAction for child->parent.
type SayAction struct {
	// TargetTaskID optionally selects which child task's agent should receive this SAY.
	//
	// When 0, runtime may auto-route to the only child task (if unambiguous).
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Message      string `json:"message"`
}

func (SayAction) Kind() ActionKind { return KindSay }

func (a SayAction) Audit() any {
	return struct {
		Kind         ActionKind `json:"kind"`
		TargetTaskID uint64     `json:"target_task_id,omitempty"`
		Message      string     `json:"message"`
	}{Kind: KindSay, TargetTaskID: a.TargetTaskID, Message: a.Message}
}

// StatusUpdateAction publishes the agent's externally visible status to runtime.
// Runtime can use it to refresh parent-visible child status and trigger cheap-loop preemption.
type StatusUpdateAction struct {
	Status  Status `json:"status"`
	Blocked bool   `json:"blocked,omitempty"`
}

func (StatusUpdateAction) Kind() ActionKind { return KindStatus }

func (a StatusUpdateAction) Audit() any {
	return struct {
		Kind    ActionKind `json:"kind"`
		Status  Status     `json:"status"`
		Blocked bool       `json:"blocked,omitempty"`
	}{Kind: KindStatus, Status: a.Status, Blocked: a.Blocked}
}

// StopAction requests a graceful stop/pause for this agent.
// It corresponds to HACP STOP.
type StopAction struct {
	Reason string `json:"reason"`
}

func (StopAction) Kind() ActionKind { return KindStop }

func (a StopAction) Audit() any {
	return struct {
		Kind   ActionKind `json:"kind"`
		Reason string     `json:"reason"`
	}{Kind: KindStop, Reason: a.Reason}
}

// KillAction requests an emergency termination for this agent.
// It corresponds to HACP KILL.
type KillAction struct {
	Reason string `json:"reason"`
}

func (KillAction) Kind() ActionKind { return KindKill }

func (a KillAction) Audit() any {
	return struct {
		Kind   ActionKind `json:"kind"`
		Reason string     `json:"reason"`
	}{Kind: KindKill, Reason: a.Reason}
}

type LLMMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// LLMRequestAction asks Runtime to perform an auditable LLM coprocessor call.
//
// Agent decides *when* to call LLM (cheap vs expensive loop) and assembles the prompt/messages.
// Runtime executes, audits, and delivers results back as events (llm_result_ready).
//
// Notes:
//   - RequestID is optional; runtime will generate one if empty.
//   - Provider/Model are optional; runtime will use defaults if empty.
//   - Messages must be JSON-friendly. Runtime will audit them and pass them to the provider.
//
// Compatibility note: runtime may still support legacy message rendering, but the intended
// direction is: agent owns prompt assembly.
//
// Schema intentionally mirrors llm.Message (role/content) but lives in action package.
// We keep it here to avoid importing llm (lower-level) into action.
//
// Role examples: system, user, assistant.
type LLMRequestAction struct {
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

func (LLMRequestAction) Kind() ActionKind { return KindLLM }

func (a LLMRequestAction) Audit() any {
	return struct {
		Kind        ActionKind     `json:"kind"`
		RequestID   string         `json:"request_id,omitempty"`
		Provider    string         `json:"provider,omitempty"`
		Model       string         `json:"model,omitempty"`
		Stream      bool           `json:"stream,omitempty"`
		Messages    []LLMMessage   `json:"messages,omitempty"`
		Temperature float64        `json:"temperature,omitempty"`
		TopP        float64        `json:"top_p,omitempty"`
		MaxTokens   int            `json:"max_tokens,omitempty"`
		Metadata    map[string]any `json:"metadata,omitempty"`
		TimeoutMS   int64          `json:"timeout_ms,omitempty"`
	}{
		Kind:        KindLLM,
		RequestID:   a.RequestID,
		Provider:    a.Provider,
		Model:       a.Model,
		Stream:      a.Stream,
		Messages:    a.Messages,
		Temperature: a.Temperature,
		TopP:        a.TopP,
		MaxTokens:   a.MaxTokens,
		Metadata:    a.Metadata,
		TimeoutMS:   a.TimeoutMS,
	}
}
