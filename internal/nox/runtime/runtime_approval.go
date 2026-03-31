package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

type permissionRequest struct {
	SessionID session.ID
	AgentID   agent.AgentID
	Reason    string
	Scope     session.Scope
	Input     map[string]any
	Target    protocol.PermissionTarget

	// Optional: a pending action invocation to resume once permission is granted.
	ActionRequest *action.ActionRequest
}

func (r *Runtime) cancelPendingApprovalsForSession(ctx context.Context, sid session.ID, aid agent.AgentID, cancelReason string) {
	if r == nil || sid == 0 {
		return
	}
	cancelReason = strings.TrimSpace(cancelReason)
	if cancelReason == "" {
		cancelReason = "session cancelled pending approval"
	}
	before := r.approvalAncestorBlockState(sid)
	var cancelled []permissionRequest
	r.permMu.Lock()
	kept := make([]permissionRequest, 0, len(r.permQueue))
	for _, q := range r.permQueue {
		if q.SessionID == sid {
			cancelled = append(cancelled, q)
			continue
		}
		kept = append(kept, q)
	}
	r.permQueue = kept
	delete(r.visibleApprovalBySession, sid)
	r.permMu.Unlock()

	r.updateAncestorApprovalBlockState(ctx, sid, before)
	if len(cancelled) == 0 {
		return
	}
	for _, item := range cancelled {
		reject := item.ActionRequest
		actionID := actionRequestActionIDOf(reject)
		toolName := actionRequestNameOf(reject)
		switch item.Target {
		case protocol.PermissionTargetSupervisor:
			payload := event.PermissionRejectedPayload{ActionID: actionID, Tool: toolName, Reason: cancelReason}
			_, _ = r.emit(ctx, event.TypePermissionRejected, "runtime", &sid, &aid, payload)
			if aid != 0 {
				r.bus.Deliver(aid, event.Event{Type: event.TypePermissionRejected, Payload: event.MustMarshalPayload(payload)})
			}
		default:
			userPayload := event.UserApprovalRejectedPayload{ActionID: actionID, Tool: toolName, Reason: cancelReason}
			_, _ = r.emit(ctx, event.TypeUserApprovalRejected, "runtime", &sid, &aid, userPayload)
			if aid != 0 {
				r.bus.Deliver(aid, event.Event{Type: event.TypeUserApprovalRejected, Payload: event.MustMarshalPayload(userPayload)})
			}
			permPayload := event.PermissionRejectedPayload{ActionID: actionID, Tool: toolName, Reason: cancelReason}
			_, _ = r.emit(ctx, event.TypePermissionRejected, "runtime", &sid, &aid, permPayload)
			if aid != 0 {
				r.bus.Deliver(aid, event.Event{Type: event.TypePermissionRejected, Payload: event.MustMarshalPayload(permPayload)})
			}
		}
		progress := event.ActionProgressPayload{
			Kind:      actionRequestKindStringOf(reject),
			ActionID:  actionID,
			Name:      toolName,
			Status:    "cancelled",
			Summary:   cancelReason,
			RenderKey: fmt.Sprintf("%d", actionID),
		}
		_, _ = r.emit(ctx, event.TypeActionProgress, "runtime", &sid, &aid, progress)
		if aid != 0 {
			r.bus.Deliver(aid, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(progress)})
		}
		end := event.ActionEndPayload{Kind: actionRequestKindStringOf(reject), ActionID: actionID, Name: toolName, Status: "cancelled"}
		_, _ = r.emit(ctx, event.TypeActionEnd, "runtime", &sid, &aid, end)
		if aid != 0 {
			r.bus.Deliver(aid, event.Event{Type: event.TypeActionEnd, Payload: event.MustMarshalPayload(end)})
		}
	}
	if !r.subtreeHasPendingApprovals(sid) {
		payload := event.SessionApprovalUnblockedPayload{Reason: cancelReason, SourceSessionID: uint64(sid)}
		_, _ = r.emit(ctx, event.TypeSessionApprovalUnblocked, "runtime", &sid, &aid, payload)
		if aid != 0 {
			r.bus.Deliver(aid, event.Event{Type: event.TypeSessionApprovalUnblocked, Payload: event.MustMarshalPayload(payload)})
		}
	}
}

func (r *Runtime) enqueuePermission(req permissionRequest) {
	before := r.approvalAncestorBlockState(req.SessionID)
	r.permMu.Lock()
	r.permQueue = append(r.permQueue, req)
	next, shouldEmit := r.activateNextPendingApprovalLocked(req.SessionID, req.AgentID)
	r.permMu.Unlock()
	if shouldEmit {
		r.emitPendingApproval(context.Background(), next)
	}
	r.updateAncestorApprovalBlockState(context.Background(), req.SessionID, before)
}

