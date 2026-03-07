package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nox/internal/nox/actionlog"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"github.com/nox/internal/nox/tool"
	"go.uber.org/zap"
)

func (r *Runtime) handleAction(ctx context.Context, aid agent.AgentID, tid task.TaskID, act llmreply.Action) error {
	r.publishAction(actionlog.Summarize(time.Now(), tid, uint64(aid), act))

	_, _ = r.emit(ctx, event.TypeActionPlanned, fmt.Sprintf("agent:%d", aid), &tid, &aid, struct {
		Kind string `json:"kind"`
	}{Kind: string(act.Kind())})

	zap.L().Info("handling action", zap.String("kind", string(act.Kind())), zap.Uint64("task_id", uint64(tid)), zap.Uint64("agent_id", uint64(aid)))
	switch a := act.(type) {
	case llmreply.LLMRequestAction:
		return r.runLLMForAgentAction(ctx, aid, tid, a)
	case llmreply.StatusUpdateAction:
		if t, ok := r.store.Graph.Get(tid); ok {
			if t.Parent != nil {
				if parentAID, ok := r.store.AgentForTask(*t.Parent); ok && parentAID != 0 {
					pl := event.StatusUpdatedPayload{
						ChildStatus: map[string]llmreply.Status{
							fmt.Sprintf("%d", tid): {State: a.Status.State, Summary: strings.TrimSpace(a.Status.Summary)},
						},
					}
					r.bus.Deliver(parentAID, event.Event{Type: event.TypeStatusUpdated, Payload: event.MustMarshalPayload(pl)})
				}
			}
		}
		return nil
	case llmreply.FinishAction:
		t, ok := r.store.Graph.Get(tid)
		if !ok {
			return fmt.Errorf("unknown task %d", tid)
		}
		// Control plane may have blocked/dropped the task; don't let a late FinishAction override it.
		if t.Status == task.StatusBlocked || t.Status == task.StatusDropped {
			return nil
		}

		from := t.Status
		to := task.StatusFinished
		_, err := r.emit(ctx, event.TypeTaskStatusChanged, "runtime", &tid, &aid, event.TaskStatusChangedPayload{From: string(from), To: string(to)})
		if err != nil {
			return err
		}
		_, _ = r.emit(ctx, event.TypeAgentExit, fmt.Sprintf("agent:%d", aid), &tid, &aid, event.AgentExitPayload{Reason: a.Reason})
		r.bus.Unregister(aid)
		r.mu.Lock()
		if cancel := r.agents[aid]; cancel != nil {
			cancel()
			delete(r.agents, aid)
		}
		delete(r.agentObjs, aid)
		if r.runningAgents > 0 {
			r.runningAgents--
		}
		r.mu.Unlock()
		return nil
	case llmreply.ToolAction:
		req := a.Request
		if req.Name == "" {
			payload := event.ToolFailedPayload{RequestID: req.ID, Tool: req.Name, Reason: "missing tool name"}
			_, _ = r.emit(ctx, event.TypeToolFailed, "runtime", &tid, &aid, payload)
			r.bus.Deliver(aid, event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(payload)})
			return nil
		}
		if req.Input == nil {
			req.Input = map[string]any{}
		}
		if req.Name == "filesystem" && r.projectRoot != "" {
			req.Input["__project_root"] = r.projectRoot
		}

		reqID := req.ID
		if reqID == "" {
			reqID = fmt.Sprintf("%d:%d:%d", tid, aid, time.Now().UnixNano())
		}

		timeout := 5 * time.Second
		if req.TimeoutMS > 0 {
			timeout = time.Duration(req.TimeoutMS) * time.Millisecond
		}

		exec, ok := r.tools.Get(req.Name)
		if !ok {
			payload := event.ToolFailedPayload{RequestID: reqID, Tool: req.Name, Reason: "unknown tool"}
			_, _ = r.emit(ctx, event.TypeToolFailed, "runtime", &tid, &aid, payload)
			r.bus.Deliver(aid, event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(payload)})
			return nil
		}
		spec := exec.Spec()

		if spec.Approval.Required && strings.EqualFold(spec.Approval.Target, "user") {
			reason := strings.TrimSpace(spec.Approval.Reason)
			if reason == "" {
				reason = "dangerous tool requires direct user approval"
			}
			if req.Name == "terminal_input" {
				reason = tool.TerminalApprovalReasonForRuntime(req.Input)
			}
			_, _ = r.emit(ctx, event.TypeUserApprovalRequested, "runtime", &tid, &aid, event.UserApprovalRequestedPayload{RequestID: reqID, Tool: req.Name, Reason: reason, Input: req.Input})
			_, _ = r.emit(ctx, event.TypeTaskBlocked, "runtime", &tid, &aid, event.TaskBlockedPayload{Reason: "waiting for direct user approval"})
			r.enqueuePermission(permissionRequest{TaskID: tid, AgentID: aid, Reason: reason, Target: permissionTargetUser, ToolRequest: &toolRequest{RequestID: reqID, Name: req.Name, Input: req.Input, Timeout: timeout}})
			return nil
		}

		// Scope enforcement (minimal MVP): only tools that need network are gated by network deny.
		if t, ok := r.store.Graph.Get(tid); ok {
			if toolRequiresNetwork(req.Name) && t.Scope.Network == task.NetworkDeny {
				reason := "network denied by scope"
				requested := task.Scope{Paths: t.Scope.Paths, Perms: t.Scope.Perms, Network: task.NetworkAllow}
				_, _ = r.emit(ctx, event.TypePermissionDenied, "runtime", &tid, &aid, event.PermissionDeniedPayload{Reason: reason})
				_, _ = r.emit(ctx, event.TypePermissionRequested, "runtime", &tid, &aid, event.PermissionRequestedPayload{Reason: reason, RequestedScope: requested, Target: "supervisor", RequestID: reqID, Tool: req.Name, Input: req.Input})
				_, _ = r.emit(ctx, event.TypeTaskBlocked, "runtime", &tid, &aid, event.TaskBlockedPayload{Reason: "permission denied"})
				r.enqueuePermission(permissionRequest{TaskID: tid, AgentID: aid, Reason: reason, Scope: requested, Target: permissionTargetSupervisor, ToolRequest: &toolRequest{RequestID: reqID, Name: req.Name, Input: req.Input, Timeout: timeout}})
				payload := event.ToolFailedPayload{RequestID: reqID, Tool: req.Name, Reason: "permission denied"}
				_, _ = r.emit(ctx, event.TypeToolFailed, "runtime", &tid, &aid, payload)
				r.bus.Deliver(aid, event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(payload)})
				return nil
			}
		}

		_, _ = r.emit(ctx, event.TypeToolRequested, "runtime", &tid, &aid, event.ToolRequestedPayload{
			RequestID: reqID,
			Tool:      req.Name,
			Input:     req.Input,
			TimeoutMS: int64(timeout / time.Millisecond),
		})

		go r.execTool(context.Background(), tid, aid, toolRequest{RequestID: reqID, Name: req.Name, Input: req.Input, Timeout: timeout})
		return nil

	case llmreply.SpawnAction:
		// Request spawn of a new agent for a child task.
		child := task.TaskID(a.TaskID)
		if child == 0 {
			return nil
		}
		_, _ = r.SpawnAgent(ctx, child)
		return nil
	case llmreply.PatchAction:
		target := task.TaskID(a.TaskID)
		if target == 0 {
			return nil
		}
		// Patch payload is generic JSON; normalize into task.Patch best-effort.
		b, _ := json.Marshal(a.Patch)
		var p task.Patch
		if err := json.Unmarshal(b, &p); err != nil {
			_, _ = r.emit(ctx, event.TypePatchRejected, "runtime", &target, &aid, event.PatchRejectedPayload{Patch: a.Patch, Reason: err.Error()})
			return nil
		}
		_ = r.PatchTask(ctx, target, p)
		return nil

	case llmreply.SayAction:
		// SAY is parent/supervisor -> child agent.
		// Protocol is task-id based so it can flow through the same control plane as the TUI.
		msg := strings.TrimSpace(a.Message)
		if msg == "" {
			return nil
		}

		// If a target task id is provided, prefer it.
		if a.TargetTaskID != 0 {
			// Route via the runtime controller path (task-id based).
			_ = r.SayTask(ctx, task.TaskID(a.TargetTaskID), msg)
			return nil
		}

		// Otherwise try to auto-route to the only child.
		var childTIDs []task.TaskID
		if t, ok := r.store.Graph.Get(tid); ok {
			childTIDs = append(childTIDs, t.Children...)
		}
		if len(childTIDs) == 1 {
			_ = r.SayTask(ctx, childTIDs[0], msg)
			return nil
		}

		// Ambiguous (0 or >1): do not route.
		zap.L().Warn("Ambiguous SAYAction with no target and !=1 children; dropping message", zap.Uint64("task_id", uint64(tid)), zap.Uint64("agent_id", uint64(aid)), zap.Int("num_children", len(childTIDs)))
		return nil

	default:
		return nil
	}
}

func toolRequiresNetwork(name string) bool {
	switch strings.TrimSpace(strings.ToLower(name)) {
	case "filesystem", "echo", "sleep", "terminal", "terminal_input", "fail_with_result":
		return false
	default:
		return true
	}
}
