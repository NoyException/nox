package dispatch

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/handler/runtimehandler"
	"github.com/nox/internal/nox/action/handler/toolhandler"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/task"
)

type DefaultEngine struct {
	mu               sync.Mutex
	rt               *runtime.Runtime
	nextActionID     uint64
	registry         *action.Registry
	instantHandlers  map[action.ActionKind]protocol.InstantHandler
	detachedHandlers map[action.ActionKind]protocol.DetachedHandler
	detachedActions  *protocol.DetachedActionManager
}

type DefaultConfig struct {
	RequiresNetwork          func(string) bool
	TerminalCommandWhitelist *tool.TerminalCommandWhitelist
}

func NewDefaultToolBundle(cfg DefaultConfig) toolhandler.Bundle {
	return toolhandler.NewDefaultToolBundle(toolhandler.Config{
		TerminalCommandWhitelist: cfg.TerminalCommandWhitelist,
	})
}

func NewDefault(rt *runtime.Runtime, cfg DefaultConfig) *DefaultEngine {
	requiresNetwork := cfg.RequiresNetwork
	if requiresNetwork == nil {
		requiresNetwork = ToolRequiresNetwork
	}
	instant := runtimehandler.NewDefaultInstantHandlers(rt)
	for kind, handler := range toolhandler.NewDefaultInstantHandlers(rt) {
		instant[kind] = handler
	}
	return &DefaultEngine{
		rt:               rt,
		nextActionID:     1,
		registry:         action.NewDefaultRegistry(),
		instantHandlers:  instant,
		detachedHandlers: toolhandler.NewDefaultDetachedHandlers(rt, requiresNetwork),
		detachedActions:  protocol.NewDetachedActionManager(),
	}
}

var _ protocol.Engine = (*DefaultEngine)(nil)

func (e *DefaultEngine) ExecuteScript(ctx context.Context, aid agent.AgentID, tid task.TaskID, source string) error {
	return e.Dispatch(ctx, aid, tid, action.NewScriptAction(source), nil)
}

func (e *DefaultEngine) Registry() *action.Registry {
	return e.registry
}

func (e *DefaultEngine) ReplaceRegistry(registry *action.Registry) {
	if registry == nil {
		registry = action.NewRegistry()
	}
	e.registry = registry
}

func (e *DefaultEngine) DetachedActions() *protocol.DetachedActionManager {
	return e.detachedActions
}

func (e *DefaultEngine) Dispatch(ctx context.Context, aid agent.AgentID, tid task.TaskID, act action.Action, resume *action.ActionRequest) error {
	if e == nil || e.rt == nil {
		return fmt.Errorf("action dispatcher is nil")
	}

	spec, ok := e.registry.Get(act.Kind)
	if !ok {
		return fmt.Errorf("unknown action kind %q", act.Kind)
	}

	actionID := uint64(0)
	var resumeInfo *protocol.ResumeInfo
	if resume != nil {
		actionID = resume.ActionID
		resumeInfo = &protocol.ResumeInfo{
			SkipUserApproval:    resume.SkipUserApproval,
			SkipPermissionCheck: resume.SkipPermissionCheck,
		}
	}
	if actionID == 0 {
		actionID = e.allocateActionID()
	}

	inv := protocol.Invocation{
		Events: protocol.EventSink{
			Emit:         e.rt.EmitEvent,
			DeliverAgent: e.rt.DeliverAgentEvent,
		},
		DetachedActions: e.detachedActions,
		DispatchAction: func(ctx context.Context, follow action.Action) error {
			return e.Dispatch(ctx, aid, tid, follow, nil)
		},
		AgentID:  aid,
		TaskID:   tid,
		ActionID: actionID,
		Action:   act,
		Spec:     spec,
		Resume:   resumeInfo,
	}

	if act.Kind == action.KindScript {
		return e.executeScript(ctx, inv)
	}

	//zap.L().Info("handling action",
	//	zap.String("kind", string(act.Kind)),
	//	zap.Uint64("action_id", actionID),
	//	zap.Uint64("task_id", uint64(tid)),
	//	zap.Uint64("agent_id", uint64(aid)),
	//)

	switch spec.ExecutionMode {
	case action.ExecutionInline:
		h, ok := e.instantHandlers[act.Kind]
		if !ok {
			return fmt.Errorf("no instant handler for action %q", act.Kind)
		}
		return h.Handle(ctx, inv)
	case action.ExecutionAsync:
		h, ok := e.detachedHandlers[act.Kind]
		if !ok {
			return fmt.Errorf("no detached handler for action %q", act.Kind)
		}
		return h.Start(ctx, inv)
	default:
		return fmt.Errorf("unsupported action execution mode %q", spec.ExecutionMode)
	}
}

