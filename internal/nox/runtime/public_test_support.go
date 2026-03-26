package runtime

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	agentpkg "github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) HandleAction(ctx context.Context, aid agentpkg.AgentID, sid session.ID, act action.Action) error {
	return r.handleAction(ctx, aid, sid, act)
}

func (r *Runtime) ReplaceActionRegistry(registry *action.Registry) {
	if r == nil || r.actions == nil {
		return
	}
	r.actions.ReplaceRegistry(registry)
}

func (r *Runtime) DetachedActionRecord(actionID uint64) (protocol.DetachedActionRecord, bool) {
	if r == nil || r.actions == nil {
		return protocol.DetachedActionRecord{}, false
	}
	return r.actions.DetachedActions().Get(actionID)
}

func (r *Runtime) AgentForSession(sid session.ID) (agentpkg.AgentID, bool) {
	if r == nil || r.store == nil {
		return 0, false
	}
	return r.store.AgentForSession(sid)
}

func (r *Runtime) RegisterAgentMailbox(aid agentpkg.AgentID, ch chan event.Event) {
	if r == nil || r.bus == nil {
		return
	}
	r.bus.Register(aid, ch)
}

func (r *Runtime) AgentLocalContextSnapshot(aid agentpkg.AgentID) (agentpkg.LocalContext, bool) {
	if r == nil {
		return agentpkg.LocalContext{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	agentObj, ok := r.agentObjs[aid]
	if !ok {
		return agentpkg.LocalContext{}, false
	}
	if a, ok := agentObj.(*agentpkg.Agent); ok {
		return a.LocalContextSnapshot(), true
	}
	return agentpkg.LocalContext{}, false
}

func (r *Runtime) ToolSpec(name string) (tool.Spec, bool) {
	if r == nil || r.tools == nil {
		return tool.Spec{}, false
	}
	return r.tools.GetSpec(name)
}

func (r *Runtime) DefaultLLMProvider() string {
	if r == nil {
		return ""
	}
	return r.llmDefaultProvName
}

func (r *Runtime) DefaultLLMModel() string {
	if r == nil {
		return ""
	}
	return r.llmDefaultModel
}

func (r *Runtime) DefaultLLMStream() bool {
	if r == nil {
		return false
	}
	return r.llmStream
}

func (r *Runtime) HistoryCompressionTriggerTokenBudget() int {
	if r == nil {
		return 0
	}
	return r.historyCompressionTriggerTokenBudget
}

func (r *Runtime) HistoryCompressionTargetTokenBudget() int {
	if r == nil {
		return 0
	}
	return r.historyCompressionTargetTokenBudget
}

func (r *Runtime) LLMClient(providerName string) (llm.Client, bool) {
	if r == nil || r.llms == nil {
		return nil, false
	}
	return r.llms.Get(providerName)
}

func (r *Runtime) SetSchedulerMaxAgents(limit int) {
	if r == nil {
		return
	}
	r.scheduler = NewScheduler(limit)
}

func (r *Runtime) RunningAgentCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runningAgents
}

func (r *Runtime) RegisteredAgentCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.agents)
}

func (r *Runtime) SessionHistoricalEvents(sid session.ID) ([]event.Event, error) {
	if r == nil || r.lazy == nil {
		return nil, nil
	}
	return r.lazy.SessionEvents(sid)
}

func (r *Runtime) ResumeLiveLLM() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.replayNoLLM = false
	r.llmReplay = map[string]event.LLMRespondedPayload{}
}

func (r *Runtime) ReplayLLMMode() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.replayNoLLM
}

func (r *Runtime) SessionEventSubscriptionCount(sid session.ID) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessionEventSubs[sid])
}

func (r *Runtime) ControlEventSubscriptionCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.controlEventSubs)
}
