package event

import (
	"encoding/json"
	"time"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
)

type Seq uint64

type Event struct {
	Seq       Seq             `json:"seq"`
	ID        string          `json:"id"`
	TS        time.Time       `json:"ts"`
	Type      string          `json:"type"`
	Actor     string          `json:"actor"`
	SessionID *uint64         `json:"session_id,omitempty"`
	AgentID   *uint64         `json:"agent_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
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
	TypeSessionCreated           = "session_created"
	TypeSessionDeleted           = "session_deleted"
	TypeSessionStatusChanged     = "session_status_changed"
	TypeSessionApprovalBlocked   = "session_blocked"
	TypeSessionApprovalUnblocked = "session_unblocked"

	TypeAgentDiagnosticRequested  = "agent_diagnostic_requested"
	TypeAgentCompressionRequested = "agent_compression_requested"
	TypeSessionInputAccepted      = "session_input_accepted"

	TypeAgentSpawned   = "agent_spawned"
	TypeAgentExit      = "agent_exit"
	TypeActionStart    = "action_start"
	TypeActionProgress = "action_progress"
	TypeActionEnd      = "action_end"
	TypeActionTimeout  = "action_timeout"
	TypeActionPlanned  = "action_planned"
	TypeStatusUpdated  = "status_updated"
	TypeAgentSpoke     = "agent_spoke"
	TypeSessionInfo    = "session_info"

	// Control plane / consistency.
	TypePatchRequested   = "patch_requested"
	TypePatchApplied     = "patch_applied"
	TypePatchRejected    = "patch_rejected"
	TypePermissionDenied = "permission_denied"

	TypeSayRequested      = "say_requested"
	TypeSayDelivered      = "say_delivered"
	TypeSayDiscarded      = "say_discarded"
	TypeContinueRequested = "continue_requested"
	TypeContinueDelivered = "continue_delivered"

	TypeStopRequested      = "stop_requested"
	TypeStopApplied        = "stop_applied"
	TypeInterruptRequested = "interrupt_requested"
	TypeInterruptApplied   = "interrupt_applied"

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

type SessionCreatedPayload struct {
	SessionID uint64 `json:"session_id"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
}

type SessionDeletedPayload struct {
	SessionID         uint64   `json:"session_id"`
	DeletedSessionIDs []uint64 `json:"deleted_session_ids,omitempty"`
}

type SessionStatusChangedPayload struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type SessionApprovalBlockedPayload struct {
	Reason          string `json:"reason"`
	SourceSessionID uint64 `json:"source_session_id,omitempty"`
}

type SessionApprovalUnblockedPayload struct {
	Reason          string `json:"reason"`
	SourceSessionID uint64 `json:"source_session_id,omitempty"`
}

type AgentSpawnedPayload struct {
	SessionID uint64 `json:"session_id"`
}

type AgentExitPayload struct {
	Reason string `json:"reason"`
}

type ActionStartPayload struct {
	Kind          string `json:"kind,omitempty"`
	ActionID      uint64 `json:"action_id,omitempty"`
	Name          string `json:"name,omitempty"`
	ExecutionMode string `json:"execution_mode,omitempty"`
	Visibility    string `json:"visibility,omitempty"`
	ClosePolicy   string `json:"close_policy,omitempty"`
}

type ActionEndPayload struct {
	Kind     string `json:"kind,omitempty"`
	ActionID uint64 `json:"action_id,omitempty"`
	Name     string `json:"name,omitempty"`
	Status   string `json:"status,omitempty"`
}

