package runtimehandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/task"
	"go.uber.org/zap"
)

type patchActionHandler struct{ rt *runtime.Runtime }
type sayActionHandler struct{ rt *runtime.Runtime }
type stopActionHandler struct{ rt *runtime.Runtime }
type killActionHandler struct{ rt *runtime.Runtime }

var addChildLocalRefs = struct {
	mu     sync.Mutex
	batch  map[agent.AgentID]string
	values map[agent.AgentID]map[string]task.TaskID
}{
	batch:  map[agent.AgentID]string{},
	values: map[agent.AgentID]map[string]task.TaskID{},
}

func NewDefaultInstantHandlers(rt *runtime.Runtime) map[action.ActionKind]protocol.InstantHandler {
	return map[action.ActionKind]protocol.InstantHandler{
		action.KindTask: patchActionHandler{rt: rt},
		action.KindSay:  sayActionHandler{rt: rt},
		action.KindStop: stopActionHandler{rt: rt},
		action.KindKill: killActionHandler{rt: rt},
	}
}

func (h patchActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Task == nil {
		return nil
	}
	inv.EmitRequested(ctx, inv.ActionID, "")
	switch strings.TrimSpace(inv.Action.Task.Method) {
	case "patch":
		return h.handleTaskPatch(ctx, inv)
	case "add_child":
		return h.handleTaskAddChild(ctx, inv)
	case "delete":
		return h.handleTaskDelete(ctx, inv)
	default:
		inv.EmitFailed(ctx, inv.ActionID, "task", "invalid task.method")
		return nil
	}
}

func (h patchActionHandler) handleTaskPatch(ctx context.Context, inv protocol.Invocation) error {
	target := task.TaskID(inv.Action.Task.TaskID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "task", "invalid patch task_id")
		return nil
	}
	p, err := buildTaskPatch(inv.Action.Task)
	if err != nil {
		_, _ = h.rt.EmitEvent(ctx, event.TypePatchRejected, "runtime", &target, &inv.AgentID, event.PatchRejectedPayload{Patch: inv.Action.Task, Reason: err.Error()})
		inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
		return nil
	}
	if err := h.rt.PatchTask(ctx, target, p); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("task patch task %d", target))
	return nil
}

func (h patchActionHandler) handleTaskAddChild(ctx context.Context, inv protocol.Invocation) error {
	parent, ok := h.rt.TaskByID(inv.TaskID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "task", fmt.Sprintf("unknown task %d", inv.TaskID))
		return nil
	}
	if !parent.Splittable {
		inv.EmitFailed(ctx, inv.ActionID, "task", fmt.Sprintf("task %d is not splittable", inv.TaskID))
		return nil
	}
	deps := make([]task.TaskID, 0, len(inv.Action.Task.Deps))
	for _, dep := range inv.Action.Task.Deps {
		deps = append(deps, task.TaskID(dep))
	}
	if len(inv.Action.Task.DepRefs) > 0 {
		resolved, err := resolveTaskDepRefs(inv.AgentID, inv.Action.BatchID, inv.Action.Task.DepRefs)
		if err != nil {
			inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
			return nil
		}
		deps = append(deps, resolved...)
	}
	childSplittable := false
	if inv.Action.Task.Splittable != nil {
		childSplittable = *inv.Action.Task.Splittable
	}
	childID, err := h.rt.CreateChildTask(ctx, inv.TaskID, strings.TrimSpace(inv.Action.Task.Summary), deps, childSplittable)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
		return nil
	}
	p, err := buildTaskPatch(inv.Action.Task)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
		return nil
	}
	if p.Acceptance != nil || p.Priority != nil || p.Scope != nil || p.Splittable != nil || len(p.AppendNotes) > 0 {
		if err := h.rt.PatchTask(ctx, childID, p); err != nil {
			inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
			return nil
		}
	}
	if ref := strings.TrimSpace(inv.Action.Task.Ref); ref != "" {
		rememberTaskRef(inv.AgentID, inv.Action.BatchID, ref, childID)
	}
	h.rt.DeliverAgentEvent(inv.AgentID, event.Event{Type: event.TypeTaskCreated, Payload: event.MustMarshalPayload(event.TaskCreatedPayload{TaskID: uint64(childID)})})
	inv.FinishResult(ctx, fmt.Sprintf("task add_child %d", childID))
	return nil
}

func (h patchActionHandler) handleTaskDelete(ctx context.Context, inv protocol.Invocation) error {
	target := task.TaskID(inv.Action.Task.TaskID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "task", "invalid delete task_id")
		return nil
	}
	if err := h.rt.DeleteTask(ctx, target); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "task", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("task delete %d", target))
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

func resolveTaskDepRefs(aid agent.AgentID, batchID string, refs []string) ([]task.TaskID, error) {
	addChildLocalRefs.mu.Lock()
	defer addChildLocalRefs.mu.Unlock()
	ensureAddChildBatchLocked(aid, batchID)
	current := addChildLocalRefs.values[aid]
	resolved := make([]task.TaskID, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		tid, ok := current[ref]
		if !ok {
			return nil, fmt.Errorf("unknown task dep_ref %q in current reply", ref)
		}
		resolved = append(resolved, tid)
	}
	return resolved, nil
}

func rememberTaskRef(aid agent.AgentID, batchID, ref string, tid task.TaskID) {
	addChildLocalRefs.mu.Lock()
	defer addChildLocalRefs.mu.Unlock()
	ensureAddChildBatchLocked(aid, batchID)
	if addChildLocalRefs.values[aid] == nil {
		addChildLocalRefs.values[aid] = map[string]task.TaskID{}
	}
	addChildLocalRefs.values[aid][ref] = tid
}

func ensureAddChildBatchLocked(aid agent.AgentID, batchID string) {
	if strings.TrimSpace(batchID) == "" {
		delete(addChildLocalRefs.batch, aid)
		delete(addChildLocalRefs.values, aid)
		return
	}
	if addChildLocalRefs.batch[aid] == batchID {
		return
	}
	addChildLocalRefs.batch[aid] = batchID
	addChildLocalRefs.values[aid] = map[string]task.TaskID{}
}

func buildTaskPatch(payload *action.TaskPayload) (task.Patch, error) {
	patch := task.Patch{}
	if payload == nil {
		return patch, nil
	}
	if s := strings.TrimSpace(payload.Acceptance); s != "" {
		patch.Acceptance = &s
	}
	if p := strings.TrimSpace(payload.Priority); p != "" {
		pr := task.Priority(p)
		patch.Priority = &pr
	}
	if s := strings.TrimSpace(payload.Summary); s != "" && strings.TrimSpace(payload.Method) == "patch" {
		patch.Summary = &s
	}
	if len(payload.Deps) > 0 && strings.TrimSpace(payload.Method) == "patch" {
		deps := make([]task.TaskID, 0, len(payload.Deps))
		for _, dep := range payload.Deps {
			deps = append(deps, task.TaskID(dep))
		}
		patch.Deps = &deps
	}
	if payload.Scope != nil {
		b, _ := json.Marshal(payload.Scope)
		var sc task.Scope
		if err := json.Unmarshal(b, &sc); err != nil {
			return task.Patch{}, fmt.Errorf("invalid task.scope: %v", err)
		}
		patch.Scope = &sc
	}
	if payload.Splittable != nil {
		patch.Splittable = payload.Splittable
	}
	if len(payload.Notes) > 0 {
		patch.AppendNotes = append(patch.AppendNotes, payload.Notes...)
	}
	return patch, nil
}
