package protocol

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

type EventSink struct {
	Emit         func(ctx context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error)
	DeliverAgent func(agent.AgentID, event.Event)
}

type ResumeInfo struct {
	SkipUserApproval    bool
	SkipPermissionCheck bool
}

type Invocation struct {
	Events          EventSink
	DetachedActions *DetachedActionManager
	DispatchAction  func(context.Context, action.Action) error
	AgentID         agent.AgentID
	SessionID       session.ID
	ActionID        uint64
	Action          action.Action
	Spec            action.Spec
	Resume          *ResumeInfo
}

type InstantHandler interface {
	Handle(ctx context.Context, inv Invocation) error
}

type DetachedHandler interface {
	Start(ctx context.Context, inv Invocation) error
}

type PermissionTarget string

const (
	PermissionTargetSupervisor PermissionTarget = "supervisor"
	PermissionTargetUser       PermissionTarget = "user"
)

type PermissionRequest struct {
	SessionID     session.ID
	AgentID       agent.AgentID
	Reason        string
	Scope         session.Scope
	Input         map[string]any
	Target        PermissionTarget
	ActionRequest *action.ActionRequest
}

type DetachedActionRecord struct {
	ActionID  uint64
	Kind      action.ActionKind
	Spec      action.Spec
	SessionID session.ID
	AgentID   agent.AgentID
	Name      string
	Tool      tool.Detached
	StartedAt time.Time
	UpdatedAt time.Time
	Timeout   time.Duration
	State     tool.State
	Ended     bool
}

type DetachedActionManager struct {
	mu      sync.RWMutex
	actions map[uint64]DetachedActionRecord
	renders map[string]action.Rendered
}

func NewDetachedActionManager() *DetachedActionManager {
	return &DetachedActionManager{
		actions: map[uint64]DetachedActionRecord{},
		renders: map[string]action.Rendered{},
	}
}

func (m *DetachedActionManager) Store(rec DetachedActionRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec.State = CloneToolState(rec.State)
	m.actions[rec.ActionID] = rec
}

func (m *DetachedActionManager) Get(actionID uint64) (DetachedActionRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.actions[actionID]
	if !ok {
		return DetachedActionRecord{}, false
	}
	rec.State = CloneToolState(rec.State)
	return rec, true
}

func (m *DetachedActionManager) Update(actionID uint64, fn func(*DetachedActionRecord)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.actions[actionID]
	if !ok {
		return
	}
	fn(&rec)
	rec.State = CloneToolState(rec.State)
	m.actions[actionID] = rec
}

func (m *DetachedActionManager) UpdateAndGet(actionID uint64, fn func(*DetachedActionRecord)) (DetachedActionRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.actions[actionID]
	if !ok {
		return DetachedActionRecord{}, false
	}
	fn(&rec)
	rec.State = CloneToolState(rec.State)
	m.actions[actionID] = rec
	return rec, true
}

func (m *DetachedActionManager) MarkEnded(actionID uint64) {
	m.Update(actionID, func(rec *DetachedActionRecord) {
		rec.Ended = true
	})
}

func (m *DetachedActionManager) MergeRendered(rec DetachedActionRecord, rendered action.Rendered) action.Rendered {
	key := strings.TrimSpace(rendered.RenderKey)
	if key == "" {
		key = strings.TrimSpace(rec.State.RenderKey)
	}
	if key == "" && rec.ActionID != 0 {
		key = fmt.Sprintf("%d", rec.ActionID)
	}

	next := CloneRendered(rendered)
	next.RenderKey = key

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.renders[key]; ok {
		next.Output = tool.MergeRenderedOutput(rec.Name, existing.Output, next.Output)
	}
	m.renders[key] = CloneRendered(next)
	return next
}

