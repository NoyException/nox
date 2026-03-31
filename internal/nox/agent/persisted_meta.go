package agent

import (
	"sort"

	"github.com/nox/internal/nox/session"
)

type PersistedMeta struct {
	Blocked                   bool         `json:"blocked,omitempty"`
	StatusBlocked             bool         `json:"status_blocked,omitempty"`
	ApprovalBlocked           bool         `json:"approval_blocked,omitempty"`
	AwaitingReplyScriptResult bool         `json:"awaiting_reply_script_result,omitempty"`
	StopRequested             bool         `json:"stop_requested,omitempty"`
	StopReason                string       `json:"stop_reason,omitempty"`
	PendingContinueDelivery   bool         `json:"pending_continue_delivery,omitempty"`
	LLMResumeRequested        bool         `json:"llm_resume_requested,omitempty"`
	LastLLMRequestUnix        int64        `json:"last_llm_request_unix,omitempty"`
	NextLLMRequestSeq         uint64       `json:"next_llm_request_seq,omitempty"`
	LastSettledRequestID      string       `json:"last_settled_request_id,omitempty"`
	LastSettledRequestSeq     uint64       `json:"last_settled_request_seq,omitempty"`
	PendingApprovalActionIDs  []uint64     `json:"pending_approval_action_ids,omitempty"`
	PendingDescendantBlockers []session.ID `json:"pending_descendant_blockers,omitempty"`
	PendingActionIDs          []uint64     `json:"pending_action_ids,omitempty"`
}

func (a *Agent) PersistedMetaSnapshot() PersistedMeta {
	if a == nil {
		return PersistedMeta{}
	}
	meta := PersistedMeta{
		Blocked:                   a.blocked,
		StatusBlocked:             a.statusBlocked,
		ApprovalBlocked:           a.approvalBlocked,
		AwaitingReplyScriptResult: a.awaitingReplyScriptResult,
		StopRequested:             a.stopRequested,
		StopReason:                a.stopReason,
		PendingContinueDelivery:   a.pendingContinueDelivery,
		LLMResumeRequested:        a.llmResumeRequested,
		LastLLMRequestUnix:        a.lastLLMRequestUnix,
		NextLLMRequestSeq:         a.nextLLMRequestSeq,
		LastSettledRequestID:      a.lastSettledRequestID,
		LastSettledRequestSeq:     a.lastSettledRequestSeq,
	}
	for actionID := range a.pendingApprovalActionIDs {
		meta.PendingApprovalActionIDs = append(meta.PendingApprovalActionIDs, actionID)
	}
	for sid := range a.pendingDescendantBlockers {
		meta.PendingDescendantBlockers = append(meta.PendingDescendantBlockers, sid)
	}
	for actionID := range a.pendingActionIDs {
		meta.PendingActionIDs = append(meta.PendingActionIDs, actionID)
	}
	sort.Slice(meta.PendingApprovalActionIDs, func(i, j int) bool {
		return meta.PendingApprovalActionIDs[i] < meta.PendingApprovalActionIDs[j]
	})
	sort.Slice(meta.PendingDescendantBlockers, func(i, j int) bool {
		return meta.PendingDescendantBlockers[i] < meta.PendingDescendantBlockers[j]
	})
	sort.Slice(meta.PendingActionIDs, func(i, j int) bool {
		return meta.PendingActionIDs[i] < meta.PendingActionIDs[j]
	})
	return meta
}

func (a *Agent) RestorePersistedMeta(meta PersistedMeta) {
	if a == nil {
		return
	}
	a.statusBlocked = meta.StatusBlocked
	a.approvalBlocked = meta.ApprovalBlocked
	// Reply-script execution does not survive restart, so a persisted execution wait
	// is stale by definition and must not survive replay.
	a.awaitingReplyScriptResult = false
	a.stopRequested = meta.StopRequested
	a.stopReason = meta.StopReason
	a.pendingContinueDelivery = meta.PendingContinueDelivery
	a.llmResumeRequested = meta.LLMResumeRequested
	a.lastLLMRequestUnix = meta.LastLLMRequestUnix
	a.nextLLMRequestSeq = meta.NextLLMRequestSeq
	a.lastSettledRequestID = meta.LastSettledRequestID
	a.lastSettledRequestSeq = meta.LastSettledRequestSeq
	a.pendingApprovalActionIDs = make(map[uint64]struct{}, len(meta.PendingApprovalActionIDs))
	for _, actionID := range meta.PendingApprovalActionIDs {
		if actionID == 0 {
			continue
		}
		a.pendingApprovalActionIDs[actionID] = struct{}{}
	}
	a.pendingDescendantBlockers = make(map[session.ID]struct{}, len(meta.PendingDescendantBlockers))
	for _, sid := range meta.PendingDescendantBlockers {
		if sid == 0 {
			continue
		}
		a.pendingDescendantBlockers[sid] = struct{}{}
	}
	a.pendingActionIDs = map[uint64]struct{}{}
	a.refreshBlocked()
	a.lastPublishedBlocked = a.blocked
	a.hasPublishedStatus = false
}
