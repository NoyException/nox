package protocol

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/session"
)

type Engine interface {
	ExecuteScript(ctx context.Context, aid agent.AgentID, sid session.ID, source string) error
	Dispatch(ctx context.Context, aid agent.AgentID, sid session.ID, act action.Action, resume *action.ActionRequest) error
	Cancel(ctx context.Context, actionID uint64, input map[string]any) error
	Close(ctx context.Context, actionID uint64, input map[string]any) error
	Update(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error)
	Status(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error)
	Render(ctx context.Context, actionID uint64) (action.Rendered, error)
	Registry() *action.Registry
	ReplaceRegistry(registry *action.Registry)
	DetachedActions() *DetachedActionManager
}
