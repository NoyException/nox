package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
	"go.starlark.net/starlark"
)

const scriptActionWaitTimeout = 2 * time.Second

type scriptActionOutcome struct {
	progress              *event.ActionProgressPayload
	actionEnd             *event.ActionEndPayload
	permissionRequested   *event.PermissionRequestedPayload
	userApprovalRequested *event.UserApprovalRequestedPayload
}

func (o scriptActionOutcome) errString() string {
	switch {
	case o.progress != nil:
		status := strings.TrimSpace(o.progress.Status)
		if status == string(tool.StatusErrored) || status == string(tool.StatusTimedOut) || status == string(tool.StatusCancelled) {
			return strings.TrimSpace(o.progress.Summary)
		}
	case o.userApprovalRequested != nil:
		return strings.TrimSpace(o.userApprovalRequested.Reason)
	case o.permissionRequested != nil:
		return strings.TrimSpace(o.permissionRequested.Reason)
	}
	return ""
}

func (o scriptActionOutcome) renderKey() string {
	if o.progress == nil {
		return ""
	}
	return strings.TrimSpace(o.progress.RenderKey)
}

func (o scriptActionOutcome) outputValue(key string) any {
	if o.progress == nil || len(o.progress.Output) == 0 {
		return nil
	}
	return o.progress.Output[key]
}

type scriptEventCapture struct {
	actionID uint64
	ch       chan struct{}
	mu       sync.Mutex
	outcome  scriptActionOutcome
}

func newScriptEventCapture(actionID uint64) *scriptEventCapture {
	return &scriptEventCapture{
		actionID: actionID,
		ch:       make(chan struct{}, 8),
	}
}

func (c *scriptEventCapture) sink(base protocol.EventSink) protocol.EventSink {
	return protocol.EventSink{
		Emit: func(ctx context.Context, typ, actor string, taskID *task.TaskID, agentID *agent.AgentID, payload any) (event.Event, error) {
			evt, err := base.Emit(ctx, typ, actor, taskID, agentID, payload)
			if err == nil {
				c.capture(typ, payload)
			}
			return evt, err
		},
		DeliverAgent: base.DeliverAgent,
	}
}

func (c *scriptEventCapture) capture(typ string, payload any) {
	c.mu.Lock()
	defer c.mu.Unlock()

	updated := false
	switch typ {
	case event.TypeActionProgress:
		p, ok := payload.(event.ActionProgressPayload)
		if ok && p.ActionID == c.actionID {
			cp := p
			c.outcome.progress = &cp
			updated = true
		}
	case event.TypeActionEnd:
		p, ok := payload.(event.ActionEndPayload)
		if ok && p.ActionID == c.actionID {
			cp := p
			c.outcome.actionEnd = &cp
			updated = true
		}
	case event.TypePermissionRequested:
		p, ok := payload.(event.PermissionRequestedPayload)
		if ok && p.ActionID == c.actionID {
			cp := p
			c.outcome.permissionRequested = &cp
			updated = true
		}
	case event.TypeUserApprovalRequested:
		p, ok := payload.(event.UserApprovalRequestedPayload)
		if ok && p.ActionID == c.actionID {
			cp := p
			c.outcome.userApprovalRequested = &cp
			updated = true
		}
	}
	if updated {
		select {
		case c.ch <- struct{}{}:
		default:
		}
	}
}

func (c *scriptEventCapture) captureEvent(evt event.Event) {
	switch evt.Type {
	case event.TypeActionProgress:
		var p event.ActionProgressPayload
		if err := json.Unmarshal(evt.Payload, &p); err == nil {
			c.capture(evt.Type, p)
		}
	case event.TypeActionEnd:
		var p event.ActionEndPayload
		if err := json.Unmarshal(evt.Payload, &p); err == nil {
			c.capture(evt.Type, p)
		}
	case event.TypePermissionRequested:
		var p event.PermissionRequestedPayload
		if err := json.Unmarshal(evt.Payload, &p); err == nil {
			c.capture(evt.Type, p)
		}
	case event.TypeUserApprovalRequested:
		var p event.UserApprovalRequestedPayload
		if err := json.Unmarshal(evt.Payload, &p); err == nil {
			c.capture(evt.Type, p)
		}
	}
}

func (c *scriptEventCapture) snapshot() scriptActionOutcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outcome
}

