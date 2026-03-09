package runtimehandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/task"
	"go.uber.org/zap"
)

type finishActionHandler struct{ rt *runtime.Runtime }
type patchActionHandler struct{ rt *runtime.Runtime }
type addChildActionHandler struct{ rt *runtime.Runtime }
type sayActionHandler struct{ rt *runtime.Runtime }
type stopActionHandler struct{ rt *runtime.Runtime }
type killActionHandler struct{ rt *runtime.Runtime }

func NewDefaultInstantHandlers(rt *runtime.Runtime) map[action.ActionKind]protocol.InstantHandler {
	return map[action.ActionKind]protocol.InstantHandler{
		action.KindFinish:   finishActionHandler{rt: rt},
		action.KindPatch:    patchActionHandler{rt: rt},
		action.KindAddChild: addChildActionHandler{rt: rt},
		action.KindSay:      sayActionHandler{rt: rt},
		action.KindStop:     stopActionHandler{rt: rt},
		action.KindKill:     killActionHandler{rt: rt},
	}
}

func (h finishActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	reason := ""
	if inv.Action.Finish != nil {
		reason = inv.Action.Finish.Reason
	}
	t, ok := h.rt.TaskByID(inv.TaskID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "finish", fmt.Sprintf("unknown task %d", inv.TaskID))
		return fmt.Errorf("unknown task %d", inv.TaskID)
	}
	if t.Status == task.StatusFinished || t.Status == task.StatusAborted {
		return nil
	}
	if _, err := h.rt.EmitEvent(ctx, event.TypeTaskStatusChanged, "runtime", &inv.TaskID, &inv.AgentID, event.TaskStatusChangedPayload{
		From: string(t.Status),
		To:   string(task.StatusFinished),
	}); err != nil {
		return err
	}
	h.rt.ClearTaskAgentStatus(inv.TaskID)
	_, _ = h.rt.EmitEvent(ctx, event.TypeAgentExit, fmt.Sprintf("agent:%d", inv.AgentID), &inv.TaskID, &inv.AgentID, event.AgentExitPayload{Reason: reason})
	inv.FinishResult(ctx, reason)
	h.rt.UnregisterAgentMailbox(inv.AgentID)
	h.rt.FinishAgentByID(inv.AgentID)
	return nil
}

func (h patchActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Patch == nil {
		return nil
	}
	inv.EmitRequested(ctx, inv.ActionID, "")
	target := task.TaskID(inv.Action.Patch.TaskID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "patch", "invalid target task_id")
		return nil
	}
	b, _ := json.Marshal(inv.Action.Patch.Patch)
	var p task.Patch
	if err := json.Unmarshal(b, &p); err != nil {
		_, _ = h.rt.EmitEvent(ctx, event.TypePatchRejected, "runtime", &target, &inv.AgentID, event.PatchRejectedPayload{Patch: inv.Action.Patch.Patch, Reason: err.Error()})
		inv.EmitFailed(ctx, inv.ActionID, "patch", err.Error())
		return nil
	}
	if err := h.rt.PatchTask(ctx, target, p); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "patch", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("patch task %d", target))
	return nil
}