func (r *Runtime) emitPendingApproval(ctx context.Context, req permissionRequest) {
	if req.ActionRequest == nil {
		return
	}
	sid := req.SessionID
	aid := req.AgentID
	toolName := actionRequestNameOf(req.ActionRequest)
	payload := event.UserApprovalRequestedPayload{
		ActionID: req.ActionRequest.ActionID,
		Tool:     toolName,
		Reason:   strings.TrimSpace(req.Reason),
		Target:   string(req.Target),
		Input:    cloneRuntimeInput(req.Input),
	}
	if req.Target == protocol.PermissionTargetSupervisor {
		payload.RequestedScope = req.Scope
	}
	_, _ = r.emit(ctx, event.TypeUserApprovalRequested, "runtime", &sid, &aid, payload)
}

func cloneRuntimeInput(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (r *Runtime) nextPendingApprovalLocked(sid session.ID, aid agent.AgentID) (permissionRequest, bool) {
	for _, q := range r.permQueue {
		if q.ActionRequest == nil {
			continue
		}
		if sid != 0 && q.SessionID != sid {
			continue
		}
		if aid != 0 && q.AgentID != aid {
			continue
		}
		return q, true
	}
	return permissionRequest{}, false
}

func (r *Runtime) currentPendingApprovalLocked(sid session.ID, aid agent.AgentID) (permissionRequest, bool) {
	if r == nil {
		return permissionRequest{}, false
	}
	if sid != 0 {
		if actionID, ok := r.visibleApprovalBySession[sid]; ok && actionID != 0 {
			for _, q := range r.permQueue {
				if q.ActionRequest == nil || q.ActionRequest.ActionID != actionID {
					continue
				}
				if sid != 0 && q.SessionID != sid {
					continue
				}
				if aid != 0 && q.AgentID != aid {
					continue
				}
				return q, true
			}
			delete(r.visibleApprovalBySession, sid)
		}
	}
	return r.nextPendingApprovalLocked(sid, aid)
}

func (r *Runtime) activateNextPendingApprovalLocked(sid session.ID, aid agent.AgentID) (permissionRequest, bool) {
	if r == nil || sid == 0 {
		return permissionRequest{}, false
	}
	if actionID, ok := r.visibleApprovalBySession[sid]; ok && actionID != 0 {
		for _, q := range r.permQueue {
			if q.ActionRequest == nil || q.ActionRequest.ActionID != actionID {
				continue
			}
			if q.SessionID != sid {
				continue
			}
			if aid != 0 && q.AgentID != aid {
				continue
			}
			return permissionRequest{}, false
		}
		delete(r.visibleApprovalBySession, sid)
	}
	next, ok := r.nextPendingApprovalLocked(sid, aid)
	if !ok || next.ActionRequest == nil || next.ActionRequest.ActionID == 0 {
		delete(r.visibleApprovalBySession, sid)
		return permissionRequest{}, false
	}
	r.visibleApprovalBySession[sid] = next.ActionRequest.ActionID
	return next, true
}

func (r *Runtime) approvalAncestorBlockState(sid session.ID) map[session.ID]bool {
	out := map[session.ID]bool{}
	for _, ancestor := range r.ancestorSessionIDs(sid) {
		out[ancestor] = r.subtreeHasPendingApprovals(ancestor)
	}
	return out
}

func (r *Runtime) updateAncestorApprovalBlockState(ctx context.Context, source session.ID, before map[session.ID]bool) {
	for _, ancestor := range r.ancestorSessionIDs(source) {
		after := r.subtreeHasPendingApprovals(ancestor)
		prev := before[ancestor]
		if prev == after {
			continue
		}
		aid, ok := r.store.AgentForSession(ancestor)
		if !ok || aid == 0 {
			continue
		}
		if after {
			payload := event.SessionApprovalBlockedPayload{Reason: "descendant waiting for approval", SourceSessionID: uint64(source)}
			_, _ = r.emit(ctx, event.TypeSessionApprovalBlocked, "runtime", &ancestor, &aid, payload)
			r.bus.Deliver(aid, event.Event{Type: event.TypeSessionApprovalBlocked, Payload: event.MustMarshalPayload(payload)})
			continue
		}
		payload := event.SessionApprovalUnblockedPayload{Reason: "descendant approval cleared", SourceSessionID: uint64(source)}
		_, _ = r.emit(ctx, event.TypeSessionApprovalUnblocked, "runtime", &ancestor, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeSessionApprovalUnblocked, Payload: event.MustMarshalPayload(payload)})
	}
}

