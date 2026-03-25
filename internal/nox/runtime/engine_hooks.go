package runtime

import (
	"context"

	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) EmitEvent(ctx context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
	return r.emit(ctx, typ, actor, sid, agentID, payload)
}

func (r *Runtime) ClearSessionAgentStatus(sid session.ID) {
	r.clearAgentStatus(sid)
}

func (r *Runtime) SessionByID(sid session.ID) (session.Session, bool) {
	t, ok := r.store.Graph.Get(sid)
	if !ok || t == nil {
		return session.Session{}, false
	}
	return *t, true
}

func (r *Runtime) DeliverAgentEvent(aid agent.AgentID, evt event.Event) {
	r.bus.Deliver(aid, evt)
}

func (r *Runtime) UnregisterAgentMailbox(aid agent.AgentID) {
	r.bus.Unregister(aid)
}

func (r *Runtime) FinishAgentByID(aid agent.AgentID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cancel := r.agents[aid]; cancel != nil {
		cancel()
		delete(r.agents, aid)
	}
	delete(r.agentObjs, aid)
	if r.runningAgents > 0 {
		r.runningAgents--
	}
}

func (r *Runtime) EnqueuePermissionRequest(req protocol.PermissionRequest) {
	r.enqueuePermission(permissionRequest{
		SessionID:     req.SessionID,
		AgentID:       req.AgentID,
		Reason:        req.Reason,
		Scope:         req.Scope,
		Input:         req.Input,
		Target:        req.Target,
		ActionRequest: req.ActionRequest,
	})
}

func (r *Runtime) LookupTool(name string) (tool.Detached, bool) {
	return r.tools.Get(name)
}
