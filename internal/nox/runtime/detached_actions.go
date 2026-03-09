package runtime

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
)

func (r *Runtime) CancelDetachedAction(ctx context.Context, actionID uint64, input map[string]any) error {
	if r == nil || r.actions == nil {
		return nil
	}
	return r.actions.Cancel(ctx, actionID, input)
}

func (r *Runtime) CloseDetachedAction(ctx context.Context, actionID uint64, input map[string]any) error {
	if r == nil || r.actions == nil {
		return nil
	}
	return r.actions.Close(ctx, actionID, input)
}

func (r *Runtime) UpdateDetachedAction(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error) {
	if r == nil || r.actions == nil {
		return tool.State{}, action.Rendered{}, nil
	}
	return r.actions.Update(ctx, actionID, input)
}

func (r *Runtime) DetachedActionStatus(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error) {
	if r == nil || r.actions == nil {
		return tool.State{}, action.Rendered{}, nil
	}
	return r.actions.Status(ctx, actionID, input)
}

func (r *Runtime) RenderDetachedAction(ctx context.Context, actionID uint64) (action.Rendered, error) {
	if r == nil || r.actions == nil {
		return action.Rendered{}, nil
	}
	return r.actions.Render(ctx, actionID)
}
