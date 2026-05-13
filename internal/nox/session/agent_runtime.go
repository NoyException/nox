package session

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/promptstate"
)

type LLMMessage = content.Message

type LLMRequest struct {
	RequestID string               `json:"request_id,omitempty"`
	Prompt    *promptstate.Request `json:"prompt,omitempty"`
}

type DetachedActionState struct {
	ActionID  uint64         `json:"action_id,omitempty"`
	Name      string         `json:"name,omitempty"`
	RenderKey string         `json:"render_key,omitempty"`
	Status    string         `json:"status,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Snapshot  map[string]any `json:"snapshot,omitempty"`
	Result    map[string]any `json:"result,omitempty"`
	Error     string         `json:"error,omitempty"`
}

type DetachedActionRender struct {
	ActionID  uint64         `json:"action_id,omitempty"`
	RenderKey string         `json:"render_key,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Display   string         `json:"display,omitempty"`
	Output    map[string]any `json:"output,omitempty"`
}

type AgentLLMRequester interface {
	RequestLLM(ctx context.Context, sid ID, req LLMRequest) error
}

type AgentActionEmitter interface {
	EmitAction(ctx context.Context, sid ID, act action.Action) error
}

type DetachedActionController interface {
	UpdateDetachedAction(ctx context.Context, actionID uint64, input map[string]any) (DetachedActionState, DetachedActionRender, error)
	CancelDetachedAction(ctx context.Context, actionID uint64, input map[string]any) error
}

type AgentSpeechPublisher interface {
	EmitAgentSpeech(sid ID, speech string) error
}

type SessionInfoPublisher interface {
	EmitSessionInfo(sid ID, text string) error
}

type SayDeliveryPublisher interface {
	EmitSayDelivered(sid ID, message string) error
	EmitSayDiscarded(sid ID, message string, reason string) error
	EmitContinueDelivered(sid ID) error
}

type AgentPublisher interface {
	AgentSpeechPublisher
	SessionInfoPublisher
	SayDeliveryPublisher
}

type SessionStatePersister interface {
	PersistSessionState(sid ID) error
}

type AgentDiagnosticProvider interface {
	DiagnosticProviderModel(sid ID) (string, string)
}

type PromptMaterializationEstimator interface {
	EstimateMaterializedPromptTokens(sid ID, messages []LLMMessage) int
	MaterializePromptForSession(sid ID, messages []LLMMessage) (llm.MaterializationResult, error)
}

type AgentRuntime interface {
	OverviewProvider
	AgentLLMRequester
	AgentActionEmitter
	DetachedActionController
	AgentPublisher
	SessionStatePersister
	AgentDiagnosticProvider
	PromptMaterializationEstimator
}
