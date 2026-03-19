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
)

type patchActionHandler struct{ rt *runtime.Runtime }
type sayActionHandler struct{ rt *runtime.Runtime }
type stopActionHandler struct{ rt *runtime.Runtime }
type killActionHandler struct{ rt *runtime.Runtime }
type durableUpdateActionHandler struct{}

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
		action.KindTask:    patchActionHandler{rt: rt},
		action.KindSay:     sayActionHandler{rt: rt},
		action.KindStop:    stopActionHandler{rt: rt},
		action.KindKill:    killActionHandler{rt: rt},
		action.KindDurable: durableUpdateActionHandler{},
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
	inv.EmitResult(ctx, inv.ActionID, "task", fmt.Sprintf("task add_child %d", childID), map[string]any{"task_id": uint64(childID)})
	inv.EmitEnd(ctx, inv.ActionID, string(inv.Action.Kind), "ok", true)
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
	parent, ok := h.rt.TaskByID(inv.TaskID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "say", fmt.Sprintf("unknown task %d", inv.TaskID))
		return nil
	}
	target := task.TaskID(inv.Action.Say.TargetTaskID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "say", "target_task_id is required")
		return nil
	}
	isChild := false
	for _, child := range parent.Children {
		if child == target {
			isChild = true
			break
		}
	}
	if !isChild {
		inv.EmitFailed(ctx, inv.ActionID, "say", fmt.Sprintf("task %d is not a direct child of task %d", target, inv.TaskID))
		return nil
	}
	_ = h.rt.SayTask(ctx, target, msg)
	inv.FinishResult(ctx, msg)
	return nil
}

func (h stopActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	reason := ""
	if inv.Action.Stop == nil {
		return nil
	}
	reason = strings.TrimSpace(inv.Action.Stop.Reason)
	target, ok := requireDirectChildTask(h.rt, inv.TaskID, task.TaskID(inv.Action.Stop.TargetTaskID))
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "stop", directChildControlError(h.rt, inv.TaskID, task.TaskID(inv.Action.Stop.TargetTaskID), "target_task_id is required"))
		return nil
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
	reason := ""
	if inv.Action.Kill == nil {
		return nil
	}
	reason = strings.TrimSpace(inv.Action.Kill.Reason)
	target, ok := requireDirectChildTask(h.rt, inv.TaskID, task.TaskID(inv.Action.Kill.TargetTaskID))
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "kill", directChildControlError(h.rt, inv.TaskID, task.TaskID(inv.Action.Kill.TargetTaskID), "target_task_id is required"))
		return nil
	}
	if err := h.rt.KillTask(ctx, target, reason); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "kill", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("kill task %d", target))
	return nil
}

func requireDirectChildTask(rt *runtime.Runtime, parentID, target task.TaskID) (task.TaskID, bool) {
	if target == 0 {
		return 0, false
	}
	parent, ok := rt.TaskByID(parentID)
	if !ok {
		return 0, false
	}
	for _, child := range parent.Children {
		if child == target {
			return target, true
		}
	}
	return target, false
}

func directChildControlError(rt *runtime.Runtime, parentID, target task.TaskID, zeroMessage string) string {
	if target == 0 {
		return zeroMessage
	}
	if _, ok := rt.TaskByID(parentID); !ok {
		return fmt.Sprintf("unknown task %d", parentID)
	}
	return fmt.Sprintf("task %d is not a direct child of task %d", target, parentID)
}

func (durableUpdateActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Durable == nil {
		return nil
	}
	inv.EmitRequested(ctx, inv.ActionID, "")
	payload, err := normalizeDurablePayload(inv.ActionID, *inv.Action.Durable)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "durable", err.Error())
		return nil
	}
	output, err := durableOutputMap(payload)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "durable", err.Error())
		return nil
	}
	inv.EmitResult(ctx, inv.ActionID, "durable", summarizeDurable(payload), output)
	inv.EmitEnd(ctx, inv.ActionID, string(inv.Action.Kind), "ok", true)
	return nil
}