func (h addChildActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.AddChild == nil {
		return nil
	}
	inv.EmitRequested(ctx, inv.ActionID, "")
	parent, ok := h.rt.TaskByID(inv.TaskID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "add_child", fmt.Sprintf("unknown task %d", inv.TaskID))
		return nil
	}
	if !parent.Splittable {
		inv.EmitFailed(ctx, inv.ActionID, "add_child", fmt.Sprintf("task %d is not splittable", inv.TaskID))
		return nil
	}
	deps := make([]task.TaskID, 0, len(inv.Action.AddChild.Deps))
	for _, dep := range inv.Action.AddChild.Deps {
		deps = append(deps, task.TaskID(dep))
	}
	childSplittable := false
	if inv.Action.AddChild.Splittable != nil {
		childSplittable = *inv.Action.AddChild.Splittable
	}
	childID, err := h.rt.CreateChildTask(ctx, inv.TaskID, strings.TrimSpace(inv.Action.AddChild.Summary), deps, childSplittable)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "add_child", err.Error())
		return nil
	}
	patch := task.Patch{}
	if s := strings.TrimSpace(inv.Action.AddChild.Acceptance); s != "" {
		patch.Acceptance = &s
	}
	if p := strings.TrimSpace(inv.Action.AddChild.Priority); p != "" {
		pr := task.Priority(p)
		patch.Priority = &pr
	}
	if inv.Action.AddChild.Scope != nil {
		b, _ := json.Marshal(inv.Action.AddChild.Scope)
		var sc task.Scope
		if err := json.Unmarshal(b, &sc); err != nil {
			inv.EmitFailed(ctx, inv.ActionID, "add_child", fmt.Sprintf("invalid add_child.scope: %v", err))
			return nil
		}
		patch.Scope = &sc
	}
	if inv.Action.AddChild.Splittable != nil {
		patch.Splittable = inv.Action.AddChild.Splittable
	}
	if len(inv.Action.AddChild.Notes) > 0 {
		patch.AppendNotes = append(patch.AppendNotes, inv.Action.AddChild.Notes...)
	}
	if patch.Acceptance != nil || patch.Priority != nil || patch.Scope != nil || patch.Splittable != nil || len(patch.AppendNotes) > 0 {
		if err := h.rt.PatchTask(ctx, childID, patch); err != nil {
			inv.EmitFailed(ctx, inv.ActionID, "add_child", err.Error())
			return nil
		}
	}
	h.rt.DeliverAgentEvent(inv.AgentID, event.Event{Type: event.TypeTaskCreated, Payload: event.MustMarshalPayload(event.TaskCreatedPayload{TaskID: uint64(childID)})})
	inv.FinishResult(ctx, fmt.Sprintf("add child task %d", childID))
	return nil
}

func (h sayActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Say == nil {
		return nil
	}
	inv.EmitRequested(ctx, inv.ActionID, "")
	msg := strings.TrimSpace(inv.Action.Say.Message)
	if msg == "" {
		return nil
	}
	var childTIDs []task.TaskID
	if t, ok := h.rt.TaskByID(inv.TaskID); ok {
		childTIDs = append(childTIDs, t.Children...)
	}
	if len(childTIDs) == 1 {
		_ = h.rt.SayTask(ctx, childTIDs[0], msg)
		inv.FinishResult(ctx, msg)
		return nil
	}
	if inv.Action.Say.TargetTaskID != 0 {
		_ = h.rt.SayTask(ctx, task.TaskID(inv.Action.Say.TargetTaskID), msg)
		inv.FinishResult(ctx, msg)
		return nil
	}
	zap.L().Warn("Ambiguous SAYAction with no target and !=1 children; dropping message",
		zap.Uint64("task_id", uint64(inv.TaskID)),
		zap.Uint64("agent_id", uint64(inv.AgentID)),
		zap.Int("num_children", len(childTIDs)),
	)
	inv.EmitFailed(ctx, inv.ActionID, "say", "ambiguous say target")
	return nil
}

func (h stopActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	target := inv.TaskID
	reason := ""
	if inv.Action.Stop != nil {
		reason = strings.TrimSpace(inv.Action.Stop.Reason)
		if inv.Action.Stop.TargetTaskID != 0 {
			target = task.TaskID(inv.Action.Stop.TargetTaskID)
		}
	}
	if err := h.rt.StopTask(ctx, target, reason); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "stop", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("stop task %d", target))
	return nil
}

func (h killActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	target := inv.TaskID
	reason := ""
	if inv.Action.Kill != nil {
		reason = strings.TrimSpace(inv.Action.Kill.Reason)
		if inv.Action.Kill.TargetTaskID != 0 {
			target = task.TaskID(inv.Action.Kill.TargetTaskID)
		}
	}
	if err := h.rt.KillTask(ctx, target, reason); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "kill", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("kill task %d", target))
	return nil
}
