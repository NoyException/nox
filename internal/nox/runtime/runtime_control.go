package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) SaySession(ctx context.Context, sid session.ID, message string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.saySession(ctx, sid, message, true)
}

func (r *Runtime) SaySessionWithoutUserInput(ctx context.Context, sid session.ID, message string) error {
	return r.saySession(ctx, sid, message, false)
}

func (r *Runtime) saySession(ctx context.Context, sid session.ID, message string, recordUserInput bool) error {
	return r.saySessionParts(ctx, sid, []content.Part{content.TextPart(message)}, recordUserInput)
}

func (r *Runtime) SaySessionParts(ctx context.Context, sid session.ID, parts []content.Part) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.saySessionParts(ctx, sid, parts, true)
}

func (r *Runtime) SaySessionPartsWithoutUserInput(ctx context.Context, sid session.ID, parts []content.Part) error {
	return r.saySessionParts(ctx, sid, parts, false)
}

func (r *Runtime) saySessionParts(ctx context.Context, sid session.ID, parts []content.Part, recordUserInput bool) error {
	if !content.HasUsableParts(parts) {
		return fmt.Errorf("say message is empty")
	}
	pl := event.SayRequestedPayload{
		TargetSessionID: uint64(sid),
		MessageID:       nextSayMessageID(sid),
		Parts:           content.CloneParts(parts),
	}

	aid, err := r.ensureLiveAgentForSession(ctx, sid)
	if err != nil {
		return err
	}
	if t, ok := r.store.Graph.Get(sid); ok && t != nil && t.Status == session.StatusAborted {
		if _, err := r.emit(ctx, event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{
			From: string(session.StatusAborted),
			To:   string(session.StatusRunning),
		}); err != nil {
			return err
		}
		if err := r.PersistSessionState(sid); err != nil {
			return err
		}
	}
	deliverCtx := ctx
	if recordUserInput {
		deliverCtx = context.Background()
	}
	r.trackPendingSay(sid, pl)
	if err := r.emitAndDeliver(deliverCtx, aid, event.TypeSayRequested, "runtime", sid, pl); err != nil {
		r.untrackPendingSay(sid, pl.MessageID)
		return err
	}
	if recordUserInput {
		r.waitForPendingSaySnapshot(sid, pl.MessageID, content.PartsSummary(parts))
		if err := r.markSessionUserInputAccepted(context.Background(), sid, "say"); err != nil {
			return err
		}
		return r.PersistSessionState(sid)
	}
	return nil
}

func (r *Runtime) ContinueSession(ctx context.Context, sid session.ID) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.continueSession(ctx, sid, true)
}

func (r *Runtime) ContinueSessionWithoutUserInput(ctx context.Context, sid session.ID) error {
	return r.continueSession(ctx, sid, false)
}

func (r *Runtime) continueSession(ctx context.Context, sid session.ID, recordUserInput bool) error {
	pl := event.ContinueRequestedPayload{TargetSessionID: uint64(sid)}
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	if s, ok := r.store.Graph.Get(sid); !ok {
		return fmt.Errorf("session %d not found", sid)
	} else if s == nil || s.Status != session.StatusAborted {
		return nil
	}

	aid, err := r.ensureLiveAgentForSession(ctx, sid)
	if err != nil {
		return err
	}
	if s, ok := r.store.Graph.Get(sid); ok && s != nil && s.Status == session.StatusAborted {
		if _, err := r.emit(ctx, event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{
			From: string(session.StatusAborted),
			To:   string(session.StatusRunning),
		}); err != nil {
			return err
		}
		if err := r.PersistSessionState(sid); err != nil {
			return err
		}
	}
	if err := r.emitAndDeliver(ctx, aid, event.TypeContinueRequested, "runtime", sid, pl); err != nil {
		return err
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(context.Background(), sid, "continue"); err != nil {
			return err
		}
		return r.PersistSessionState(sid)
	}
	return nil
}

