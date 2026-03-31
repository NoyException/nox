package runtime

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/session"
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

func (r *Runtime) UpdateDetachedAction(ctx context.Context, actionID uint64, input map[string]any) (session.DetachedActionState, session.DetachedActionRender, error) {
	if r == nil || r.actions == nil {
		return session.DetachedActionState{}, session.DetachedActionRender{}, nil
	}
	state, rendered, err := r.actions.Update(ctx, actionID, input)
	return detachedActionStateFromToolState(state), detachedActionRenderFromActionRendered(rendered), err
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

func detachedActionStateFromToolState(state tool.State) session.DetachedActionState {
	return session.DetachedActionState{
		ActionID:  state.ActionID,
		Name:      state.Name,
		RenderKey: state.RenderKey,
		Status:    string(state.Status),
		Summary:   state.Summary,
		Snapshot:  tool.CloneMap(state.Snapshot),
		Result:    tool.CloneMap(state.Result),
		Error:     state.Error,
	}
}

func detachedActionRenderFromActionRendered(rendered action.Rendered) session.DetachedActionRender {
	return session.DetachedActionRender{
		ActionID:  rendered.ActionID,
		RenderKey: rendered.RenderKey,
		Summary:   rendered.Summary,
		Display:   rendered.Display,
		Output:    tool.CloneMap(rendered.Output),
	}
}
