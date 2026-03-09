package toolhandler

import (
	"context"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/task"
)

type actionHandler struct {
	rt              *runtime.Runtime
	requiresNetwork func(string) bool
}

type detachedStartRequest struct {
	ActionID  uint64
	Name      string
	Input     map[string]any
	TimeoutMS int64
}

func NewDefaultDetachedHandlers(rt *runtime.Runtime, requiresNetwork func(string) bool) map[action.ActionKind]protocol.DetachedHandler {
	h := actionHandler{rt: rt, requiresNetwork: requiresNetwork}
	return map[action.ActionKind]protocol.DetachedHandler{
		action.KindFilesystem: h,
		action.KindTerminal:   h,
	}
}

func (h actionHandler) Start(ctx context.Context, inv protocol.Invocation) error {
	req, ok := startRequestFromAction(inv)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "", "missing start payload")
		return nil
	}
	if req.Name == "" {
		inv.EmitFailed(ctx, req.ActionID, "", "missing tool name")
		return nil
	}
	if req.Input == nil {
		req.Input = map[string]any{}
	}
	if req.Name == "filesystem" && h.rt.ProjectRoot() != "" {
		req.Input["__project_root"] = h.rt.ProjectRoot()
		if renderKey, err := tool.FilesystemRenderKeyForInput(h.rt.ProjectRoot(), req.Input); err == nil {
			if existing, ok := inv.DetachedActions.GetRendered(renderKey); ok && len(existing.Output) > 0 {
				req.Input["__seed_render_output"] = tool.CloneMap(existing.Output)
			}
		}
	}
	reqID := inv.ActionID
	req.ActionID = reqID
	timeout := 5 * time.Second
	if req.TimeoutMS > 0 {
		timeout = time.Duration(req.TimeoutMS) * time.Millisecond
	}
	exec, ok := h.rt.LookupTool(req.Name)
	if !ok {
		inv.EmitFailed(ctx, reqID, req.Name, "unknown tool")
		return nil
	}
	resume := action.ActionRequest{
		Kind:     inv.Action.Kind,
		ActionID: reqID,
		Timeout:  timeout,
		Action:   inv.Action,
	}
	if approval := approvalForToolAction(exec, req.Name, req.Input, nil); !inv.SkipUserApproval() && approval.Required && strings.EqualFold(approval.Target, "user") {
		reason := strings.TrimSpace(approval.Reason)
		if reason == "" {
			reason = "dangerous tool requires direct user approval"
		}
		_, _ = h.rt.EmitEvent(ctx, event.TypeUserApprovalRequested, "runtime", &inv.TaskID, &inv.AgentID, event.UserApprovalRequestedPayload{
			ActionID: reqID,
			Tool:     req.Name,
			Reason:   reason,
			Input:    req.Input,
		})
		_, _ = h.rt.EmitEvent(ctx, event.TypeTaskBlocked, "runtime", &inv.TaskID, &inv.AgentID, event.TaskBlockedPayload{Reason: "waiting for direct user approval"})
		resume.SkipUserApproval = true
		h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
			TaskID:        inv.TaskID,
			AgentID:       inv.AgentID,
			Reason:        reason,
			Target:        protocol.PermissionTargetUser,
			ActionRequest: &resume,
		})
		return nil
	}
	if t, ok := h.rt.TaskByID(inv.TaskID); ok {
		if !inv.SkipPermissionCheck() && toolRequiresNetworkExec(exec, req.Name, req.Input, h.requiresNetwork) && t.Scope.Network == task.NetworkDeny {
			reason := "network denied by scope"
			requested := task.Scope{Paths: t.Scope.Paths, Perms: t.Scope.Perms, Network: task.NetworkAllow}
			_, _ = h.rt.EmitEvent(ctx, event.TypePermissionDenied, "runtime", &inv.TaskID, &inv.AgentID, event.PermissionDeniedPayload{Reason: reason})
			_, _ = h.rt.EmitEvent(ctx, event.TypePermissionRequested, "runtime", &inv.TaskID, &inv.AgentID, event.PermissionRequestedPayload{
				Reason:         reason,
				RequestedScope: requested,
				Target:         "supervisor",
				ActionID:       reqID,
				Tool:           req.Name,
				Input:          req.Input,
			})
			_, _ = h.rt.EmitEvent(ctx, event.TypeTaskBlocked, "runtime", &inv.TaskID, &inv.AgentID, event.TaskBlockedPayload{Reason: "permission denied"})
			resume.SkipPermissionCheck = true
			h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
				TaskID:        inv.TaskID,
				AgentID:       inv.AgentID,
				Reason:        reason,
				Scope:         requested,
				Target:        protocol.PermissionTargetSupervisor,
				ActionRequest: &resume,
			})
			inv.EmitFailed(ctx, reqID, req.Name, "permission denied")
			return nil
		}
	}

	now := time.Now()
	record := protocol.DetachedActionRecord{
		ActionID:  reqID,
		Kind:      inv.Action.Kind,
		TaskID:    inv.TaskID,
		AgentID:   inv.AgentID,
		Name:      req.Name,
		Tool:      exec,
		StartedAt: now,
		UpdatedAt: now,
		Timeout:   timeout,
		State: tool.State{
			ActionID: reqID,
			Name:     req.Name,
			Status:   tool.StatusRunning,
			Summary:  "starting " + req.Name,
			Snapshot: map[string]any{"input": tool.CloneMap(req.Input)},
		},
	}
	inv.DetachedActions.Store(record)
	inv.EmitRequested(ctx, reqID, req.Name)

	go runDetachedToolStart(protocol.Invocation{
		Events:          inv.Events,
		DetachedActions: inv.DetachedActions,
		AgentID:         inv.AgentID,
		TaskID:          inv.TaskID,
		ActionID:        inv.ActionID,
		Action:          inv.Action,
		Spec:            inv.Spec,
		Resume:          inv.Resume,
	}, exec, req, timeout)
	return nil
}

