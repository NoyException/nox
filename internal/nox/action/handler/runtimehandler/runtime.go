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
	"github.com/nox/internal/nox/session"
)

type patchActionHandler struct{ rt *runtime.Runtime }
type sayActionHandler struct{ rt *runtime.Runtime }
type stopActionHandler struct{ rt *runtime.Runtime }
type interruptActionHandler struct{ rt *runtime.Runtime }
type durableUpdateActionHandler struct{}

var addChildLocalRefs = struct {
	mu     sync.Mutex
	batch  map[agent.AgentID]string
	values map[agent.AgentID]map[string]session.ID
}{
	batch:  map[agent.AgentID]string{},
	values: map[agent.AgentID]map[string]session.ID{},
}

func NewDefaultInstantHandlers(rt *runtime.Runtime) map[action.ActionKind]protocol.InstantHandler {
	return map[action.ActionKind]protocol.InstantHandler{
		action.KindSession:   patchActionHandler{rt: rt},
		action.KindSay:       sayActionHandler{rt: rt},
		action.KindStop:      stopActionHandler{rt: rt},
		action.KindInterrupt: interruptActionHandler{rt: rt},
		action.KindDurable:   durableUpdateActionHandler{},
	}
}

func (h patchActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Session == nil {
		return nil
	}
	inv.EmitRequested(ctx, inv.ActionID, "")
	switch strings.TrimSpace(inv.Action.Session.Method) {
	case "add_child":
		return h.handleSessionAddChild(ctx, inv)
	case "delete":
		return h.handleSessionDelete(ctx, inv)
	default:
		inv.EmitFailed(ctx, inv.ActionID, "session", "invalid session.method")
		return nil
	}
}

func (h patchActionHandler) handleSessionPatch(ctx context.Context, inv protocol.Invocation) error {
	target := session.ID(inv.Action.Session.SessionID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "session", "invalid patch session_id")
		return nil
	}
	p, err := buildSessionPatch(inv.Action.Session)
	if err != nil {
		_, _ = h.rt.EmitEvent(ctx, event.TypePatchRejected, "runtime", &target, &inv.AgentID, event.PatchRejectedPayload{Patch: inv.Action.Session, Reason: err.Error()})
		inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
		return nil
	}
	if err := h.rt.PatchSessionWithoutUserInput(ctx, target, p); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("session updated %d", target))
	return nil
}

func (h patchActionHandler) handleSessionAddChild(ctx context.Context, inv protocol.Invocation) error {
	parent, ok := h.rt.SessionByID(inv.SessionID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "session", fmt.Sprintf("unknown session %d", inv.SessionID))
		return nil
	}
	if !parent.Splittable {
		inv.EmitFailed(ctx, inv.ActionID, "session", fmt.Sprintf("session %d is not splittable", inv.SessionID))
		return nil
	}
	deps := make([]session.ID, 0, len(inv.Action.Session.Deps))
	for _, dep := range inv.Action.Session.Deps {
		deps = append(deps, session.ID(dep))
	}
	if len(inv.Action.Session.DepRefs) > 0 {
		resolved, err := resolveSessionDepRefs(inv.AgentID, inv.Action.BatchID, inv.Action.Session.DepRefs)
		if err != nil {
			inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
			return nil
		}
		deps = append(deps, resolved...)
	}
	childSplittable := false
	if inv.Action.Session.Splittable != nil {
		childSplittable = *inv.Action.Session.Splittable
	}
	childID, err := h.rt.CreateChildSession(ctx, inv.SessionID, strings.TrimSpace(inv.Action.Session.Summary), deps, childSplittable)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
		return nil
	}
	p, err := buildSessionPatch(inv.Action.Session)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
		return nil
	}
	if p.Acceptance != nil || p.Priority != nil || p.Scope != nil || p.Splittable != nil || len(p.AppendNotes) > 0 {
		if err := h.rt.PatchSessionWithoutUserInput(ctx, childID, p); err != nil {
			inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
			return nil
		}
	}
	if ref := strings.TrimSpace(inv.Action.Session.Ref); ref != "" {
		rememberSessionRef(inv.AgentID, inv.Action.BatchID, ref, childID)
	}
	h.rt.DeliverAgentEvent(inv.AgentID, event.Event{Type: event.TypeSessionCreated, Payload: event.MustMarshalPayload(event.SessionCreatedPayload{SessionID: uint64(childID)})})
	inv.EmitResult(ctx, inv.ActionID, "session", fmt.Sprintf("session add_child %d", childID), map[string]any{"session_id": uint64(childID)})
	inv.EmitEnd(ctx, inv.ActionID, string(inv.Action.Kind), "ok", true)
	return nil
}