func (m *DetachedActionManager) GetRendered(renderKey string) (action.Rendered, bool) {
	key := strings.TrimSpace(renderKey)
	if key == "" {
		return action.Rendered{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rendered, ok := m.renders[key]
	if !ok {
		return action.Rendered{}, false
	}
	return CloneRendered(rendered), true
}

func (m *DetachedActionManager) GetByRenderKey(renderKey string) (DetachedActionRecord, bool) {
	key := strings.TrimSpace(renderKey)
	if key == "" {
		return DetachedActionRecord{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rec := range m.actions {
		if strings.TrimSpace(rec.State.RenderKey) == key {
			rec.State = CloneToolState(rec.State)
			return rec, true
		}
	}
	return DetachedActionRecord{}, false
}

func (m *DetachedActionManager) Delete(actionID uint64) {
	if actionID == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.actions[actionID]
	if ok {
		renderKey := strings.TrimSpace(rec.State.RenderKey)
		if renderKey == "" {
			renderKey = fmt.Sprintf("%d", actionID)
		}
		delete(m.renders, renderKey)
	}
	delete(m.actions, actionID)
}

func (m *DetachedActionManager) Close(ctx context.Context, actionID uint64, input map[string]any) error {
	if actionID == 0 {
		return fmt.Errorf("missing detached action_id")
	}
	if _, ok := m.Get(actionID); !ok {
		return nil
	}
	_, _ = m.Cancel(ctx, actionID, input)
	m.Delete(actionID)
	return nil
}

func (m *DetachedActionManager) Cancel(ctx context.Context, actionID uint64, input map[string]any) (DetachedActionRecord, error) {
	rec, _, err := m.applyControl(ctx, actionID, input, func(ctx context.Context, rec DetachedActionRecord, req tool.ControlRequest) (tool.State, error) {
		return rec.Tool.Cancel(ctx, CloneToolState(rec.State), req)
	})
	return rec, err
}

func (m *DetachedActionManager) UpdateAction(ctx context.Context, actionID uint64, input map[string]any) (DetachedActionRecord, action.Rendered, error) {
	return m.applyControl(ctx, actionID, input, func(ctx context.Context, rec DetachedActionRecord, req tool.ControlRequest) (tool.State, error) {
		return rec.Tool.Update(ctx, CloneToolState(rec.State), req)
	})
}

func (m *DetachedActionManager) Status(ctx context.Context, actionID uint64, input map[string]any) (DetachedActionRecord, action.Rendered, error) {
	return m.applyControl(ctx, actionID, input, func(ctx context.Context, rec DetachedActionRecord, req tool.ControlRequest) (tool.State, error) {
		return rec.Tool.Status(ctx, CloneToolState(rec.State), req)
	})
}

func (m *DetachedActionManager) RenderAction(_ context.Context, actionID uint64) (DetachedActionRecord, action.Rendered, error) {
	rec, ok := m.Get(actionID)
	if !ok {
		return DetachedActionRecord{}, action.Rendered{}, fmt.Errorf("unknown detached action")
	}
	rendered, err := rec.Tool.Render(CloneToolState(rec.State))
	if err != nil {
		return rec, action.Rendered{}, err
	}
	return rec, rendered, nil
}

func (m *DetachedActionManager) applyControl(
	ctx context.Context,
	actionID uint64,
	input map[string]any,
	apply func(context.Context, DetachedActionRecord, tool.ControlRequest) (tool.State, error),
) (DetachedActionRecord, action.Rendered, error) {
	if actionID == 0 {
		return DetachedActionRecord{}, action.Rendered{}, fmt.Errorf("missing detached action_id")
	}
	rec, ok := m.Get(actionID)
	if !ok {
		return DetachedActionRecord{}, action.Rendered{}, fmt.Errorf("unknown detached action")
	}
	next, err := apply(ctx, rec, tool.ControlRequest{ActionID: actionID, Input: tool.CloneMap(input)})
	if err != nil {
		rec.State.Status = tool.StatusErrored
		rec.State.Error = err.Error()
		rec.State.Summary = err.Error()
		m.Update(actionID, func(current *DetachedActionRecord) {
			current.State = CloneToolState(rec.State)
			current.UpdatedAt = time.Now()
		})
		return rec, action.Rendered{
			ActionID:  rec.ActionID,
			RenderKey: rec.State.RenderKey,
			Summary:   err.Error(),
			Output:    tool.CloneMap(rec.State.Snapshot),
		}, err
	}
	rec, _ = m.UpdateAndGet(actionID, func(current *DetachedActionRecord) {
		current.State = CloneToolState(next)
		current.UpdatedAt = time.Now()
	})
	rendered, renderErr := rec.Tool.Render(CloneToolState(rec.State))
	if renderErr != nil {
		rec.State.Status = tool.StatusErrored
		rec.State.Error = renderErr.Error()
		rec.State.Summary = renderErr.Error()
		m.Update(actionID, func(current *DetachedActionRecord) {
			current.State = CloneToolState(rec.State)
			current.UpdatedAt = time.Now()
		})
		return rec, action.Rendered{
			ActionID:  rec.ActionID,
			RenderKey: rec.State.RenderKey,
			Summary:   renderErr.Error(),
			Output:    tool.CloneMap(rec.State.Snapshot),
		}, renderErr
	}
	return rec, rendered, nil
}

func CloneToolState(state tool.State) tool.State {
	state.Snapshot = tool.CloneMap(state.Snapshot)
	state.Result = tool.CloneMap(state.Result)
	return state
}

func CloneRendered(rendered action.Rendered) action.Rendered {
	rendered.Output = tool.CloneMap(rendered.Output)
	return rendered
}

func (inv Invocation) EmitRequested(ctx context.Context, actionID uint64, name string) {
	inv.EmitStart(ctx, actionID, name)
}

func (inv Invocation) EmitStart(ctx context.Context, actionID uint64, name string) {
	payload := event.ActionStartPayload{
		Kind:          string(inv.Action.Kind),
		ActionID:      actionID,
		Name:          name,
		ExecutionMode: string(inv.Spec.ExecutionMode),
		Visibility:    string(inv.Spec.Visibility),
		ClosePolicy:   string(inv.Spec.ClosePolicy),
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionStart, "runtime", &inv.SessionID, &inv.AgentID, payload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionStart, Payload: event.MustMarshalPayload(payload)})
}

func (inv Invocation) EmitProgress(ctx context.Context, actionID uint64, name string, state tool.State, rendered action.Rendered) {
	summary := FirstNonEmpty(strings.TrimSpace(rendered.Summary), strings.TrimSpace(state.Error), strings.TrimSpace(state.Summary))
	if state.Status == tool.StatusErrored || state.Status == tool.StatusTimedOut || state.Status == tool.StatusCancelled {
		summary = FirstNonEmpty(strings.TrimSpace(state.Error), strings.TrimSpace(state.Summary), strings.TrimSpace(rendered.Summary))
	}
	rendered = inv.DetachedActions.MergeRendered(DetachedActionRecord{
		ActionID: actionID,
		Name:     name,
		State:    state,
		Spec:     inv.Spec,
	}, rendered)
	payload := event.ActionProgressPayload{
		Kind:          string(inv.Action.Kind),
		ActionID:      actionID,
		Name:          name,
		Status:        string(state.Status),
		Summary:       summary,
		RenderKey:     rendered.RenderKey,
		Display:       rendered.Display,
		Output:        rendered.Output,
		ExecutionMode: string(inv.Spec.ExecutionMode),
		Visibility:    string(inv.Spec.Visibility),
		ClosePolicy:   string(inv.Spec.ClosePolicy),
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.SessionID, &inv.AgentID, payload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
}

func (inv Invocation) EmitResult(ctx context.Context, actionID uint64, name, summary string, output map[string]any) {
	evtPayload := event.ActionProgressPayload{
		Kind:          string(inv.Action.Kind),
		ActionID:      actionID,
		Name:          name,
		Status:        string(tool.StatusCompleted),
		RenderKey:     FormatActionIDKey(actionID),
		Output:        output,
		Summary:       summary,
		ExecutionMode: string(inv.Spec.ExecutionMode),
		Visibility:    string(inv.Spec.Visibility),
		ClosePolicy:   string(inv.Spec.ClosePolicy),
	}
	if actionID == 0 {
		evtPayload.RenderKey = name
	}
	if evtPayload.RenderKey == "" {
		evtPayload.RenderKey = string(inv.Action.Kind)
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.SessionID, &inv.AgentID, evtPayload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(evtPayload)})
}

func (inv Invocation) EmitFailed(ctx context.Context, actionID uint64, name, reason string) {
	inv.EmitFailedWithOutput(ctx, actionID, name, reason, nil)
}

func (inv Invocation) EmitFailedWithOutput(ctx context.Context, actionID uint64, name, reason string, output map[string]any) {
	display := ""
	if strings.Contains(strings.TrimSpace(reason), "\n") {
		display = strings.TrimSpace(reason)
	}
	payload := event.ActionProgressPayload{
		Kind:          string(inv.Action.Kind),
		ActionID:      actionID,
		Name:          name,
		Status:        string(tool.StatusErrored),
		Summary:       reason,
		RenderKey:     FormatActionIDKey(actionID),
		Display:       display,
		Output:        output,
		ExecutionMode: string(inv.Spec.ExecutionMode),
		Visibility:    string(inv.Spec.Visibility),
		ClosePolicy:   string(inv.Spec.ClosePolicy),
	}
	if payload.RenderKey == "" {
		payload.RenderKey = name
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.SessionID, &inv.AgentID, payload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
	if actionID == 0 {
		inv.EmitEnd(ctx, 0, FirstNonEmpty(name, string(inv.Action.Kind)), "error", true)
	}
}

func (inv Invocation) EmitTimeout(ctx context.Context, actionID uint64, name, reason string) {
	_, _ = inv.Events.Emit(ctx, event.TypeActionTimeout, "runtime", &inv.SessionID, &inv.AgentID, event.ActionTimeoutPayload{
		Kind:     string(inv.Action.Kind),
		ActionID: actionID,
		Name:     name,
		Reason:   reason,
	})
}

func (inv Invocation) EmitEnd(ctx context.Context, actionID uint64, name, status string, deliver bool) {
	payload := event.ActionEndPayload{
		Kind:     string(inv.Action.Kind),
		ActionID: actionID,
		Name:     name,
		Status:   status,
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionEnd, "runtime", &inv.SessionID, &inv.AgentID, payload)
	if deliver {
		inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionEnd, Payload: event.MustMarshalPayload(payload)})
	}
}

func (inv Invocation) FinishResult(ctx context.Context, summary string) {
	inv.FinishResultWithOutput(ctx, summary, nil)
}

func (inv Invocation) FinishResultWithOutput(ctx context.Context, summary string, output map[string]any) {
	inv.EmitResult(ctx, inv.ActionID, "", summary, output)
	inv.EmitEnd(ctx, inv.ActionID, string(inv.Action.Kind), "ok", true)
}

func (inv Invocation) DispatchFollowUp(ctx context.Context, act action.Action) error {
	if inv.DispatchAction == nil {
		return fmt.Errorf("follow-up dispatch is unavailable")
	}
	return inv.DispatchAction(ctx, act)
}

func (inv Invocation) SkipUserApproval() bool {
	return inv.Resume != nil && inv.Resume.SkipUserApproval
}

func (inv Invocation) SkipPermissionCheck() bool {
	return inv.Resume != nil && inv.Resume.SkipPermissionCheck
}

func DetachedFailureReason(state tool.State, renderedSummary string) string {
	if errText := strings.TrimSpace(state.Error); errText != "" {
		return errText
	}
	if summary := strings.TrimSpace(renderedSummary); summary != "" {
		return summary
	}
	return strings.TrimSpace(state.Summary)
}

func FirstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func ErrorsIsDeadlineExceeded(err error) bool {
	return err == context.DeadlineExceeded || (err != nil && strings.Contains(err.Error(), context.DeadlineExceeded.Error()))
}

func FormatActionIDKey(actionID uint64) string {
	if actionID == 0 {
		return ""
	}
	return fmt.Sprintf("%d", actionID)
}

func EmitDetachedProgress(ctx context.Context, sink EventSink, rec DetachedActionRecord, rendered action.Rendered) {
	summary := FirstNonEmpty(strings.TrimSpace(rendered.Summary), strings.TrimSpace(rec.State.Error), strings.TrimSpace(rec.State.Summary))
	if rec.State.Status == tool.StatusErrored || rec.State.Status == tool.StatusTimedOut || rec.State.Status == tool.StatusCancelled {
		summary = FirstNonEmpty(strings.TrimSpace(rec.State.Error), strings.TrimSpace(rec.State.Summary), strings.TrimSpace(rendered.Summary))
	}
	payload := event.ActionProgressPayload{
		Kind:          string(rec.Kind),
		ActionID:      rec.ActionID,
		Name:          rec.Name,
		Status:        string(rec.State.Status),
		Summary:       summary,
		RenderKey:     rendered.RenderKey,
		Display:       rendered.Display,
		Output:        rendered.Output,
		ExecutionMode: string(rec.Spec.ExecutionMode),
		Visibility:    string(rec.Spec.Visibility),
		ClosePolicy:   string(rec.Spec.ClosePolicy),
	}
	_, _ = sink.Emit(ctx, event.TypeActionProgress, "runtime", &rec.SessionID, &rec.AgentID, payload)
	sink.DeliverAgent(rec.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
}

func EmitDetachedEnd(ctx context.Context, sink EventSink, rec DetachedActionRecord) {
	status := "ok"
	switch rec.State.Status {
	case tool.StatusCancelled:
		status = "cancelled"
	case tool.StatusErrored, tool.StatusTimedOut:
		status = "error"
	}
	payload := event.ActionEndPayload{
		Kind:     string(rec.Kind),
		ActionID: rec.ActionID,
		Name:     rec.Name,
		Status:   status,
	}
	_, _ = sink.Emit(ctx, event.TypeActionEnd, "runtime", &rec.SessionID, &rec.AgentID, payload)
	sink.DeliverAgent(rec.AgentID, event.Event{Type: event.TypeActionEnd, Payload: event.MustMarshalPayload(payload)})
}
