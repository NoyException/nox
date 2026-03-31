package runtime

import (
	"context"
	"fmt"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/log"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) handleAction(ctx context.Context, aid agent.AgentID, sid session.ID, act action.Action) error {
	return r.dispatchAction(ctx, aid, sid, act, nil)
}

func (r *Runtime) EmitAction(ctx context.Context, sid session.ID, act action.Action) error {
	aid, ok := r.agentIDForSession(sid)
	if !ok {
		return fmt.Errorf("runtime: no live agent bound to session %d", sid)
	}
	return r.handleAction(ctx, aid, sid, act)
}

func (r *Runtime) dispatchAction(ctx context.Context, aid agent.AgentID, sid session.ID, act action.Action, resume *action.ActionRequest) error {
	r.publishAction(log.Summarize(time.Now(), sid, uint64(aid), act))

	_, _ = r.emit(ctx, event.TypeActionPlanned, fmt.Sprintf("agent:%d", aid), &sid, &aid, struct {
		Kind string `json:"kind"`
	}{Kind: string(act.Kind)})

	if r.actions == nil {
		return fmt.Errorf("action dispatcher is not initialized")
	}
	return r.actions.Dispatch(ctx, aid, sid, act, resume)
}
