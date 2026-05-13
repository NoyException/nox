package agent

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

type testAgentRuntime struct {
	overviewProvider           session.OverviewProvider
	toolRegistry               *tool.Registry
	requestLLMFunc             func(context.Context, session.ID, session.LLMRequest) error
	emitActionFunc             func(context.Context, session.ID, action.Action) error
	updateDetachedActionFunc   func(context.Context, uint64, map[string]any) (session.DetachedActionState, session.DetachedActionRender, error)
	cancelDetachedActionFunc   func(context.Context, uint64, map[string]any) error
	emitAgentSpeechFunc        func(session.ID, string) error
	emitSessionInfoFunc        func(session.ID, string) error
	emitSayDeliveredFunc       func(session.ID, string) error
	emitSayDiscardedFunc       func(session.ID, string, string) error
	emitContinueDeliveredFunc  func(session.ID) error
	persistSessionStateFunc    func(session.ID) error
	diagnosticProviderFunc     func(session.ID) (string, string)
	promptToolAvailabilityFunc func(session.ID, []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus
}

func newTestAgentRuntime() *testAgentRuntime {
	return &testAgentRuntime{}
}

func newTestAgentRuntimeFromParts(args ...any) session.AgentRuntime {
	if len(args) == 0 {
		return nil
	}
	rt := newTestAgentRuntime()
	for _, arg := range args {
		if arg == nil {
			continue
		}
		if v, ok := arg.(session.AgentRuntime); ok {
			return v
		}
		if v, ok := arg.(session.OverviewProvider); ok {
			rt.overviewProvider = v
		}
		if v, ok := arg.(*tool.Registry); ok {
			rt.toolRegistry = v
		}
		if v, ok := arg.(session.AgentLLMRequester); ok {
			rt.requestLLMFunc = v.RequestLLM
		}
		if v, ok := arg.(session.AgentActionEmitter); ok {
			rt.emitActionFunc = v.EmitAction
		}
		if v, ok := arg.(session.DetachedActionController); ok {
			rt.updateDetachedActionFunc = v.UpdateDetachedAction
			rt.cancelDetachedActionFunc = v.CancelDetachedAction
		}
		if v, ok := arg.(session.AgentSpeechPublisher); ok {
			rt.emitAgentSpeechFunc = v.EmitAgentSpeech
		}
		if v, ok := arg.(session.SessionInfoPublisher); ok {
			rt.emitSessionInfoFunc = v.EmitSessionInfo
		}
		if v, ok := arg.(session.SayDeliveryPublisher); ok {
			rt.emitSayDeliveredFunc = v.EmitSayDelivered
			rt.emitSayDiscardedFunc = v.EmitSayDiscarded
			rt.emitContinueDeliveredFunc = v.EmitContinueDelivered
		}
		if v, ok := arg.(session.SessionStatePersister); ok {
			rt.persistSessionStateFunc = v.PersistSessionState
		}
		if v, ok := arg.(session.AgentDiagnosticProvider); ok {
			rt.diagnosticProviderFunc = v.DiagnosticProviderModel
		}
	}
	if rt.overviewProvider == nil &&
		rt.requestLLMFunc == nil &&
		rt.emitActionFunc == nil &&
		rt.updateDetachedActionFunc == nil &&
		rt.cancelDetachedActionFunc == nil &&
		rt.emitAgentSpeechFunc == nil &&
		rt.emitSessionInfoFunc == nil &&
		rt.emitSayDeliveredFunc == nil &&
		rt.emitSayDiscardedFunc == nil &&
		rt.emitContinueDeliveredFunc == nil &&
		rt.persistSessionStateFunc == nil &&
		rt.diagnosticProviderFunc == nil {
		return nil
	}
	return rt
}

func newTestAgentRuntimeWithOverview(overview *session.Overview) *testAgentRuntime {
	return &testAgentRuntime{overviewProvider: staticOverviewProvider{overview: overview}}
}

func (r *testAgentRuntime) Overview() *session.Overview {
	if r != nil && r.overviewProvider != nil {
		return r.overviewProvider.Overview()
	}
	return &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}
}

func (r *testAgentRuntime) UpdateAgentStatus(sid session.ID, status llmreply.AgentStatus, blocked bool, safePoint bool) error {
	if r != nil && r.overviewProvider != nil {
		return r.overviewProvider.UpdateAgentStatus(sid, status, blocked, safePoint)
	}
	return nil
}

func (r *testAgentRuntime) RequestLLM(ctx context.Context, sid session.ID, req session.LLMRequest) error {
	if r != nil && r.requestLLMFunc != nil {
		return r.requestLLMFunc(ctx, sid, req)
	}
	return nil
}