func (r *Runtime) subtreeHasPendingApprovals(root session.ID) bool {
	r.permMu.Lock()
	defer r.permMu.Unlock()
	for _, q := range r.permQueue {
		if q.SessionID == root || r.isDescendantSession(q.SessionID, root) {
			return true
		}
	}
	return false
}

func (r *Runtime) ancestorSessionIDs(sid session.ID) []session.ID {
	seen := map[session.ID]struct{}{}
	out := make([]session.ID, 0, 4)
	current := sid
	for current != 0 {
		t, ok := r.store.Graph.Get(current)
		if !ok || t == nil || t.Parent == nil {
			break
		}
		parent := *t.Parent
		if _, ok := seen[parent]; ok {
			break
		}
		seen[parent] = struct{}{}
		out = append(out, parent)
		current = parent
	}
	return out
}

func (r *Runtime) isDescendantSession(candidate, ancestor session.ID) bool {
	current := candidate
	for current != 0 {
		t, ok := r.store.Graph.Get(current)
		if !ok || t == nil || t.Parent == nil {
			return false
		}
		parent := *t.Parent
		if parent == ancestor {
			return true
		}
		current = parent
	}
	return false
}

func (r *Runtime) GrantPermission(ctx context.Context, sid session.ID, aid agent.AgentID, reason string, scope session.Scope) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	before := r.approvalAncestorBlockState(sid)
	type approvedRequest struct {
		req permissionRequest
	}
	approved := make([]approvedRequest, 0, 4)
	var next permissionRequest
	var hasNext bool
	r.permMu.Lock()
	kept := make([]permissionRequest, 0, len(r.permQueue))
	for i := 0; i < len(r.permQueue); i++ {
		q := r.permQueue[i]
		if q.Target != protocol.PermissionTargetSupervisor {
			kept = append(kept, q)
			continue
		}
		if q.SessionID != sid {
			kept = append(kept, q)
			continue
		}
		if aid != 0 && q.AgentID != aid {
			kept = append(kept, q)
			continue
		}
		approved = append(approved, approvedRequest{req: q})
	}
	r.permQueue = kept
	next, hasNext = r.activateNextPendingApprovalLocked(sid, aid)
	r.permMu.Unlock()
	r.updateAncestorApprovalBlockState(ctx, sid, before)
	if len(approved) == 0 {
		return fmt.Errorf("no pending supervisor permission for session %d", sid)
	}

	scopeReason := strings.TrimSpace(reason)
	if scopeReason == "" {
		scopeReason = "supervisor permission granted"
	}
	if err := r.applyPersistentSupervisorGrant(ctx, sid, scope); err != nil {
		return err
	}

	for _, item := range approved {
		resume := item.req.ActionRequest
		grantPayload := event.PermissionGrantedPayload{
			Reason:       scopeReason,
			GrantedScope: scope,
			ActionID:     actionRequestActionIDOf(resume),
			Tool:         actionRequestNameOf(resume),
		}
		_, _ = r.emit(ctx, event.TypePermissionGranted, "runtime", &sid, &aid, grantPayload)
		r.bus.Deliver(aid, event.Event{Type: event.TypePermissionGranted, Payload: event.MustMarshalPayload(grantPayload)})
		if resume != nil {
			go func(ar action.ActionRequest) { _ = r.dispatchAction(context.Background(), aid, sid, ar.Action, &ar) }(*resume)
		}
	}
	if !r.subtreeHasPendingApprovals(sid) {
		payload := event.SessionApprovalUnblockedPayload{Reason: scopeReason, SourceSessionID: uint64(sid)}
		_, _ = r.emit(ctx, event.TypeSessionApprovalUnblocked, "runtime", &sid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeSessionApprovalUnblocked, Payload: event.MustMarshalPayload(payload)})
	}
	if hasNext {
		r.emitPendingApproval(ctx, next)
	}
	return nil
}

