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
	}{Kind: string(act.Kind)})

	zap.L().Info("handling action", zap.String("kind", string(act.Kind)), zap.Uint64("task_id", uint64(tid)), zap.Uint64("agent_id", uint64(aid)))
	emitActionResult := func(summary string, payload any) {
		_, _ = r.emit(ctx, event.TypeActionResult, "runtime", &tid, &aid, event.ActionResultPayload{Kind: string(act.Kind), Summary: summary, RawText: act.RawText, Payload: payload})
	}
	emitActionFailed := func(name, reason string) {
		payload := event.ActionFailedPayload{Kind: string(act.Kind), Name: name, Reason: reason, RawText: act.RawText}
		_, _ = r.emit(ctx, event.TypeActionFailed, "runtime", &tid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeActionFailed, Payload: event.MustMarshalPayload(payload)})
	}
	switch act.Kind {
	case llmreply.KindLLM:
		return r.runLLMForAgentAction(ctx, aid, tid, act)
	case llmreply.KindStatus:
		if act.Status == nil {
			return nil
		}
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RawText: act.RawText, Payload: act.Status})
		if t, ok := r.store.Graph.Get(tid); ok && t.Parent != nil {
			if parentAID, ok := r.store.AgentForTask(*t.Parent); ok && parentAID != 0 {
				pl := event.StatusUpdatedPayload{ChildStatus: map[string]llmreply.Status{fmt.Sprintf("%d", tid): {State: act.Status.Status.State, Summary: strings.TrimSpace(act.Status.Status.Summary)}}}
				r.bus.Deliver(parentAID, event.Event{Type: event.TypeStatusUpdated, Payload: event.MustMarshalPayload(pl)})
			}
		}
		emitActionResult(strings.TrimSpace(act.Status.Status.Summary), act.Status)
		return nil
	case llmreply.KindFinish:
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RawText: act.RawText, Payload: act.Finish})
		reason := ""
		if act.Finish != nil {
			reason = act.Finish.Reason
		}
		t, ok := r.store.Graph.Get(tid)
		if !ok {
			emitActionFailed("finish", fmt.Sprintf("unknown task %d", tid))
			return fmt.Errorf("unknown task %d", tid)
		}
		if t.Status == task.StatusFinished || t.Status == task.StatusAborted {
			return nil
		}
		from := t.Status
		to := task.StatusFinished
		if _, err := r.emit(ctx, event.TypeTaskStatusChanged, "runtime", &tid, &aid, event.TaskStatusChangedPayload{From: string(from), To: string(to)}); err != nil {
			return err
		}
		_, _ = r.emit(ctx, event.TypeAgentExit, fmt.Sprintf("agent:%d", aid), &tid, &aid, event.AgentExitPayload{Reason: reason})
		emitActionResult(reason, act.Finish)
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
	case llmreply.KindTool:
		if act.Tool == nil {
			return nil
		}
		req := *act.Tool
		if req.Name == "" {
			emitActionFailed(req.Name, "missing tool name")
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
			emitActionFailed(req.Name, "unknown tool")
			return nil
		}
		spec := exec.Spec()
		resume := actionRequest{Kind: llmreply.KindTool, RequestID: reqID, Timeout: timeout, Action: llmreply.Action{Kind: llmreply.KindTool, RawText: act.RawText, Tool: &req}}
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
			r.enqueuePermission(permissionRequest{TaskID: tid, AgentID: aid, Reason: reason, Target: permissionTargetUser, ActionRequest: &resume})
			return nil
		}
		if t, ok := r.store.Graph.Get(tid); ok {
			if toolRequiresNetwork(req.Name) && t.Scope.Network == task.NetworkDeny {
				reason := "network denied by scope"
				requested := task.Scope{Paths: t.Scope.Paths, Perms: t.Scope.Perms, Network: task.NetworkAllow}
				_, _ = r.emit(ctx, event.TypePermissionDenied, "runtime", &tid, &aid, event.PermissionDeniedPayload{Reason: reason})
				_, _ = r.emit(ctx, event.TypePermissionRequested, "runtime", &tid, &aid, event.PermissionRequestedPayload{Reason: reason, RequestedScope: requested, Target: "supervisor", RequestID: reqID, Tool: req.Name, Input: req.Input})
				_, _ = r.emit(ctx, event.TypeTaskBlocked, "runtime", &tid, &aid, event.TaskBlockedPayload{Reason: "permission denied"})
				r.enqueuePermission(permissionRequest{TaskID: tid, AgentID: aid, Reason: reason, Scope: requested, Target: permissionTargetSupervisor, ActionRequest: &resume})
				payload := event.ActionFailedPayload{Kind: string(act.Kind), RequestID: reqID, Name: req.Name, Reason: "permission denied", RawText: act.RawText}
				_, _ = r.emit(ctx, event.TypeActionFailed, "runtime", &tid, &aid, payload)
				r.bus.Deliver(aid, event.Event{Type: event.TypeActionFailed, Payload: event.MustMarshalPayload(payload)})
				return nil
			}
		}
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RequestID: reqID, Name: req.Name, Input: req.Input, TimeoutMS: int64(timeout / time.Millisecond), RawText: act.RawText, Payload: act.Tool})
		go r.execAction(context.Background(), tid, aid, resume)
		return nil
	case llmreply.KindSpawn:
		if act.Spawn == nil {
			return nil
		}
		child := task.TaskID(act.Spawn.TaskID)
		if child == 0 {
			return nil
		}
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RawText: act.RawText, Payload: act.Spawn})
		if _, err := r.SpawnAgent(ctx, child); err != nil {
			emitActionFailed("spawn", err.Error())
			return nil
		}
		emitActionResult(fmt.Sprintf("spawn task %d", child), act.Spawn)
		return nil
	case llmreply.KindPatch:
		if act.Patch == nil {
			return nil
		}
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RawText: act.RawText, Payload: act.Patch})
		target := task.TaskID(act.Patch.TaskID)
		if target == 0 {
			emitActionFailed("patch", "invalid target task_id")
			return nil
		}
		b, _ := json.Marshal(act.Patch.Patch)
		var p task.Patch
		if err := json.Unmarshal(b, &p); err != nil {
			_, _ = r.emit(ctx, event.TypePatchRejected, "runtime", &target, &aid, event.PatchRejectedPayload{Patch: act.Patch.Patch, Reason: err.Error()})
			emitActionFailed("patch", err.Error())
			return nil
		}
		if err := r.PatchTask(ctx, target, p); err != nil {
			emitActionFailed("patch", err.Error())
			return nil
		}
		emitActionResult(fmt.Sprintf("patch task %d", target), act.Patch)
		return nil
	case llmreply.KindAddChild:
		if act.AddChild == nil {
			return nil
		}
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RawText: act.RawText, Payload: act.AddChild})
		parent, ok := r.store.Graph.Get(tid)
		if !ok {
			emitActionFailed("add_child", fmt.Sprintf("unknown task %d", tid))
			return nil
		}
		if !parent.Splittable {
			emitActionFailed("add_child", fmt.Sprintf("task %d is not splittable", tid))
			return nil
		}
		deps := make([]task.TaskID, 0, len(act.AddChild.Deps))
		for _, dep := range act.AddChild.Deps {
			deps = append(deps, task.TaskID(dep))
		}
		childSplittable := false
		if act.AddChild.Splittable != nil {
			childSplittable = *act.AddChild.Splittable
		}
		childID, err := r.CreateChildTask(ctx, tid, strings.TrimSpace(act.AddChild.Summary), deps, childSplittable)
		if err != nil {
			emitActionFailed("add_child", err.Error())
			return nil
		}
		patch := task.Patch{}
		if s := strings.TrimSpace(act.AddChild.Acceptance); s != "" {
			patch.Acceptance = &s
		}
		if p := strings.TrimSpace(act.AddChild.Priority); p != "" {
			pr := task.Priority(p)
			patch.Priority = &pr
		}
		if act.AddChild.Scope != nil {
			b, _ := json.Marshal(act.AddChild.Scope)
			var sc task.Scope
			if err := json.Unmarshal(b, &sc); err != nil {
				emitActionFailed("add_child", fmt.Sprintf("invalid add_child.scope: %v", err))
				return nil
			}
			patch.Scope = &sc
		}
		if act.AddChild.Splittable != nil {
			patch.Splittable = act.AddChild.Splittable
		}
		if len(act.AddChild.Notes) > 0 {
			patch.AppendNotes = append(patch.AppendNotes, act.AddChild.Notes...)
		}
		if patch.Acceptance != nil || patch.Priority != nil || patch.Scope != nil || patch.Splittable != nil || len(patch.AppendNotes) > 0 {
			if err := r.PatchTask(ctx, childID, patch); err != nil {
				emitActionFailed("add_child", err.Error())
				return nil
			}
		}
		r.pushTaskSnapshotForTask(childID)
		r.bus.Deliver(aid, event.Event{Type: event.TypeTaskCreated, Payload: event.MustMarshalPayload(event.TaskCreatedPayload{TaskID: uint64(childID)})})
		emitActionResult(fmt.Sprintf("add child task %d", childID), map[string]any{"task_id": childID})
		return nil
	case llmreply.KindSay:
		if act.Say == nil {
			return nil
		}
		_, _ = r.emit(ctx, event.TypeActionRequested, "runtime", &tid, &aid, event.ActionRequestedPayload{Kind: string(act.Kind), RawText: act.RawText, Payload: act.Say})
		msg := strings.TrimSpace(act.Say.Message)
		if msg == "" {
			return nil
		}
		var childTIDs []task.TaskID
		if t, ok := r.store.Graph.Get(tid); ok {
			childTIDs = append(childTIDs, t.Children...)
		}
		if len(childTIDs) == 1 {
			_ = r.SayTask(ctx, childTIDs[0], msg)
			emitActionResult(msg, act.Say)
			return nil
		}
		if act.Say.TargetTaskID != 0 {
			_ = r.SayTask(ctx, task.TaskID(act.Say.TargetTaskID), msg)
			emitActionResult(msg, act.Say)
			return nil
		}
		zap.L().Warn("Ambiguous SAYAction with no target and !=1 children; dropping message", zap.Uint64("task_id", uint64(tid)), zap.Uint64("agent_id", uint64(aid)), zap.Int("num_children", len(childTIDs)))
		emitActionFailed("say", "ambiguous say target")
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