func normalizeDurablePayload(actionID uint64, payload action.DurablePayload) (action.DurablePayload, error) {
	payload.Method = action.DurableMethod(strings.TrimSpace(string(payload.Method)))
	payload.Objective = strings.TrimSpace(payload.Objective)
	payload.AssumptionID = strings.TrimSpace(payload.AssumptionID)
	payload.DecisionID = strings.TrimSpace(payload.DecisionID)
	payload.ThreadID = strings.TrimSpace(payload.ThreadID)
	payload.Text = strings.TrimSpace(payload.Text)
	payload.Basis = strings.TrimSpace(payload.Basis)
	payload.Reason = strings.TrimSpace(payload.Reason)
	payload.Resolution = strings.TrimSpace(payload.Resolution)
	switch payload.Method {
	case action.DurableMethodSetObjective:
		if payload.Objective == "" {
			return action.DurablePayload{}, fmt.Errorf("set_objective requires objective")
		}
	case action.DurableMethodAddAssumption:
		if payload.Text == "" {
			return action.DurablePayload{}, fmt.Errorf("add_assumption requires text")
		}
		payload.AssumptionID = fmt.Sprintf("ASM-%d", actionID)
	case action.DurableMethodValidateAssumption:
		if payload.AssumptionID == "" {
			return action.DurablePayload{}, fmt.Errorf("validate_assumption requires assumption_id")
		}
	case action.DurableMethodInvalidateAssumption:
		if payload.AssumptionID == "" || payload.Reason == "" {
			return action.DurablePayload{}, fmt.Errorf("invalidate_assumption requires assumption_id and reason")
		}
	case action.DurableMethodAcceptDecision:
		if payload.Text == "" || payload.Basis == "" {
			return action.DurablePayload{}, fmt.Errorf("accept_decision requires text and basis")
		}
		payload.DecisionID = fmt.Sprintf("DEC-%d", actionID)
	case action.DurableMethodRejectDecision:
		if payload.Text == "" || payload.Reason == "" {
			return action.DurablePayload{}, fmt.Errorf("reject_decision requires text and reason")
		}
		payload.DecisionID = fmt.Sprintf("DEC-%d", actionID)
	case action.DurableMethodRetractDecision:
		if payload.DecisionID == "" || payload.Reason == "" {
			return action.DurablePayload{}, fmt.Errorf("retract_decision requires decision_id and reason")
		}
	case action.DurableMethodAddThread:
		if payload.Text == "" {
			return action.DurablePayload{}, fmt.Errorf("add_thread requires text")
		}
		payload.ThreadID = fmt.Sprintf("THR-%d", actionID)
	case action.DurableMethodResolveThread:
		if payload.ThreadID == "" || payload.Resolution == "" {
			return action.DurablePayload{}, fmt.Errorf("resolve_thread requires thread_id and resolution")
		}
	case action.DurableMethodDropThread:
		if payload.ThreadID == "" || payload.Reason == "" {
			return action.DurablePayload{}, fmt.Errorf("drop_thread requires thread_id and reason")
		}
	default:
		return action.DurablePayload{}, fmt.Errorf("unsupported durable method %q", payload.Method)
	}
	return payload, nil
}

func durableOutputMap(payload action.DurablePayload) (map[string]any, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func summarizeDurable(payload action.DurablePayload) string {
	switch payload.Method {
	case action.DurableMethodSetObjective:
		return "durable: objective updated"
	case action.DurableMethodAddAssumption:
		return fmt.Sprintf("durable: added assumption %s", payload.AssumptionID)
	case action.DurableMethodValidateAssumption:
		return fmt.Sprintf("durable: validated assumption %s", payload.AssumptionID)
	case action.DurableMethodInvalidateAssumption:
		return fmt.Sprintf("durable: invalidated assumption %s", payload.AssumptionID)
	case action.DurableMethodAcceptDecision:
		return fmt.Sprintf("durable: accepted decision %s", payload.DecisionID)
	case action.DurableMethodRejectDecision:
		return fmt.Sprintf("durable: rejected decision %s", payload.DecisionID)
	case action.DurableMethodRetractDecision:
		return fmt.Sprintf("durable: retracted decision %s", payload.DecisionID)
	case action.DurableMethodAddThread:
		return fmt.Sprintf("durable: added thread %s", payload.ThreadID)
	case action.DurableMethodResolveThread:
		return fmt.Sprintf("durable: resolved thread %s", payload.ThreadID)
	case action.DurableMethodDropThread:
		return fmt.Sprintf("durable: dropped thread %s", payload.ThreadID)
	default:
		return "durable"
	}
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