func (h patchActionHandler) handleSessionDelete(ctx context.Context, inv protocol.Invocation) error {
	target := session.ID(inv.Action.Session.SessionID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "session", "invalid delete session_id")
		return nil
	}
	if err := h.rt.DeleteSession(ctx, target); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "session", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("session delete %d", target))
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
	parent, ok := h.rt.SessionByID(inv.SessionID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "say", fmt.Sprintf("unknown session %d", inv.SessionID))
		return nil
	}
	target := session.ID(inv.Action.Say.TargetSessionID)
	if target == 0 {
		inv.EmitFailed(ctx, inv.ActionID, "say", "target_session_id is required")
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
		inv.EmitFailed(ctx, inv.ActionID, "say", fmt.Sprintf("session %d is not a direct child of session %d", target, inv.SessionID))
		return nil
	}
	_ = h.rt.SaySessionWithoutUserInput(ctx, target, msg)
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
	target, ok := requireDirectChildSession(h.rt, inv.SessionID, session.ID(inv.Action.Stop.TargetSessionID))
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "stop", directChildControlError(h.rt, inv.SessionID, session.ID(inv.Action.Stop.TargetSessionID), "target_session_id is required"))
		return nil
	}
	if err := h.rt.StopSessionWithoutUserInput(ctx, target, reason); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "stop", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("stop session %d", target))
	return nil
}

func (h interruptActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	reason := ""
	if inv.Action.Interrupt == nil {
		return nil
	}
	reason = strings.TrimSpace(inv.Action.Interrupt.Reason)
	target, ok := requireDirectChildSession(h.rt, inv.SessionID, session.ID(inv.Action.Interrupt.TargetSessionID))
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "interrupt", directChildControlError(h.rt, inv.SessionID, session.ID(inv.Action.Interrupt.TargetSessionID), "target_session_id is required"))
		return nil
	}
	if err := h.rt.InterruptSessionWithoutUserInput(ctx, target, reason); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "interrupt", err.Error())
		return nil
	}
	inv.FinishResult(ctx, fmt.Sprintf("interrupt session %d", target))
	return nil
}

func requireDirectChildSession(rt *runtime.Runtime, parentID, target session.ID) (session.ID, bool) {
	if target == 0 {
		return 0, false
	}
	parent, ok := rt.SessionByID(parentID)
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

func directChildControlError(rt *runtime.Runtime, parentID, target session.ID, zeroMessage string) string {
	if target == 0 {
		return zeroMessage
	}
	if _, ok := rt.SessionByID(parentID); !ok {
		return fmt.Sprintf("unknown session %d", parentID)
	}
	return fmt.Sprintf("session %d is not a direct child of session %d", target, parentID)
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
	payload.SpokenLanguage = strings.TrimSpace(payload.SpokenLanguage)
	payload.Objective = strings.TrimSpace(payload.Objective)
	payload.AssumptionID = strings.TrimSpace(payload.AssumptionID)
	payload.DecisionID = strings.TrimSpace(payload.DecisionID)
	payload.ThreadID = strings.TrimSpace(payload.ThreadID)
	payload.Text = strings.TrimSpace(payload.Text)
	payload.Basis = strings.TrimSpace(payload.Basis)
	payload.Reason = strings.TrimSpace(payload.Reason)
	payload.Resolution = strings.TrimSpace(payload.Resolution)
	switch payload.Method {
	case action.DurableMethodSetSpokenLanguage:
		if payload.SpokenLanguage == "" {
			return action.DurablePayload{}, fmt.Errorf("set_spoken_language requires spoken_language")
		}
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
	case action.DurableMethodSetSpokenLanguage:
		return fmt.Sprintf("durable: spoken language set to %s", payload.SpokenLanguage)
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

func resolveSessionDepRefs(aid agent.AgentID, batchID string, refs []string) ([]session.ID, error) {
	addChildLocalRefs.mu.Lock()
	defer addChildLocalRefs.mu.Unlock()
	ensureAddChildBatchLocked(aid, batchID)
	current := addChildLocalRefs.values[aid]
	resolved := make([]session.ID, 0, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		sid, ok := current[ref]
		if !ok {
			return nil, fmt.Errorf("unknown session dep_ref %q in current reply", ref)
		}
		resolved = append(resolved, sid)
	}
	return resolved, nil
}

func rememberSessionRef(aid agent.AgentID, batchID, ref string, sid session.ID) {
	addChildLocalRefs.mu.Lock()
	defer addChildLocalRefs.mu.Unlock()
	ensureAddChildBatchLocked(aid, batchID)
	if addChildLocalRefs.values[aid] == nil {
		addChildLocalRefs.values[aid] = map[string]session.ID{}
	}
	addChildLocalRefs.values[aid][ref] = sid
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
	addChildLocalRefs.values[aid] = map[string]session.ID{}
}

func buildSessionPatch(payload *action.SessionPayload) (session.Patch, error) {
	patch := session.Patch{}
	if payload == nil {
		return patch, nil
	}
	if s := strings.TrimSpace(payload.Acceptance); s != "" {
		patch.Acceptance = &s
	}
	if p := strings.TrimSpace(payload.Priority); p != "" {
		pr := session.Priority(p)
		patch.Priority = &pr
	}
	if s := strings.TrimSpace(payload.Summary); s != "" {
		patch.Summary = &s
	}
	if len(payload.Deps) > 0 {
		deps := make([]session.ID, 0, len(payload.Deps))
		for _, dep := range payload.Deps {
			deps = append(deps, session.ID(dep))
		}
		patch.Deps = &deps
	}
	if payload.Scope != nil {
		b, _ := json.Marshal(payload.Scope)
		var sc session.Scope
		if err := json.Unmarshal(b, &sc); err != nil {
			return session.Patch{}, fmt.Errorf("invalid session.scope: %v", err)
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