func (r *Runtime) waitForPendingSaySnapshot(sid session.ID, messageID string, summary string) {
	messageID = strings.TrimSpace(messageID)
	summary = strings.TrimSpace(summary)
	if r == nil || sid == 0 || (messageID == "" && summary == "") {
		return
	}
	deadline := time.Now().Add(50 * time.Millisecond)
	for {
		r.mu.Lock()
		aid, ok := r.store.AgentForSession(sid)
		agentObj, hasAgent := r.agentObjs[aid]
		r.mu.Unlock()
		if ok && hasAgent {
			if a, ok := agentObj.(*agent.Agent); ok {
				if runtimeLocalContextHasPendingUserMessage(a.LocalContextSnapshot(), messageID, summary) {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func runtimeLocalContextHasPendingUserMessage(local agent.LocalContext, messageID string, summary string) bool {
	messageID = strings.TrimSpace(messageID)
	summary = strings.TrimSpace(summary)
	if messageID == "" && summary == "" {
		return false
	}
	for _, bundle := range local.TurnBundles {
		for _, msg := range bundle.UserMessages {
			if msg.Delivered {
				continue
			}
			if messageID != "" && strings.TrimSpace(msg.MessageID) == messageID {
				return true
			}
			if messageID == "" && summary != "" && strings.TrimSpace(msg.Summary()) == summary {
				return true
			}
		}
	}
	return false
}

func (r *Runtime) EmitSayDelivered(sid session.ID, message string) error {
	if r == nil {
		return nil
	}
	pl := r.resolvePendingSayForEmit(sid, message)
	var aid agent.AgentID
	r.mu.Lock()
	if r.store != nil {
		aid, _ = r.store.AgentForSession(sid)
	}
	r.mu.Unlock()
	_, err := r.emit(context.Background(), event.TypeSayDelivered, "runtime", &sid, &aid, pl)
	return err
}

func (r *Runtime) EmitSayDiscarded(sid session.ID, message string, reason string) error {
	if r == nil {
		return nil
	}
	resolved := r.resolvePendingSayForEmit(sid, message)
	pl := event.SayDiscardedPayload{
		TargetSessionID: resolved.TargetSessionID,
		MessageID:       resolved.MessageID,
		Parts:           content.CloneParts(resolved.Parts),
		Reason:          reason,
	}
	var aid agent.AgentID
	r.mu.Lock()
	if r.store != nil {
		aid, _ = r.store.AgentForSession(sid)
	}
	r.mu.Unlock()
	_, err := r.emit(context.Background(), event.TypeSayDiscarded, "runtime", &sid, &aid, pl)
	return err
}

func nextSayMessageID(sid session.ID) string {
	return fmt.Sprintf("say:%d:%d", sid, time.Now().UnixNano())
}

func (r *Runtime) trackPendingSay(sid session.ID, payload event.SayRequestedPayload) {
	if r == nil || sid == 0 {
		return
	}
	payload.MessageID = strings.TrimSpace(payload.MessageID)
	payload.Parts = content.CloneParts(payload.Parts)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pendingSays == nil {
		r.pendingSays = map[session.ID][]event.SayRequestedPayload{}
	}
	r.pendingSays[sid] = append(r.pendingSays[sid], payload)
}

func (r *Runtime) untrackPendingSay(sid session.ID, messageID string) {
	if r == nil || sid == 0 || strings.TrimSpace(messageID) == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	items := r.pendingSays[sid]
	for i, item := range items {
		if strings.TrimSpace(item.MessageID) != strings.TrimSpace(messageID) {
			continue
		}
		items = append(items[:i], items[i+1:]...)
		if len(items) == 0 {
			delete(r.pendingSays, sid)
		} else {
			r.pendingSays[sid] = items
		}
		return
	}
}

func (r *Runtime) resolvePendingSayForEmit(sid session.ID, message string) event.SayRequestedPayload {
	fallback := event.SayRequestedPayload{
		TargetSessionID: uint64(sid),
		Parts:           []content.Part{content.TextPart(message)},
	}
	if r == nil || sid == 0 {
		return fallback
	}
	want := strings.TrimSpace(message)
	r.mu.Lock()
	defer r.mu.Unlock()
	items := r.pendingSays[sid]
	for i, item := range items {
		if want != "" && strings.TrimSpace(content.PartsSummary(item.Parts)) != want {
			continue
		}
		items = append(items[:i], items[i+1:]...)
		if len(items) == 0 {
			delete(r.pendingSays, sid)
		} else {
			r.pendingSays[sid] = items
		}
		item.Parts = content.CloneParts(item.Parts)
		return item
	}
	return fallback
}

func (r *Runtime) EmitContinueDelivered(sid session.ID) error {
	if r == nil {
		return nil
	}
	pl := event.ContinueRequestedPayload{TargetSessionID: uint64(sid)}
	var aid agent.AgentID
	r.mu.Lock()
	if r.store != nil {
		aid, _ = r.store.AgentForSession(sid)
	}
	r.mu.Unlock()
	_, err := r.emit(context.Background(), event.TypeContinueDelivered, "runtime", &sid, &aid, pl)
	return err
}

func (r *Runtime) StopSession(ctx context.Context, sid session.ID, reason string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.stopSession(ctx, sid, reason, true)
}

func (r *Runtime) StopSessionWithoutUserInput(ctx context.Context, sid session.ID, reason string) error {
	return r.stopSession(ctx, sid, reason, false)
}

func (r *Runtime) stopSession(ctx context.Context, sid session.ID, reason string, recordUserInput bool) error {
	_, _ = r.emit(ctx, event.TypeStopRequested, "runtime", &sid, nil, event.StopRequestedPayload{Reason: reason})

	var aid agent.AgentID
	immediateApplied := false
	if boundAID, ok := r.store.AgentForSession(sid); ok {
		aid = boundAID
	}

	r.mu.Lock()
	if r.stopReasons == nil {
		r.stopReasons = map[session.ID]string{}
	}
	r.stopReasons[sid] = reason
	r.mu.Unlock()

	cancelReason := controlRejectReason("session stopped", reason)
	r.cancelPendingApprovalsForSession(ctx, sid, aid, cancelReason)

	current, ok := r.sessionStatus(sid)
	if !ok {
		return fmt.Errorf("session %d not found", sid)
	}
	switch current {
	case session.StatusFinished:
		r.mu.Lock()
		delete(r.stopReasons, sid)
		r.mu.Unlock()
		return nil
	case session.StatusPending, session.StatusAborted:
		immediateApplied = true
		if err := r.transitionSessionStatus(ctx, sid, aid, session.StatusAborted); err != nil {
			return err
		}
	default:
		if err := r.transitionSessionStatus(ctx, sid, aid, session.StatusStopping); err != nil {
			return err
		}
	}

	if aid != 0 {
		r.bus.Deliver(aid, event.Event{Type: event.TypeStopRequested, Payload: event.MustMarshalPayload(event.StopRequestedPayload{Reason: reason})})
	}
	if immediateApplied {
		r.mu.Lock()
		delete(r.stopReasons, sid)
		r.mu.Unlock()
		if _, err := r.emit(ctx, event.TypeStopApplied, "runtime", &sid, &aid, event.StopRequestedPayload{Reason: reason}); err != nil {
			return err
		}
	} else {
		if err := r.finalizeSessionControlState(ctx, sid, aid); err != nil {
			return err
		}
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "stop"); err != nil {
			return err
		}
	}
	return r.PersistSessionState(sid)
}

func (r *Runtime) InterruptSession(ctx context.Context, sid session.ID, reason string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.interruptSession(ctx, sid, reason, true)
}

func (r *Runtime) InterruptSessionWithoutUserInput(ctx context.Context, sid session.ID, reason string) error {
	return r.interruptSession(ctx, sid, reason, false)
}

func (r *Runtime) interruptSession(ctx context.Context, sid session.ID, reason string, recordUserInput bool) error {
	payload := event.InterruptRequestedPayload{Reason: reason}
	_, _ = r.emit(ctx, event.TypeInterruptRequested, "runtime", &sid, nil, payload)

	var aid agent.AgentID
	immediateApplied := false
	if boundAID, ok := r.store.AgentForSession(sid); ok {
		aid = boundAID
	}

	r.mu.Lock()
	if r.interruptReasons == nil {
		r.interruptReasons = map[session.ID]string{}
	}
	r.interruptReasons[sid] = reason
	r.mu.Unlock()

	cancelReason := controlRejectReason("session interrupted", reason)
	r.cancelPendingApprovalsForSession(ctx, sid, aid, cancelReason)
	r.cancelSessionLLMRequests(sid)

	current, ok := r.sessionStatus(sid)
	if !ok {
		return fmt.Errorf("session %d not found", sid)
	}
	switch current {
	case session.StatusFinished:
		r.mu.Lock()
		delete(r.interruptReasons, sid)
		r.mu.Unlock()
		return nil
	case session.StatusPending, session.StatusAborted:
		immediateApplied = true
		if err := r.transitionSessionStatus(ctx, sid, aid, session.StatusAborted); err != nil {
			return err
		}
	default:
		if err := r.transitionSessionStatus(ctx, sid, aid, session.StatusInterrupting); err != nil {
			return err
		}
	}

	if aid != 0 {
		r.bus.Deliver(aid, event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(payload)})
	}
	if immediateApplied {
		r.mu.Lock()
		delete(r.interruptReasons, sid)
		r.mu.Unlock()
		if _, err := r.emit(ctx, event.TypeInterruptApplied, "runtime", &sid, &aid, payload); err != nil {
			return err
		}
		if aid != 0 {
			r.bus.Deliver(aid, event.Event{Type: event.TypeInterruptApplied, Payload: event.MustMarshalPayload(payload)})
		}
	} else {
		if err := r.finalizeSessionControlState(ctx, sid, aid); err != nil {
			return err
		}
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "interrupt"); err != nil {
			return err
		}
	}
	return r.PersistSessionState(sid)
}

func (r *Runtime) CheckSession(ctx context.Context, sid session.ID) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return fmt.Errorf("session %d not found", sid)
	}
	snapshot := runtimeSessionSnapshot{SessionID: sid, Lifecycle: sess.Status}
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if item.SessionID == sid {
			snapshot = item
			break
		}
	}
	if err := r.EmitSessionInfo(sid, r.formatSessionDiagnostic(snapshot)); err != nil {
		return err
	}
	if err := r.markSessionUserInputAccepted(ctx, sid, "check"); err != nil {
		return err
	}
	return r.PersistSessionState(sid)
}

