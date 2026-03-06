package event

import (
	"encoding/json"
	"fmt"
	"time"
)

type Seq uint64

type StatusState string

const (
	StatusStateWorking               StatusState = "working"
	StatusStateIdle                  StatusState = "idle"
	StatusStateRequestParentDecision StatusState = "request_parent_decision"
)

func (s StatusState) IsValid() bool {
	switch s {
	case StatusStateWorking, StatusStateIdle, StatusStateRequestParentDecision:
		return true
	default:
		return false
	}
}

func ParseStatusState(v string) (StatusState, error) {
	s := StatusState(v)
	if !s.IsValid() {
		return "", fmt.Errorf("invalid status state %q", v)
	}
	return s, nil
}

type Event struct {
	Seq      Seq             `json:"seq"`
	ID       string          `json:"id"`
	TS       time.Time       `json:"ts"`
	Type     string          `json:"type"`
	Actor    string          `json:"actor"`
	TaskID   *uint64         `json:"task_id,omitempty"`
	AgentID  *uint64         `json:"agent_id,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	CorrelID string          `json:"correl_id,omitempty"`
	CauselID string          `json:"causel_id,omitempty"`
}

// Helper for structured payload encoding.
func MustMarshalPayload(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

const (
	TypeTaskCreated       = "task_created"
	TypeTaskStatusChanged = "task_status_changed"
	TypeTaskBlocked       = "task_blocked"
	TypeTaskUnblocked     = "task_unblocked"

	// Task snapshot pushed to agents for prompt building / cheap-loop decisions.
	TypeTaskSnapshot = "task_snapshot"

	TypeAgentDiagnosticRequested = "agent_diagnostic_requested"

	// Agent-local capabilities / allowed actions updates.
	TypeAgentActionSetUpdated = "agent_actionset_updated"

	TypeAgentSpawned  = "agent_spawned"
	TypeAgentExit     = "agent_exit"
	TypeToolStart     = "tool_start"
	TypeToolLogDelta  = "tool_log_delta"
	TypeToolEnd       = "tool_end"
	TypeToolError     = "tool_error"
	TypeToolTimeout   = "tool_timeout"
	TypeActionPlanned = "action_planned"

	// Tool request/response (auditable, replay-friendly).
	TypeToolRequested = "tool_requested"
	TypeToolResult    = "tool_result"
	TypeToolFailed    = "tool_failed"

	// Control plane / consistency.
	TypePatchRequested   = "patch_requested"
	TypePatchApplied     = "patch_applied"
	TypePatchRejected    = "patch_rejected"
	TypePermissionDenied = "permission_denied"

	TypeSayRequested = "say_requested"
	TypeSayDelivered = "say_delivered"

	// Agent-local status update (delivered to mailbox, not a SAY).
	TypeStatusUpdated = "status_updated"

	TypeStopRequested = "stop_requested"
	TypeStopApplied   = "stop_applied"
	TypeKillRequested = "kill_requested"
	TypeKillApplied   = "kill_applied"

	// Permission queue (serial arbitration).
	TypePermissionRequested   = "permission_requested"
	TypePermissionGranted     = "permission_granted"
	TypePermissionRejected    = "permission_rejected"
	TypeUserApprovalRequested = "user_approval_requested"
	TypeUserApprovalGranted   = "user_approval_granted"
	TypeUserApprovalRejected  = "user_approval_rejected"

	// LLM (auditable, replay-friendly).
	TypeLLMRequested   = "llm_requested"
	TypeLLMDelta       = "llm_delta"
	TypeLLMResponded   = "llm_responded"
	TypeLLMFailed      = "llm_failed"
	TypeLLMResultReady = "llm_result_ready"
)

type TaskCreatedPayload struct {
	Task any `json:"task"`
}

type TaskStatusChangedPayload struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type TaskBlockedPayload struct {
	Reason string `json:"reason"`
}

type TaskUnblockedPayload struct {
	Reason string `json:"reason"`
}

type AgentSpawnedPayload struct {
	TaskID uint64 `json:"task_id"`
}

type AgentExitPayload struct {
	Reason string `json:"reason"`
}

type ToolStartPayload struct {
	Tool string `json:"tool"`
}

type ToolEndPayload struct {
	Tool   string `json:"tool"`
	Status string `json:"status"`
}

type ToolRequestedPayload struct {
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input,omitempty"`
	TimeoutMS int64          `json:"timeout_ms,omitempty"`
}

type ToolResultPayload struct {
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	OK        bool           `json:"ok"`
	Output    map[string]any `json:"output,omitempty"`
	Summary   string         `json:"summary,omitempty"`
}

type ToolFailedPayload struct {
	RequestID string `json:"request_id"`
	Tool      string `json:"tool"`
	Reason    string `json:"reason"`
}

type PatchRequestedPayload struct {
	Patch any `json:"patch"`
}

type PatchAppliedPayload struct {
	Patch any `json:"patch"`
}

type PatchRejectedPayload struct {
	Patch  any    `json:"patch"`
	Reason string `json:"reason"`
}