type ActionProgressPayload struct {
	Kind          string         `json:"kind,omitempty"`
	ActionID      uint64         `json:"action_id,omitempty"`
	Name          string         `json:"name,omitempty"`
	Status        string         `json:"status,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	RenderKey     string         `json:"render_key,omitempty"`
	Display       string         `json:"display,omitempty"`
	Output        map[string]any `json:"output,omitempty"`
	ExecutionMode string         `json:"execution_mode,omitempty"`
	Visibility    string         `json:"visibility,omitempty"`
	ClosePolicy   string         `json:"close_policy,omitempty"`
}

type ActionTimeoutPayload struct {
	Kind     string `json:"kind,omitempty"`
	ActionID uint64 `json:"action_id,omitempty"`
	Name     string `json:"name,omitempty"`
	Reason   string `json:"reason"`
}

type StatusUpdatedPayload struct {
	Status    llmreply.AgentStatus `json:"status"`
	Blocked   bool                 `json:"blocked,omitempty"`
	SafePoint bool                 `json:"safe_point,omitempty"`
}

type AgentSpokePayload struct {
	Speech string `json:"speech"`
}

type SessionInfoPayload struct {
	Text string `json:"text"`
}

type SessionInputAcceptedPayload struct {
	Kind string `json:"kind,omitempty"`
}

// Legacy tool payload aliases kept for compatibility.
type ToolStartPayload = ActionStartPayload
type ToolEndPayload = ActionEndPayload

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
	TargetSessionID uint64         `json:"target_session_id,omitempty"`
	MessageID       string         `json:"message_id,omitempty"`
	Parts           []content.Part `json:"parts,omitempty"`
}

type ContinueRequestedPayload struct {
	TargetSessionID uint64 `json:"target_session_id,omitempty"`
}

type SayDiscardedPayload struct {
	TargetSessionID uint64         `json:"target_session_id,omitempty"`
	MessageID       string         `json:"message_id,omitempty"`
	Parts           []content.Part `json:"parts,omitempty"`
	Reason          string         `json:"reason,omitempty"`
}

type StopRequestedPayload struct {
	Reason string `json:"reason"`
}

type InterruptRequestedPayload struct {
	Reason string `json:"reason"`
}

// PermissionRequestedPayload is emitted when an action can't proceed due to scope.
// It must be handled serially by the runtime permission queue.
type PermissionRequestedPayload struct {
	Reason string `json:"reason"`
	// RequestedScope is the minimal scope needed to proceed.
	RequestedScope any            `json:"requested_scope,omitempty"`
	Target         string         `json:"target,omitempty"`
	ActionID       uint64         `json:"action_id,omitempty"`
	Tool           string         `json:"tool,omitempty"`
	Input          map[string]any `json:"input,omitempty"`
}

// PermissionGrantedPayload is emitted when the permission queue approves a request.
// Runtime should unblock the session and continue execution.
type PermissionGrantedPayload struct {
	Reason string `json:"reason"`
	// GrantedScope is the scope that was approved.
	GrantedScope any    `json:"granted_scope,omitempty"`
	ActionID     uint64 `json:"action_id,omitempty"`
	Tool         string `json:"tool,omitempty"`
}

type PermissionRejectedPayload struct {
	Reason   string `json:"reason,omitempty"`
	ActionID uint64 `json:"action_id,omitempty"`
	Tool     string `json:"tool,omitempty"`
}

type UserApprovalRequestedPayload struct {
	ActionID       uint64         `json:"action_id"`
	Tool           string         `json:"tool"`
	Reason         string         `json:"reason"`
	Target         string         `json:"target,omitempty"`
	Input          map[string]any `json:"input,omitempty"`
	RequestedScope any            `json:"requested_scope,omitempty"`
}

type UserApprovalGrantedPayload struct {
	ActionID uint64 `json:"action_id"`
	Tool     string `json:"tool"`
	Reason   string `json:"reason,omitempty"`
}

type UserApprovalRejectedPayload struct {
	ActionID uint64 `json:"action_id"`
	Tool     string `json:"tool"`
	Reason   string `json:"reason,omitempty"`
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

	CanonicalMessages  []json.RawMessage              `json:"canonical_messages,omitempty"`
	MaterializationKey string                         `json:"materialization_key,omitempty"`
	Transforms         []llm.MaterializationTransform `json:"transforms,omitempty"`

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
	RequestID string             `json:"request_id"`
	Provider  string             `json:"provider,omitempty"`
	Model     string             `json:"model,omitempty"`
	Text      string             `json:"text"`
	Reply     *llmreply.LLMReply `json:"reply,omitempty"`
}

type AgentDiagnosticRequestedPayload struct {
	RequestID string `json:"request_id"`
}

type AgentCompressionRequestedPayload struct {
	RequestID    string `json:"request_id"`
	TargetTokens int    `json:"target_tokens,omitempty"`
}

type AgentDiagnosticSnapshotPayload struct {
	RequestID                 string   `json:"request_id"`
	Blocked                   bool     `json:"blocked"`
	StatusBlocked             bool     `json:"status_blocked"`
	ApprovalBlocked           bool     `json:"approval_blocked"`
	LLMInFlight               bool     `json:"llm_in_flight"`
	AwaitingReplyScriptResult bool     `json:"awaiting_reply_script_result"`
	PendingActionIDs          []uint64 `json:"pending_action_ids,omitempty"`
	LocalContext              any      `json:"local_context,omitempty"`
}