func (c *scriptEventCapture) wait(ctx context.Context, executionMode action.ActionExecutionMode, events <-chan event.Event) (scriptActionOutcome, error) {
	if executionMode == action.ExecutionInline {
		return c.snapshot(), nil
	}

	deadline := time.NewTimer(scriptActionWaitTimeout)
	defer deadline.Stop()
	deadlineCh := deadline.C
	for {
		outcome := c.snapshot()
		if outcome.progress != nil || outcome.actionEnd != nil {
			return outcome, nil
		}
		if outcome.permissionRequested != nil || outcome.userApprovalRequested != nil {
			if deadlineCh != nil {
				if !deadline.Stop() {
					select {
					case <-deadline.C:
					default:
					}
				}
				deadlineCh = nil
			}
		}
		select {
		case <-ctx.Done():
			return c.snapshot(), ctx.Err()
		case <-deadlineCh:
			return c.snapshot(), fmt.Errorf("timed out waiting for %d", c.actionID)
		case <-c.ch:
		case evt, ok := <-events:
			if !ok {
				continue
			}
			c.captureEvent(evt)
		}
	}
}

func (s *scriptExecutor) executeActionNow(act action.Action) (scriptActionOutcome, error) {
	if s == nil || s.engine == nil {
		return scriptActionOutcome{}, fmt.Errorf("script engine is not configured")
	}
	spec, ok := s.engine.registry.Get(act.Kind)
	if !ok {
		return scriptActionOutcome{}, fmt.Errorf("unknown action kind %q", act.Kind)
	}

	actionID := s.engine.allocateActionID()
	capture := newScriptEventCapture(actionID)
	eventCh, unsubscribe := s.engine.rt.SubscribeEvents(64)
	defer unsubscribe()
	inv := protocol.Invocation{
		Events:          capture.sink(s.inv.Events),
		DetachedActions: s.engine.detachedActions,
		DispatchAction: func(ctx context.Context, follow action.Action) error {
			_, err := s.executeActionNow(follow)
			return err
		},
		AgentID:  s.inv.AgentID,
		TaskID:   s.inv.TaskID,
		ActionID: actionID,
		Action:   act,
		Spec:     spec,
	}

	switch spec.ExecutionMode {
	case action.ExecutionInline:
		if act.Kind == action.KindScript {
			return scriptActionOutcome{}, fmt.Errorf("nested script actions are not allowed")
		}
		if handler, ok := s.engine.instantHandlers[act.Kind]; ok {
			if err := handler.Handle(s.ctx, inv); err != nil {
				return scriptActionOutcome{}, err
			}
			return capture.wait(s.ctx, spec.ExecutionMode, eventCh)
		}
		return scriptActionOutcome{}, fmt.Errorf("no instant handler for %q", act.Kind)
	case action.ExecutionAsync:
		if handler, ok := s.engine.detachedHandlers[act.Kind]; ok {
			if err := handler.Start(s.ctx, inv); err != nil {
				return scriptActionOutcome{}, err
			}
			return capture.wait(s.ctx, spec.ExecutionMode, eventCh)
		}
		return scriptActionOutcome{}, fmt.Errorf("no detached handler for %q", act.Kind)
	default:
		return scriptActionOutcome{}, fmt.Errorf("unsupported action execution mode %q", spec.ExecutionMode)
	}
}

func errStringAsError(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	return fmt.Errorf("%s", text)
}

func wrapStarlarkMethodError(method string, err error) error {
	if err == nil {
		return nil
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return err
	}
	text := strings.TrimSpace(err.Error())
	if strings.HasPrefix(text, method+":") {
		return err
	}
	return fmt.Errorf("%s: %w", method, err)
}

func stringValue(v any) string {
	text, _ := v.(string)
	return strings.TrimSpace(text)
}

func intValue(v any) (int, bool) {
	switch value := v.(type) {
	case int:
		return value, true
	case int32:
		return int(value), true
	case int64:
		return int(value), true
	case float64:
		return int(value), true
	default:
		return 0, false
	}
}

func starlarkErrString(err error) starlark.String {
	if err == nil {
		return starlark.String("")
	}
	return starlark.String(strings.TrimSpace(err.Error()))
}

func starlarkErrOnly(err error) (starlark.Value, error) {
	return starlarkErrString(err), nil
}

func starlarkValueAndErr(value starlark.Value, err error) (starlark.Value, error) {
	return starlark.Tuple{value, starlarkErrString(err)}, nil
}

func starlarkValuesAndErr(values []starlark.Value, err error) (starlark.Value, error) {
	if len(values) == 0 {
		return starlarkErrOnly(err)
	}
	out := make(starlark.Tuple, 0, len(values)+1)
	out = append(out, values...)
	out = append(out, starlarkErrString(err))
	return out, nil
}