type PermissionDeniedPayload struct {
	Reason string `json:"reason"`
}

type AskRequestedPayload struct {
	Message string `json:"message"`
}

type SayRequestedPayload struct {
	TargetTaskID uint64 `json:"target_task_id,omitempty"`
	Message      string `json:"message"`
}

type Status struct {
	State   StatusState `json:"state"`
	Summary string      `json:"summary,omitempty"`
}

// StatusUpdatedPayload is delivered to an agent when the runtime has fresh child status.
// It is intended to be stored in LocalContext.ChildStatus.
//
// Map key is task_id as a string for stability in JSON/prompt rendering.
type StatusUpdatedPayload struct {
	ChildStatus map[string]Status `json:"child_status,omitempty"`
}

type StopRequestedPayload struct {
	Reason string `json:"reason"`
}

type KillRequestedPayload struct {
	Reason string `json:"reason"`
}

// PermissionRequestedPayload is emitted when an action can't proceed due to scope.
// It must be handled serially by the runtime permission queue.
type PermissionRequestedPayload struct {
	Reason string `json:"reason"`
	// RequestedScope is the minimal scope needed to proceed.
	RequestedScope any            `json:"requested_scope,omitempty"`
	Target         string         `json:"target,omitempty"`
	RequestID      string         `json:"request_id,omitempty"`
	Tool           string         `json:"tool,omitempty"`
	Input          map[string]any `json:"input,omitempty"`
}

// PermissionGrantedPayload is emitted when the permission queue approves a request.
// Runtime should unblock the task and continue execution.
type PermissionGrantedPayload struct {
	Reason string `json:"reason"`
	// GrantedScope is the scope that was approved.
	GrantedScope any    `json:"granted_scope,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	Tool         string `json:"tool,omitempty"`
}

type PermissionRejectedPayload struct {
	Reason    string `json:"reason,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

type UserApprovalRequestedPayload struct {
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Reason    string         `json:"reason"`
	Input     map[string]any `json:"input,omitempty"`
}

type UserApprovalGrantedPayload struct {
	RequestID string `json:"request_id"`
	Tool      string `json:"tool"`
	Reason    string `json:"reason,omitempty"`
}

type UserApprovalRejectedPayload struct {
	RequestID string `json:"request_id"`
	Tool      string `json:"tool"`
	Reason    string `json:"reason,omitempty"`
}

// LLMRequestedPayload records the normalized request.
// Messages are stored as JSON-friendly role/content objects.
// Any provider-specific raw request (if needed) should live in ProviderRequest.
type LLMRequestedPayload struct {
	RequestID string            `json:"request_id"`
	Provider  string            `json:"provider"`
	Model     string            `json:"model"`
	Stream    bool              `json:"stream"`
	Messages  []json.RawMessage `json:"messages"`

	Temperature float64 `json:"temperature,omitempty"`
	TopP        float64 `json:"top_p,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`

	Metadata map[string]any `json:"metadata,omitempty"`
}

// LLMDeltaPayload records one streaming delta.
type LLMDeltaPayload struct {
	RequestID string `json:"request_id"`
	Index     int    `json:"index"`
	Delta     string `json:"delta"`
}

// LLMRespondedPayload records the final completion text and optional usage.
type LLMRespondedPayload struct {
	RequestID string `json:"request_id"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Text      string `json:"text"`

	FinishReason string `json:"finish_reason,omitempty"`
	PromptTokens int    `json:"prompt_tokens,omitempty"`
	OutputTokens int    `json:"output_tokens,omitempty"`
	TotalTokens  int    `json:"total_tokens,omitempty"`

	Raw json.RawMessage `json:"raw,omitempty"`
}

// LLMFailedPayload records a failure.
type LLMFailedPayload struct {
	RequestID string `json:"request_id"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	Reason    string `json:"reason"`
	Retryable bool   `json:"retryable,omitempty"`
}

// LLMResultReadyPayload is delivered to the agent mailbox when a completion is ready.
// This is an in-memory event for agent coordination; it may also be emitted to the log for debugging.
type LLMResultReadyPayload struct {
	RequestID string `json:"request_id"`
	Text      string `json:"text"`
}

type TaskSnapshotPayload struct {
	// Graph is a read-only snapshot of the current task graph.
	// For MVP we ship the full graph; this can be narrowed later.
	Graph any `json:"graph"`
}

type AgentDiagnosticRequestedPayload struct {
	RequestID string `json:"request_id"`
}

type AgentDiagnosticSnapshotPayload struct {
	RequestID        string `json:"request_id"`
	Blocked          bool   `json:"blocked"`
	StatusBlocked    bool   `json:"status_blocked"`
	ApprovalBlocked  bool   `json:"approval_blocked"`
	LLMInFlight      bool   `json:"llm_in_flight"`
	HasWakeScheduled bool   `json:"has_wake_scheduled"`
	WakeIsPaused     bool   `json:"wake_is_paused"`
	WakeRemainingMS  int64  `json:"wake_remaining_ms,omitempty"`
	LocalContext     any    `json:"local_context,omitempty"`
}