func (r *Runtime) formatSessionDiagnostic(snapshot runtimeSessionSnapshot) string {
	provider, model := r.DiagnosticProviderModel(snapshot.SessionID)
	lines := []string{
		"diagnostic: agent check",
		fmt.Sprintf("request_id: check-%d", snapshot.SessionID),
		fmt.Sprintf("session: %d", snapshot.SessionID),
		fmt.Sprintf("agent: %d", snapshot.AgentID),
		fmt.Sprintf("provider: %s", provider),
		fmt.Sprintf("model: %s", model),
		fmt.Sprintf("lifecycle: %s", snapshot.Lifecycle),
		fmt.Sprintf("status: %s", snapshot.Status.State),
		fmt.Sprintf("blocked: %t", snapshot.AgentBlocked),
		fmt.Sprintf("safe_point: %t", snapshot.AgentSafePoint),
		fmt.Sprintf("exit_parked: %t", snapshot.AgentExitParked),
		fmt.Sprintf("pending_approval: %t", snapshot.HasPendingApproval),
	}
	if target := strings.TrimSpace(snapshot.Status.Target); target != "" {
		lines = append(lines, "target: "+target)
	}
	return strings.Join(lines, "\n")
}

func (r *Runtime) CompressSession(ctx context.Context, sid session.ID, targetTokens int) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	if _, ok := r.store.Graph.Get(sid); !ok {
		return fmt.Errorf("session %d not found", sid)
	}
	aid, ok := r.store.AgentForSession(sid)
	if !ok || aid == 0 {
		return nil
	}
	if !r.agentIsLive(aid) {
		delete(r.store.Agents, aid)
		var err error
		aid, err = r.spawnRecoveredAgent(context.Background(), sid)
		if err != nil {
			return err
		}
	}
	requestID := fmt.Sprintf("compress-%d-%d-%d", sid, aid, time.Now().UnixNano())
	r.bus.Deliver(aid, event.Event{
		Type:    event.TypeAgentCompressionRequested,
		Payload: event.MustMarshalPayload(event.AgentCompressionRequestedPayload{RequestID: requestID, TargetTokens: targetTokens}),
	})
	return r.PersistSessionState(sid)
}