func (r *testAgentRuntime) HasLLMRequester() bool {
	return r != nil && r.requestLLMFunc != nil
}

func (r *testAgentRuntime) EmitAction(ctx context.Context, sid session.ID, act action.Action) error {
	if r != nil && r.emitActionFunc != nil {
		return r.emitActionFunc(ctx, sid, act)
	}
	return nil
}

func (r *testAgentRuntime) UpdateDetachedAction(ctx context.Context, actionID uint64, input map[string]any) (session.DetachedActionState, session.DetachedActionRender, error) {
	if r != nil && r.updateDetachedActionFunc != nil {
		return r.updateDetachedActionFunc(ctx, actionID, input)
	}
	return session.DetachedActionState{}, session.DetachedActionRender{}, nil
}

func (r *testAgentRuntime) CancelDetachedAction(ctx context.Context, actionID uint64, input map[string]any) error {
	if r != nil && r.cancelDetachedActionFunc != nil {
		return r.cancelDetachedActionFunc(ctx, actionID, input)
	}
	return nil
}

func (r *testAgentRuntime) HasDetachedActionController() bool {
	return r != nil && (r.updateDetachedActionFunc != nil || r.cancelDetachedActionFunc != nil)
}

func (r *testAgentRuntime) EmitAgentSpeech(sid session.ID, speech string) error {
	if r != nil && r.emitAgentSpeechFunc != nil {
		return r.emitAgentSpeechFunc(sid, speech)
	}
	return nil
}

func (r *testAgentRuntime) EmitSessionInfo(sid session.ID, text string) error {
	if r != nil && r.emitSessionInfoFunc != nil {
		return r.emitSessionInfoFunc(sid, text)
	}
	return nil
}

func (r *testAgentRuntime) EmitSayDelivered(sid session.ID, message string) error {
	if r != nil && r.emitSayDeliveredFunc != nil {
		return r.emitSayDeliveredFunc(sid, message)
	}
	return nil
}

func (r *testAgentRuntime) EmitSayDiscarded(sid session.ID, message string, reason string) error {
	if r != nil && r.emitSayDiscardedFunc != nil {
		return r.emitSayDiscardedFunc(sid, message, reason)
	}
	return nil
}

func (r *testAgentRuntime) EmitContinueDelivered(sid session.ID) error {
	if r != nil && r.emitContinueDeliveredFunc != nil {
		return r.emitContinueDeliveredFunc(sid)
	}
	return nil
}

func (r *testAgentRuntime) HasSayDeliveryPublisher() bool {
	return r != nil && (r.emitSayDeliveredFunc != nil || r.emitSayDiscardedFunc != nil || r.emitContinueDeliveredFunc != nil)
}

func (r *testAgentRuntime) PersistSessionState(sid session.ID) error {
	if r != nil && r.persistSessionStateFunc != nil {
		return r.persistSessionStateFunc(sid)
	}
	return nil
}

func (r *testAgentRuntime) DiagnosticProviderModel(sid session.ID) (string, string) {
	if r != nil && r.diagnosticProviderFunc != nil {
		return r.diagnosticProviderFunc(sid)
	}
	return "", ""
}

func (r *testAgentRuntime) EstimateMaterializedPromptTokens(sid session.ID, messages []session.LLMMessage) int {
	_ = sid
	total := 0
	for _, msg := range messages {
		total += msg.ApproxPromptTokenCost()
	}
	total += len(messages) * 12
	return total
}

func (r *testAgentRuntime) MaterializePromptForSession(sid session.ID, messages []session.LLMMessage) (llm.MaterializationResult, error) {
	_ = sid
	effective := make([]llm.Message, 0, len(messages))
	for _, msg := range messages {
		if !msg.HasUsableContent() {
			continue
		}
		effective = append(effective, llm.Message{
			Role:  msg.Role,
			Parts: msg.Parts,
		})
	}
	return llm.MaterializationResult{
		CanonicalMessages: effective,
		EffectiveMessages: effective,
	}, nil
}

func (r *testAgentRuntime) PromptToolAvailability(sid session.ID, base []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	if r != nil && r.promptToolAvailabilityFunc != nil {
		return r.promptToolAvailabilityFunc(sid, base)
	}
	out := make([]promptstate.ToolAvailabilityStatus, len(base))
	copy(out, base)
	return out
}

func (r *testAgentRuntime) ToolRegistry() *tool.Registry {
	if r == nil {
		return nil
	}
	return r.toolRegistry
}