func (e *DefaultEngine) Cancel(ctx context.Context, actionID uint64, input map[string]any) error {
	rec, err := e.detachedActions.Cancel(ctx, actionID, input)
	if err != nil {
		return err
	}
	rendered, renderErr := rec.Tool.Render(protocol.CloneToolState(rec.State))
	if renderErr == nil {
		rendered = e.detachedActions.MergeRendered(rec, rendered)
		protocol.EmitDetachedProgress(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec, rendered)
	}
	if rec.State.Status != tool.StatusRunning && !rec.Ended {
		protocol.EmitDetachedEnd(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec)
		e.detachedActions.MarkEnded(actionID)
	}
	return nil
}

func (e *DefaultEngine) Close(ctx context.Context, actionID uint64, input map[string]any) error {
	return e.detachedActions.Close(ctx, actionID, input)
}

func (e *DefaultEngine) Update(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error) {
	rec, rendered, err := e.detachedControl(ctx, actionID, input, e.detachedActions.UpdateAction)
	return rec.State, rendered, err
}

func (e *DefaultEngine) Status(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error) {
	rec, rendered, err := e.detachedControl(ctx, actionID, input, e.detachedActions.Status)
	return rec.State, rendered, err
}

func (e *DefaultEngine) Render(ctx context.Context, actionID uint64) (action.Rendered, error) {
	rec, rendered, err := e.detachedActions.RenderAction(ctx, actionID)
	if err != nil {
		return action.Rendered{}, err
	}
	rendered = e.detachedActions.MergeRendered(rec, rendered)
	protocol.EmitDetachedProgress(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec, rendered)
	if rec.State.Status != tool.StatusRunning && !rec.Ended {
		protocol.EmitDetachedEnd(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec)
		e.detachedActions.MarkEnded(actionID)
	}
	return rendered, nil
}

func (e *DefaultEngine) detachedControl(
	ctx context.Context,
	actionID uint64,
	input map[string]any,
	apply func(context.Context, uint64, map[string]any) (protocol.DetachedActionRecord, action.Rendered, error),
) (protocol.DetachedActionRecord, action.Rendered, error) {
	rec, rendered, err := apply(ctx, actionID, input)
	if err != nil {
		rendered = e.detachedActions.MergeRendered(rec, rendered)
		protocol.EmitDetachedProgress(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec, rendered)
		if rec.State.Status == tool.StatusTimedOut {
			_, _ = e.rt.EmitEvent(ctx, event.TypeActionTimeout, "runtime", &rec.TaskID, &rec.AgentID, event.ActionTimeoutPayload{
				Kind:     string(rec.Kind),
				ActionID: rec.ActionID,
				Name:     rec.Name,
				Reason:   protocol.DetachedFailureReason(rec.State, rendered.Summary),
			})
		}
		if rec.State.Status != tool.StatusRunning && !rec.Ended {
			protocol.EmitDetachedEnd(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec)
			e.detachedActions.MarkEnded(actionID)
		}
		return rec, rendered, err
	}
	rendered = e.detachedActions.MergeRendered(rec, rendered)
	protocol.EmitDetachedProgress(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec, rendered)
	if rec.State.Status == tool.StatusTimedOut {
		_, _ = e.rt.EmitEvent(ctx, event.TypeActionTimeout, "runtime", &rec.TaskID, &rec.AgentID, event.ActionTimeoutPayload{
			Kind:     string(rec.Kind),
			ActionID: rec.ActionID,
			Name:     rec.Name,
			Reason:   protocol.DetachedFailureReason(rec.State, rendered.Summary),
		})
	}
	if rec.State.Status != tool.StatusRunning && !rec.Ended {
		protocol.EmitDetachedEnd(ctx, protocol.EventSink{Emit: e.rt.EmitEvent, DeliverAgent: e.rt.DeliverAgentEvent}, rec)
		e.detachedActions.MarkEnded(actionID)
	}
	return rec, rendered, nil
}

func (e *DefaultEngine) allocateActionID() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := e.nextActionID
	if id == 0 {
		id = 1
	}
	e.nextActionID = id + 1
	return id
}

func ToolRequiresNetwork(name string) bool {
	switch strings.TrimSpace(strings.ToLower(name)) {
	case "filesystem", "terminal":
		return false
	default:
		return true
	}
}