func (r *Runtime) approveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string, recordUserInput bool) error {
	aid, ok := r.store.AgentForSession(sid)
	if !ok {
		return fmt.Errorf("no agent bound to session %d", sid)
	}

	before := r.approvalAncestorBlockState(sid)
	type approvedRequest struct {
		req permissionRequest
	}
	approved := make([]approvedRequest, 0, 4)
	var next permissionRequest
	var hasNext bool
	r.permMu.Lock()
	kept := make([]permissionRequest, 0, len(r.permQueue))
	current, hasCurrent := r.currentPendingApprovalLocked(sid, aid)
	for i := 0; i < len(r.permQueue); i++ {
		q := r.permQueue[i]
		if q.ActionRequest == nil {
			kept = append(kept, q)
			continue
		}
		if q.SessionID != sid {
			kept = append(kept, q)
			continue
		}
		if aid != 0 && q.AgentID != aid {
			kept = append(kept, q)
			continue
		}
		if actionID != 0 && q.ActionRequest.ActionID != actionID {
			kept = append(kept, q)
			continue
		}
		if actionID == 0 && hasCurrent && q.ActionRequest.ActionID != current.ActionRequest.ActionID {
			kept = append(kept, q)
			continue
		}
		approved = append(approved, approvedRequest{req: q})
	}
	r.permQueue = kept
	next, hasNext = r.activateNextPendingApprovalLocked(sid, aid)
	r.permMu.Unlock()
	r.updateAncestorApprovalBlockState(ctx, sid, before)
	if len(approved) == 0 {
		return fmt.Errorf("no pending user approval for session %d", sid)
	}
	if reason == "" {
		reason = "approved"
	} else {
		reason = strings.TrimSpace(reason)
	}
	for _, item := range approved {
		resume := item.req.ActionRequest
		toolName := actionRequestNameOf(resume)
		switch item.req.Target {
		case protocol.PermissionTargetSupervisor:
			scopeReason := reason
			if scopeReason == "" {
				scopeReason = "supervisor permission granted"
			}
			if err := r.applyPersistentSupervisorGrant(ctx, sid, item.req.Scope); err != nil {
				return err
			}
			payload := event.PermissionGrantedPayload{Reason: scopeReason, GrantedScope: item.req.Scope, ActionID: resume.ActionID, Tool: toolName}
			_, _ = r.emit(ctx, event.TypePermissionGranted, "runtime", &sid, &aid, payload)
			r.bus.Deliver(aid, event.Event{Type: event.TypePermissionGranted, Payload: event.MustMarshalPayload(payload)})
			go func(ar action.ActionRequest) { _ = r.dispatchAction(context.Background(), aid, sid, ar.Action, &ar) }(*resume)
		default:
			approvalReason := reason
			if approvalReason == "" {
				approvalReason = "user approved dangerous tool"
			} else {
				approvalReason = "user approved dangerous tool: " + approvalReason
			}
			payload := event.UserApprovalGrantedPayload{ActionID: resume.ActionID, Tool: toolName, Reason: strings.TrimSpace(approvalReason)}
			_, _ = r.emit(ctx, event.TypeUserApprovalGranted, "runtime", &sid, &aid, payload)
			r.bus.Deliver(aid, event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(payload)})
			go func(ar action.ActionRequest) { _ = r.dispatchAction(context.Background(), aid, sid, ar.Action, &ar) }(*resume)
		}
	}
	if !r.subtreeHasPendingApprovals(sid) {
		unblockReason := reason
		if unblockReason == "" {
			unblockReason = "approval granted"
		}
		payload := event.SessionApprovalUnblockedPayload{Reason: unblockReason, SourceSessionID: uint64(sid)}
		_, _ = r.emit(ctx, event.TypeSessionApprovalUnblocked, "runtime", &sid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeSessionApprovalUnblocked, Payload: event.MustMarshalPayload(payload)})
	}
	if hasNext {
		r.emitPendingApproval(ctx, next)
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "approve"); err != nil {
			return err
		}
		return r.PersistSessionState(sid)
	}
	return nil
}