func runDetachedToolStart(inv protocol.Invocation, exec tool.Detached, req detachedStartRequest, timeout time.Duration) {
	ctx := context.Background()
	ctxTool, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state, err := exec.Start(ctxTool, tool.StartRequest{
		ActionID:  req.ActionID,
		Name:      req.Name,
		Input:     tool.CloneMap(req.Input),
		TimeoutMS: int64(timeout / time.Millisecond),
	})
	if err != nil {
		status := tool.StatusErrored
		if protocol.ErrorsIsDeadlineExceeded(err) {
			status = tool.StatusTimedOut
			inv.EmitTimeout(ctx, req.ActionID, req.Name, err.Error())
		}
		inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
			rec.State.Status = status
			rec.State.Error = err.Error()
			rec.State.Summary = err.Error()
			rec.UpdatedAt = time.Now()
		})
		inv.EmitProgress(ctx, req.ActionID, req.Name, tool.State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: protocol.FormatActionIDKey(req.ActionID),
			Status:    status,
			Summary:   err.Error(),
			Error:     err.Error(),
		}, action.Rendered{ActionID: req.ActionID, RenderKey: protocol.FormatActionIDKey(req.ActionID), Summary: err.Error()})
		inv.EmitEnd(ctx, req.ActionID, req.Name, "error", true)
		inv.DetachedActions.MarkEnded(req.ActionID)
		return
	}
	inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
		rec.State = protocol.CloneToolState(state)
		rec.UpdatedAt = time.Now()
	})
	rendered, renderErr := exec.Render(protocol.CloneToolState(state))
	if renderErr != nil {
		inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
			rec.State.Status = tool.StatusErrored
			rec.State.Error = renderErr.Error()
			rec.State.Summary = renderErr.Error()
			rec.UpdatedAt = time.Now()
		})
		inv.EmitProgress(ctx, req.ActionID, req.Name, tool.State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: protocol.FormatActionIDKey(req.ActionID),
			Status:    tool.StatusErrored,
			Summary:   renderErr.Error(),
			Error:     renderErr.Error(),
		}, action.Rendered{ActionID: req.ActionID, RenderKey: protocol.FormatActionIDKey(req.ActionID), Summary: renderErr.Error()})
		inv.EmitEnd(ctx, req.ActionID, req.Name, "error", true)
		inv.DetachedActions.MarkEnded(req.ActionID)
		return
	}
	inv.EmitProgress(ctx, req.ActionID, req.Name, state, rendered)
	if state.Status != tool.StatusRunning {
		status := "ok"
		if state.Status == tool.StatusCancelled {
			status = "cancelled"
		}
		if state.Status == tool.StatusErrored || state.Status == tool.StatusTimedOut {
			status = "error"
		}
		inv.EmitEnd(ctx, req.ActionID, req.Name, status, true)
		inv.DetachedActions.MarkEnded(req.ActionID)
	}
}

