package runtime

import (
	"context"
	"fmt"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/log"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func (r *Runtime) handleAction(ctx context.Context, aid agent.AgentID, tid task.TaskID, act action.Action) error {
	return r.dispatchAction(ctx, aid, tid, act, nil)
}

func (r *Runtime) dispatchAction(ctx context.Context, aid agent.AgentID, tid task.TaskID, act action.Action, resume *action.ActionRequest) error {
	r.publishAction(log.Summarize(time.Now(), tid, uint64(aid), act))

	_, _ = r.emit(ctx, event.TypeActionPlanned, fmt.Sprintf("agent:%d", aid), &tid, &aid, struct {
		Kind string `json:"kind"`
	}{Kind: string(act.Kind)})

	if r.actions == nil {
		return fmt.Errorf("action dispatcher is not initialized")
	}
	return r.actions.Dispatch(ctx, aid, tid, act, resume)
}