func (r *Runtime) rejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string, recordUserInput bool) error {
	aid, ok := r.store.AgentForSession(sid)
	if !ok {
		return fmt.Errorf("no agent bound to session %d", sid)
	}

	before := r.approvalAncestorBlockState(sid)
	type rejectedRequest struct {
		req permissionRequest
	}
	rejects := make([]rejectedRequest, 0, 4)
	var next permissionRequest
	var hasNext bool
	r.permMu.Lock()
	kept := make([]permissionRequest, 0, len(r.permQueue))
	current, hasCurrent := r.currentPendingApprovalLocked(sid, aid)
	for i := 0; i < len(r.permQueue); i++ {
		q := r.permQueue[i]
		if q.ActionRequest == nil {
			kept = append(kept, q)
			continue
		}
		if q.SessionID != sid {
			kept = append(kept, q)
			continue
		}
		if aid != 0 && q.AgentID != aid {
			kept = append(kept, q)
			continue
		}
		if actionID != 0 && q.ActionRequest.ActionID != actionID {
			kept = append(kept, q)
			continue
		}
		if actionID == 0 && hasCurrent && q.ActionRequest.ActionID != current.ActionRequest.ActionID {
			kept = append(kept, q)
			continue
		}
		rejects = append(rejects, rejectedRequest{req: q})
	}
	r.permQueue = kept
	next, hasNext = r.activateNextPendingApprovalLocked(sid, aid)
	r.permMu.Unlock()
	r.updateAncestorApprovalBlockState(ctx, sid, before)
	if len(rejects) == 0 {
		return fmt.Errorf("no pending user approval for session %d", sid)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "user rejected dangerous tool without reason"
	} else {
		reason = "user rejected dangerous tool: " + reason
	}
	for _, item := range rejects {
		reject := item.req.ActionRequest
		toolName := actionRequestNameOf(reject)
		switch item.req.Target {
		case protocol.PermissionTargetSupervisor:
			_, _ = r.emit(ctx, event.TypePermissionRejected, "runtime", &sid, &aid, event.PermissionRejectedPayload{ActionID: reject.ActionID, Tool: toolName, Reason: reason})
			r.bus.Deliver(aid, event.Event{Type: event.TypePermissionRejected, Payload: event.MustMarshalPayload(event.PermissionRejectedPayload{ActionID: reject.ActionID, Tool: toolName, Reason: reason})})
		default:
			_, _ = r.emit(ctx, event.TypeUserApprovalRejected, "runtime", &sid, &aid, event.UserApprovalRejectedPayload{ActionID: reject.ActionID, Tool: toolName, Reason: reason})
			r.bus.Deliver(aid, event.Event{Type: event.TypeUserApprovalRejected, Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{ActionID: reject.ActionID, Tool: toolName, Reason: reason})})
			_, _ = r.emit(ctx, event.TypePermissionRejected, "runtime", &sid, &aid, event.PermissionRejectedPayload{ActionID: reject.ActionID, Tool: toolName, Reason: reason})
			r.bus.Deliver(aid, event.Event{Type: event.TypePermissionRejected, Payload: event.MustMarshalPayload(event.PermissionRejectedPayload{ActionID: reject.ActionID, Tool: toolName, Reason: reason})})
		}
		payload := event.ActionProgressPayload{Kind: string(reject.Kind), ActionID: reject.ActionID, Name: toolName, Status: "errored", Summary: reason, RenderKey: fmt.Sprintf("%d", reject.ActionID)}
		_, _ = r.emit(ctx, event.TypeActionProgress, "runtime", &sid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
		_, _ = r.emit(ctx, event.TypeActionEnd, "runtime", &sid, &aid, event.ActionEndPayload{Kind: string(reject.Kind), ActionID: reject.ActionID, Name: toolName, Status: "error"})
		r.bus.Deliver(aid, event.Event{Type: event.TypeActionEnd, Payload: event.MustMarshalPayload(event.ActionEndPayload{Kind: string(reject.Kind), ActionID: reject.ActionID, Name: toolName, Status: "error"})})
	}
	if !r.subtreeHasPendingApprovals(sid) {
		payload := event.SessionApprovalUnblockedPayload{Reason: "user rejected dangerous tool", SourceSessionID: uint64(sid)}
		_, _ = r.emit(ctx, event.TypeSessionApprovalUnblocked, "runtime", &sid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeSessionApprovalUnblocked, Payload: event.MustMarshalPayload(payload)})
	}
	if hasNext {
		r.emitPendingApproval(ctx, next)
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "reject"); err != nil {
			return err
		}
		return r.PersistSessionState(sid)
	}
	return nil
}

func actionRequestActionIDOf(ar *action.ActionRequest) uint64 {
	if ar == nil {
		return 0
	}
	return ar.ActionID
}

func actionRequestKindStringOf(ar *action.ActionRequest) string {
	if ar == nil {
		return ""
	}
	return string(ar.Kind)
}

func actionRequestNameOf(ar *action.ActionRequest) string {
	if ar == nil {
		return ""
	}
	switch ar.Action.Kind {
	case action.KindFilesystem:
		return "filesystem"
	case action.KindWeb:
		return "web"
	case action.KindTerminal:
		return "terminal"
	case action.KindCodeMove:
		return "code_move"
	}
	return string(ar.Kind)
}