func startRequestFromAction(inv protocol.Invocation) (detachedStartRequest, bool) {
	switch inv.Action.Kind {
	case action.KindFilesystem:
		if inv.Action.Filesystem == nil {
			return detachedStartRequest{}, false
		}
		p := inv.Action.Filesystem
		input := map[string]any{
			"method": p.Method,
			"path":   p.Path,
		}
		if strings.EqualFold(strings.TrimSpace(p.Method), "read_range") || p.StartLine != 0 {
			input["start_line"] = p.StartLine
		}
		if strings.EqualFold(strings.TrimSpace(p.Method), "read_range") || p.LineCount != 0 {
			input["line_count"] = p.LineCount
		}
		if strings.TrimSpace(p.FilenameRegex) != "" {
			input["filename_regex"] = p.FilenameRegex
		}
		if strings.TrimSpace(p.Content) != "" {
			input["content"] = p.Content
		}
		if p.MaxResults > 0 {
			input["max_results"] = p.MaxResults
		}
		return detachedStartRequest{Name: "filesystem", Input: input}, true
	case action.KindTerminal:
		if inv.Action.Terminal == nil {
			return detachedStartRequest{}, false
		}
		p := inv.Action.Terminal
		if strings.TrimSpace(p.Content) == "" {
			return detachedStartRequest{}, false
		}
		hasPID := p.PID > 0
		hasType := strings.TrimSpace(p.TerminalType) != ""
		if hasPID == hasType {
			return detachedStartRequest{}, false
		}
		input := map[string]any{"content": p.Content}
		if hasPID {
			input["pid"] = p.PID
		}
		if hasType {
			input["terminal_type"] = p.TerminalType
		}
		return detachedStartRequest{Name: "terminal", Input: input}, true
	default:
		return detachedStartRequest{}, false
	}
}

func approvalForToolAction(exec tool.Detached, actionName string, input map[string]any, state *tool.State) tool.ApprovalSpec {
	if aware, ok := exec.(tool.ApprovalAware); ok {
		return aware.ApprovalFor(toolOperationName(actionName, input), input, state)
	}
	spec := exec.Spec()
	for _, op := range spec.Operations {
		if strings.EqualFold(strings.TrimSpace(op.Name), toolOperationName(actionName, input)) && op.Approval.Required {
			return op.Approval
		}
	}
	return spec.Approval
}

func toolOperationName(toolName string, input map[string]any) string {
	if op, _ := input["operation"].(string); strings.TrimSpace(op) != "" {
		return strings.TrimSpace(op)
	}
	if method, _ := input["method"].(string); strings.TrimSpace(method) != "" {
		return strings.TrimSpace(method)
	}
	return strings.TrimSpace(toolName)
}

func toolRequiresNetworkExec(exec tool.Detached, name string, input map[string]any, fallback func(string) bool) bool {
	if aware, ok := exec.(tool.NetworkAware); ok {
		return aware.RequiresNetwork(toolOperationName(name, input), input)
	}
	if fallback == nil {
		return true
	}
	return fallback(name)
}
