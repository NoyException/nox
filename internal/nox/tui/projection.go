package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type PendingApproval struct {
	SessionID session.ID
	ActionID  uint64
	Target    string
	Tool      string
	Reason    string
	Action    string
	Input     map[string]any
	Scope     session.Scope
	Seq       event.Seq
}

type LLMCallSnapshot struct {
	SessionID          session.ID
	AgentID            uint64
	RequestID          string
	Provider           string
	Model              string
	Messages           []llm.Message
	CanonicalMessages  []llm.Message
	MaterializationKey string
	Transforms         []llm.MaterializationTransform
	ResponseText       string
	FinishReason       string
	PromptTokens       int
	OutputTokens       int
	TotalTokens        int
	PromptSize         int
	ResponseSize       int
	Raw                string
	FailedReason       string
	ReplyAnomaly       []string
}

type pendingUserMessageEntry struct {
	MessageID string
	Summary   string
}

// Projection is a UI-focused read model built purely from events.
// It doesn't depend on runtime internals, so it's replay/tail friendly.
//
// Thread-safety: all methods are safe for concurrent use.
type Projection struct {
	mu sync.RWMutex

	graph                *session.Graph
	agentStatusBySession map[session.ID]llmreply.AgentStatus
	pendingUserMessages  map[session.ID][]pendingUserMessageEntry
	sessionOrder         []session.ID
	sessionCreatedAt     map[session.ID]time.Time
	sessionLastEventAt   map[session.ID]time.Time

	// ring buffers
	events []event.Event

	maxEvents int

	selectedSession      session.ID
	sessionDataIssues    map[session.ID]string
	pendingUserApprovals map[uint64]PendingApproval
	llmCalls             map[string]LLMCallSnapshot

	// Exact dedupe guard. Session history may be lazy-loaded out of order across
	// sessions, so global "max seq" dedupe would wrongly drop valid older events.
	seenSeqs map[event.Seq]struct{}
	seenIDs  map[string]struct{}
}

func (p *Projection) SeedOverview(overview *session.Overview) {
	if p == nil || overview == nil || overview.Graph == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.graph = overview.Graph.Clone()
	p.agentStatusBySession = map[session.ID]llmreply.AgentStatus{}
	p.sessionCreatedAt = map[session.ID]time.Time{}
	p.sessionLastEventAt = map[session.ID]time.Time{}
	p.sessionOrder = p.sessionOrder[:0]
	for sid, status := range overview.AgentStatuses {
		p.agentStatusBySession[sid] = status
	}
	seen := map[session.ID]struct{}{}
	for _, sid := range overview.SessionOrder {
		if _, ok := p.graph.Get(sid); !ok {
			continue
		}
		if _, ok := seen[sid]; ok {
			continue
		}
		p.sessionOrder = append(p.sessionOrder, sid)
		seen[sid] = struct{}{}
	}
	rest := make([]session.ID, 0, len(p.graph.Sessions)-len(seen))
	for sid := range p.graph.Sessions {
		p.sessionCreatedAt[sid] = time.Time{}
		p.sessionLastEventAt[sid] = time.Time{}
		if _, ok := seen[sid]; ok {
			continue
		}
		rest = append(rest, sid)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] > rest[j] })
	for _, sid := range rest {
		p.sessionOrder = append(p.sessionOrder, sid)
	}
}

func NewProjection(maxEvents, _ int) *Projection {
	if maxEvents <= 0 {
		maxEvents = 200
	}
	return &Projection{
		graph:                session.NewGraph(),
		agentStatusBySession: map[session.ID]llmreply.AgentStatus{},
		pendingUserMessages:  map[session.ID][]pendingUserMessageEntry{},
		sessionOrder:         []session.ID{},
		sessionCreatedAt:     map[session.ID]time.Time{},
		sessionLastEventAt:   map[session.ID]time.Time{},
		maxEvents:            maxEvents,
		sessionDataIssues:    map[session.ID]string{},
		pendingUserApprovals: map[uint64]PendingApproval{},
		llmCalls:             map[string]LLMCallSnapshot{},
		seenSeqs:             map[event.Seq]struct{}{},
		seenIDs:              map[string]struct{}{},
	}
}

func (p *Projection) Apply(evt event.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if projectionEventSeenLocked(p, evt) {
		return
	}
	projectionMarkSeenLocked(p, evt)

	p.events = appendRing(p.events, evt, p.maxEvents)
	if sid := projectionEventSessionID(evt); sid != 0 {
		projectionMarkSessionEventTime(p, sid, evt.TS)
	}

	switch evt.Type {
	case event.TypeSessionCreated:
		var pl struct {
			Session session.Session `json:"session"`
		}
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if pl.Session.ID == 0 && evt.SessionID != nil {
			pl.Session.ID = session.ID(*evt.SessionID)
		}
		projectionUpsertSessionLocked(p.graph, &pl.Session)
		projectionMarkSessionCreatedTime(p, pl.Session.ID, evt.TS)

	case event.TypeSessionStatusChanged:
		if evt.SessionID == nil {
			return
		}
		t, ok := p.graph.Get(session.ID(*evt.SessionID))
		if !ok {
			return
		}
		var pl event.SessionStatusChangedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		t.Status = session.Status(pl.To)
		// Clear any projected agent state whenever session lifecycle leaves running.
		if t.Status != session.StatusRunning {
			delete(p.agentStatusBySession, t.ID)
		}
	case event.TypeAgentSpawned:
		if evt.SessionID == nil {
			return
		}
		// Reset stale status from any previous agent lifecycle for the same session.
		delete(p.agentStatusBySession, session.ID(*evt.SessionID))
	case event.TypeAgentExit:
		if evt.SessionID == nil {
			return
		}
		delete(p.agentStatusBySession, session.ID(*evt.SessionID))
	case event.TypeSessionApprovalBlocked:
		if evt.SessionID == nil {
			return
		}
		if _, ok := p.graph.Get(session.ID(*evt.SessionID)); !ok {
			return
		}

	case event.TypeSessionApprovalUnblocked:
		if evt.SessionID == nil {
			return
		}
		if _, ok := p.graph.Get(session.ID(*evt.SessionID)); !ok {
			return
		}

	case event.TypePatchApplied:
		if evt.SessionID == nil {
			return
		}
		var pl struct {
			Patch session.Patch `json:"patch"`
		}
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		_ = p.graph.PatchSession(session.ID(*evt.SessionID), pl.Patch)

		// NOTE: current session.Patch doesn't include parent/children, so nothing extra to link here.
	case event.TypeSessionDeleted:
		if evt.SessionID == nil {
			return
		}
		var pl event.SessionDeletedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		deleteIDs := sessionDeleteIDsFromPayload(evt.SessionID, pl)
		if len(deleteIDs) == 0 {
			return
		}
		_ = p.graph.DeleteSessions(deleteIDs)
		deleteSet := make(map[session.ID]struct{}, len(deleteIDs))
		for _, sid := range deleteIDs {
			deleteSet[sid] = struct{}{}
			delete(p.agentStatusBySession, sid)
			delete(p.pendingUserMessages, sid)
			delete(p.sessionDataIssues, sid)
			delete(p.sessionCreatedAt, sid)
			delete(p.sessionLastEventAt, sid)
			projectionRemoveSessionOrderLocked(p, sid)
		}
		for actionID, approval := range p.pendingUserApprovals {
			if _, ok := deleteSet[approval.SessionID]; ok {
				delete(p.pendingUserApprovals, actionID)
			}
		}
		if _, ok := deleteSet[p.selectedSession]; ok {
			p.selectedSession = 0
		}
	case event.TypeUserApprovalRequested:
		var pl event.UserApprovalRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if pl.ActionID == 0 {
			return
		}
		var sid session.ID
		if evt.SessionID != nil {
			sid = session.ID(*evt.SessionID)
		}
		target := strings.TrimSpace(pl.Target)
		if target == "" {
			target = "user"
		}
		p.pendingUserApprovals[pl.ActionID] = PendingApproval{
			SessionID: sid,
			ActionID:  pl.ActionID,
			Target:    target,
			Tool:      strings.TrimSpace(pl.Tool),
			Reason:    strings.TrimSpace(pl.Reason),
			Action:    summarizeApprovalInput(strings.TrimSpace(pl.Tool), pl.Input),
			Input:     cloneMap(pl.Input),
			Scope:     decodeRequestedScope(pl.RequestedScope),
			Seq:       evt.Seq,
		}
	case event.TypeUserApprovalGranted:
		var pl event.UserApprovalGrantedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypeUserApprovalRejected:
		var pl event.UserApprovalRejectedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypePermissionRequested:
		var pl event.PermissionRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if pl.ActionID == 0 {
			return
		}
		var sid session.ID
		if evt.SessionID != nil {
			sid = session.ID(*evt.SessionID)
		}
		target := strings.TrimSpace(pl.Target)
		if target == "" {
			target = "supervisor"
		}
		p.pendingUserApprovals[pl.ActionID] = PendingApproval{
			SessionID: sid,
			ActionID:  pl.ActionID,
			Target:    target,
			Tool:      strings.TrimSpace(pl.Tool),
			Reason:    strings.TrimSpace(pl.Reason),
			Action:    summarizeApprovalInput(strings.TrimSpace(pl.Tool), pl.Input),
			Input:     cloneMap(pl.Input),
			Scope:     decodeRequestedScope(pl.RequestedScope),
			Seq:       evt.Seq,
		}
	case event.TypePermissionGranted:
		var pl event.PermissionGrantedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypePermissionRejected:
		var pl event.PermissionRejectedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypeStatusUpdated:
		if evt.SessionID == nil {
			return
		}
		st, ok := statusFromEvent(evt)
		if !ok || st.State == "" {
			return
		}
		p.agentStatusBySession[session.ID(*evt.SessionID)] = st
	case event.TypeSayRequested:
		if evt.SessionID == nil {
			return
		}
		var pl event.SayRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		msg := strings.TrimSpace(content.PartsSummary(pl.Parts))
		if msg == "" {
			return
		}
		sid := session.ID(*evt.SessionID)
		p.pendingUserMessages[sid] = append(p.pendingUserMessages[sid], pendingUserMessageEntry{
			MessageID: strings.TrimSpace(pl.MessageID),
			Summary:   msg,
		})
	case event.TypeSayDelivered:
		if evt.SessionID == nil {
			return
		}
		var pl event.SayRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		p.removePendingUserMessageLocked(session.ID(*evt.SessionID), strings.TrimSpace(pl.MessageID), strings.TrimSpace(content.PartsSummary(pl.Parts)))
	case event.TypeSayDiscarded:
		if evt.SessionID == nil {
			return
		}
		var pl event.SayDiscardedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		p.removePendingUserMessageLocked(session.ID(*evt.SessionID), strings.TrimSpace(pl.MessageID), strings.TrimSpace(content.PartsSummary(pl.Parts)))
	case event.TypeLLMRequested:
		var pl event.LLMRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if strings.TrimSpace(pl.RequestID) == "" {
			return
		}
		var sid session.ID
		if evt.SessionID != nil {
			sid = session.ID(*evt.SessionID)
		}
		var aid uint64
		if evt.AgentID != nil {
			aid = *evt.AgentID
		}
		msgs := decodeLLMMessages(pl.Messages)
		canonical := decodeLLMMessages(pl.CanonicalMessages)
		p.llmCalls[pl.RequestID] = LLMCallSnapshot{
			SessionID:          sid,
			AgentID:            aid,
			RequestID:          strings.TrimSpace(pl.RequestID),
			Provider:           strings.TrimSpace(pl.Provider),
			Model:              strings.TrimSpace(pl.Model),
			Messages:           msgs,
			CanonicalMessages:  canonical,
			MaterializationKey: strings.TrimSpace(pl.MaterializationKey),
			Transforms:         cloneMaterializationTransforms(pl.Transforms),
			PromptSize:         totalLLMMessageSize(msgs),
		}
	case event.TypeLLMResponded:
		var pl event.LLMRespondedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		call := p.llmCalls[strings.TrimSpace(pl.RequestID)]
		call.RequestID = strings.TrimSpace(pl.RequestID)
		if call.SessionID == 0 && evt.SessionID != nil {
			call.SessionID = session.ID(*evt.SessionID)
		}
		if call.AgentID == 0 && evt.AgentID != nil {
			call.AgentID = *evt.AgentID
		}
		if call.Provider == "" {
			call.Provider = strings.TrimSpace(pl.Provider)
		}
		call.Model = strings.TrimSpace(pl.Model)
		call.ResponseText = pl.Text
		call.FinishReason = strings.TrimSpace(pl.FinishReason)
		call.PromptTokens = pl.PromptTokens
		call.OutputTokens = pl.OutputTokens
		call.TotalTokens = pl.TotalTokens
		call.ResponseSize = len(pl.Text)
		call.Raw = strings.TrimSpace(string(pl.Raw))
		call.ReplyAnomaly = analyzeLLMReplyAnomalies(pl.Text)
		p.llmCalls[call.RequestID] = call
	case event.TypeLLMFailed:
		var pl event.LLMFailedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		call := p.llmCalls[strings.TrimSpace(pl.RequestID)]
		call.RequestID = strings.TrimSpace(pl.RequestID)
		if call.SessionID == 0 && evt.SessionID != nil {
			call.SessionID = session.ID(*evt.SessionID)
		}
		if call.AgentID == 0 && evt.AgentID != nil {
			call.AgentID = *evt.AgentID
		}
		if call.Provider == "" {
			call.Provider = strings.TrimSpace(pl.Provider)
		}
		if call.Model == "" {
			call.Model = strings.TrimSpace(pl.Model)
		}
		call.FailedReason = strings.TrimSpace(pl.Reason)
		p.llmCalls[call.RequestID] = call
	}
}

func (p *Projection) ApplyLocalSessionCreate(sess session.Session) bool {
	if p == nil || sess.ID == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	projectionUpsertSessionLocked(p.graph, &sess)
	return true
}

func (p *Projection) ApplyLocalSessionDelete(rootID session.ID, recursive bool) bool {
	if p == nil || rootID == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	deleteIDs := []session.ID{rootID}
	if recursive {
		deleteIDs = projectionCollectSubtreeIDsLocked(p.graph, rootID)
	}
	if len(deleteIDs) == 0 {
		return false
	}
	if err := p.graph.DeleteSessions(deleteIDs); err != nil {
		return false
	}
	deleteSet := make(map[session.ID]struct{}, len(deleteIDs))
	selectedDeleted := false
	for _, sid := range deleteIDs {
		deleteSet[sid] = struct{}{}
		delete(p.agentStatusBySession, sid)
		delete(p.pendingUserMessages, sid)
		delete(p.sessionDataIssues, sid)
		if p.selectedSession == sid {
			selectedDeleted = true
		}
	}
	for actionID, approval := range p.pendingUserApprovals {
		if _, ok := deleteSet[approval.SessionID]; ok {
			delete(p.pendingUserApprovals, actionID)
		}
	}
	if selectedDeleted {
		p.selectedSession = 0
	}
	return true
}

func projectionUpsertSessionLocked(graph *session.Graph, sess *session.Session) {
	if graph == nil || sess == nil || sess.ID == 0 {
		return
	}
	if existing, ok := graph.Get(sess.ID); ok && existing != nil {
		cp := *sess
		if cp.Parent != nil {
			pid := *cp.Parent
			cp.Parent = &pid
		}
		cp.Deps = append([]session.ID(nil), cp.Deps...)
		cp.Children = append([]session.ID(nil), cp.Children...)
		cp.Notes = append([]string(nil), cp.Notes...)
		cp.Scope.Paths = append([]string(nil), cp.Scope.Paths...)
		*existing = cp
	} else {
		_ = graph.Add(sess)
	}
	if sess.Parent != nil {
		if parent, ok := graph.Sessions[*sess.Parent]; ok && parent != nil {
			parent.Children = appendUnique(parent.Children, sess.ID)
		}
	}
	for _, cid := range sess.Children {
		if child, ok := graph.Sessions[cid]; ok && child != nil {
			pid := sess.ID
			child.Parent = &pid
		}
	}
}

func (p *Projection) ApplyIfNew(evt event.Event) bool {
	p.mu.RLock()
	dup := projectionEventSeenLocked(p, evt)
	p.mu.RUnlock()
	if dup {
		return false
	}
	p.Apply(evt)
	return true
}

func projectionEventSeenLocked(p *Projection, evt event.Event) bool {
	if p == nil {
		return false
	}
	if evt.Seq != 0 {
		if _, ok := p.seenSeqs[evt.Seq]; ok {
			return true
		}
	}
	if evt.ID != "" {
		if _, ok := p.seenIDs[evt.ID]; ok {
			return true
		}
	}
	return false
}

func projectionMarkSeenLocked(p *Projection, evt event.Event) {
	if p == nil {
		return
	}
	if evt.Seq != 0 {
		p.seenSeqs[evt.Seq] = struct{}{}
	}
	if evt.ID != "" {
		p.seenIDs[evt.ID] = struct{}{}
	}
}

func projectionEventSessionID(evt event.Event) session.ID {
	if evt.SessionID != nil && *evt.SessionID != 0 {
		return session.ID(*evt.SessionID)
	}
	if evt.Type != event.TypeSessionCreated {
		return 0
	}
	var created struct {
		Session session.Session `json:"session"`
	}
	if err := json.Unmarshal(evt.Payload, &created); err == nil && created.Session.ID != 0 {
		return created.Session.ID
	}
	var payload event.SessionCreatedPayload
	if err := json.Unmarshal(evt.Payload, &payload); err == nil && payload.SessionID != 0 {
		return session.ID(payload.SessionID)
	}
	return 0
}

func projectionMarkSessionCreatedTime(p *Projection, sid session.ID, ts time.Time) {
	if p == nil || sid == 0 {
		return
	}
	if current := p.sessionCreatedAt[sid]; current.IsZero() || (!ts.IsZero() && ts.Before(current)) {
		p.sessionCreatedAt[sid] = ts
	}
	projectionMarkSessionEventTime(p, sid, ts)
}

func projectionMarkSessionEventTime(p *Projection, sid session.ID, ts time.Time) {
	if p == nil || sid == 0 {
		return
	}
	if current := p.sessionLastEventAt[sid]; current.IsZero() || current.Before(ts) {
		p.sessionLastEventAt[sid] = ts
	}
	if _, ok := p.sessionCreatedAt[sid]; !ok {
		p.sessionCreatedAt[sid] = time.Time{}
	}
}

func projectionTouchSessionOrderLocked(p *Projection, sid session.ID) {
	if p == nil || sid == 0 {
		return
	}
	for i, id := range p.sessionOrder {
		if id != sid {
			continue
		}
		if i == 0 {
			return
		}
		copy(p.sessionOrder[1:i+1], p.sessionOrder[0:i])
		p.sessionOrder[0] = sid
		return
	}
	p.sessionOrder = append([]session.ID{sid}, p.sessionOrder...)
}

func projectionRemoveSessionOrderLocked(p *Projection, sid session.ID) {
	if p == nil || sid == 0 {
		return
	}
	for i, id := range p.sessionOrder {
		if id != sid {
			continue
		}
		p.sessionOrder = append(p.sessionOrder[:i], p.sessionOrder[i+1:]...)
		return
	}
}

func (p *Projection) EventToCmdLogEntries(evt event.Event) []CmdLogEntry {
	sid := session.ID(0)
	if evt.SessionID != nil {
		sid = session.ID(*evt.SessionID)
	}

	switch evt.Type {
	case event.TypeSayDelivered:
		var pld event.SayRequestedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		msg := strings.TrimSpace(content.PartsSummary(pld.Parts))
		if msg == "" {
			return nil
		}
		return []CmdLogEntry{{
			TS:   evt.TS,
			Kind: CmdLogDelivered,
			SID:  sid,
			Text: "User: " + msg,
			Body: msg,
		}}
	case event.TypeSayDiscarded:
		var pld event.SayDiscardedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		msg := strings.TrimSpace(content.PartsSummary(pld.Parts))
		if msg == "" {
			return nil
		}
		return []CmdLogEntry{{
			TS:        evt.TS,
			Kind:      CmdLogDiscarded,
			SID:       sid,
			Text:      "User: " + msg,
			Body:      msg,
			Discarded: true,
		}}
	case event.TypeAgentSpoke:
		var pld event.AgentSpokePayload
		_ = json.Unmarshal(evt.Payload, &pld)
		speech := strings.TrimSpace(pld.Speech)
		if speech == "" {
			return nil
		}
		return []CmdLogEntry{{
			TS:    evt.TS,
			Kind:  CmdLogReply,
			SID:   sid,
			Text:  "Agent: " + speech,
			Body:  speech,
			Reply: speech,
		}}
	case event.TypeSessionInfo:
		var pld event.SessionInfoPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		text := strings.TrimSpace(pld.Text)
		if text == "" {
			return nil
		}
		return []CmdLogEntry{{
			TS:   evt.TS,
			Kind: CmdLogHint,
			SID:  sid,
			Text: text,
			Body: text,
		}}
	case event.TypeLLMResponded:
		var pld event.LLMRespondedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		call := p.SnapshotLLMCall(strings.TrimSpace(pld.RequestID))
		if call.RequestID == "" {
			return nil
		}
		text := formatLLMCallSummary(call)
		return []CmdLogEntry{{
			TS:     evt.TS,
			Kind:   CmdLogLLM,
			Key:    "llm:" + call.RequestID,
			SID:    call.SessionID,
			Text:   text,
			Detail: formatLLMCallMeta(call),
			Prompt: formatLLMPrompt(call.Messages),
			Reply:  formatLLMReplyForDisplay(call.ResponseText),
		}}
	case event.TypeLLMFailed:
		var pld event.LLMFailedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "llm failed"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, SID: sid, Text: reason}}
	case event.TypePermissionDenied:
		var pld event.PermissionDeniedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "permission denied"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, SID: sid, Text: reason}}
	case event.TypePatchRejected:
		var pld event.PatchRejectedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "patch rejected"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, SID: sid, Text: reason}}
	case event.TypeActionProgress:
		var pld event.ActionProgressPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		if entry, ok := terminalPreviewCmdLogEntry(evt.TS, sid, pld); ok {
			return []CmdLogEntry{entry}
		}
		if strings.EqualFold(strings.TrimSpace(pld.Name), "apply_patch") || strings.EqualFold(strings.TrimSpace(pld.Kind), string(action.KindApplyPatch)) {
			if entries := summarizeApplyPatchProgressForCmdLog(evt.TS, sid, pld); len(entries) > 0 {
				return entries
			}
		}
		if strings.EqualFold(strings.TrimSpace(pld.Name), "code_move") || strings.EqualFold(strings.TrimSpace(pld.Kind), string(action.KindCodeMove)) {
			if entry, ok := summarizeCodeMoveProgressForCmdLog(evt.TS, sid, pld); ok {
				return []CmdLogEntry{entry}
			}
		}
		if isCodeTranscodeProgress(pld) {
			if entry, ok := summarizeCodeTranscodeProgressForCmdLog(evt.TS, sid, pld); ok {
				return []CmdLogEntry{entry}
			}
		}
		if pld.Status != "errored" && pld.Status != "timed_out" && pld.Status != "cancelled" {
			return nil
		}
		detail := strings.TrimSpace(pld.Summary)
		reason := detail
		if reason == "" {
			reason = "action " + strings.TrimSpace(pld.Status)
		}
		if name := strings.TrimSpace(pld.Name); name != "" {
			if detail != "" {
				reason = name + ": " + firstNonEmptyLine(detail)
			} else {
				reason = name + ": " + reason
			}
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, SID: sid, Text: reason, Detail: detail}}
	case event.TypeActionTimeout:
		var pld event.ActionTimeoutPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "action timed out"
		}
		if name := strings.TrimSpace(pld.Name); name != "" {
			reason = name + ": " + reason
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, SID: sid, Text: reason}}
	}
	return nil
}

func (p *Projection) PendingUserMessage(evt event.Event) string {
	switch evt.Type {
	case event.TypeSayDelivered:
		var pld event.SayRequestedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		return strings.TrimSpace(content.PartsSummary(pld.Parts))
	case event.TypeSayDiscarded:
		var pld event.SayDiscardedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		return strings.TrimSpace(content.PartsSummary(pld.Parts))
	default:
		return ""
	}
}

func (p *Projection) SnapshotPendingUserMessages(sid session.ID) []string {
	if p == nil || sid == 0 {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	items := p.pendingUserMessages[sid]
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text := strings.TrimSpace(item.Summary)
		if text == "" {
			continue
		}
		out = append(out, text)
	}
	return out
}

func (p *Projection) removePendingUserMessageLocked(sid session.ID, messageID string, summary string) {
	if p == nil || sid == 0 || (messageID == "" && summary == "") {
		return
	}
	items := p.pendingUserMessages[sid]
	for i, item := range items {
		if messageID != "" && strings.TrimSpace(item.MessageID) != messageID {
			continue
		}
		if messageID == "" && summary != "" && strings.TrimSpace(item.Summary) != summary {
			continue
		}
		items = append(items[:i], items[i+1:]...)
		if len(items) == 0 {
			delete(p.pendingUserMessages, sid)
		} else {
			p.pendingUserMessages[sid] = items
		}
		return
	}
}

func sessionDeleteIDsFromPayload(evtSessionID *uint64, pl event.SessionDeletedPayload) []session.ID {
	out := make([]session.ID, 0, len(pl.DeletedSessionIDs))
	for _, rawID := range pl.DeletedSessionIDs {
		if rawID == 0 {
			continue
		}
		out = append(out, session.ID(rawID))
	}
	if len(out) == 0 && evtSessionID != nil && *evtSessionID != 0 {
		out = append(out, session.ID(*evtSessionID))
	}
	return out
}

func projectionCollectSubtreeIDsLocked(graph *session.Graph, rootID session.ID) []session.ID {
	if graph == nil || rootID == 0 {
		return nil
	}
	seen := map[session.ID]struct{}{}
	out := make([]session.ID, 0, 8)
	var walk func(session.ID)
	walk = func(id session.ID) {
		if id == 0 {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
		t, ok := graph.Get(id)
		if !ok || t == nil {
			return
		}
		for _, childID := range t.Children {
			walk(childID)
		}
	}
	walk(rootID)
	return out
}

func (p *Projection) SnapshotLLMCall(requestID string) LLMCallSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	call, ok := p.llmCalls[strings.TrimSpace(requestID)]
	if !ok {
		return LLMCallSnapshot{}
	}
	call.Messages = append([]llm.Message(nil), call.Messages...)
	return call
}

func (p *Projection) SelectSession(sid session.ID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.selectedSession = sid
}

func (p *Projection) SelectedSession() session.ID {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.selectedSession
}

func (p *Projection) HasSession(sid session.ID) bool {
	if p == nil || sid == 0 {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, ok := p.graph.Get(sid)
	return ok
}

func (p *Projection) SnapshotSessions() []*session.Session {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]*session.Session, 0, len(p.graph.Sessions))
	seen := make(map[session.ID]struct{}, len(p.graph.Sessions))
	for _, sid := range p.sessionOrder {
		t, ok := p.graph.Get(sid)
		if !ok || t == nil {
			continue
		}
		cp := *t
		out = append(out, &cp)
		seen[sid] = struct{}{}
	}
	rest := make([]session.ID, 0, len(p.graph.Sessions)-len(seen))
	for sid := range p.graph.Sessions {
		if _, ok := seen[sid]; ok {
			continue
		}
		rest = append(rest, sid)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] > rest[j] })
	for _, sid := range rest {
		t, ok := p.graph.Get(sid)
		if !ok || t == nil {
			continue
		}
		cp := *t
		out = append(out, &cp)
	}
	return out
}

func (p *Projection) SessionSortTime(sid session.ID) time.Time {
	if p == nil || sid == 0 {
		return time.Time{}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if ts := p.sessionLastEventAt[sid]; !ts.IsZero() {
		return ts
	}
	return p.sessionCreatedAt[sid]
}

func (p *Projection) TouchSessionOrder(sid session.ID) {
	if p == nil || sid == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.graph.Get(sid); !ok {
		return
	}
	projectionTouchSessionOrderLocked(p, sid)
}

func (p *Projection) SnapshotAgentStatus(sid session.ID) llmreply.AgentStatus {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.agentStatusBySession[sid]
}

func (p *Projection) SetSessionDataIssue(sid session.ID, issue string) {
	if p == nil || sid == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	issue = strings.TrimSpace(issue)
	if issue == "" {
		delete(p.sessionDataIssues, sid)
		return
	}
	p.sessionDataIssues[sid] = issue
}

func (p *Projection) SessionDataIssue(sid session.ID) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return strings.TrimSpace(p.sessionDataIssues[sid])
}

func (p *Projection) SnapshotEvents() []event.Event {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]event.Event, len(p.events))
	copy(out, p.events)
	return out
}

func (p *Projection) SnapshotSessionsTreeLines() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()

	// Build child index from sessions. Prefer explicit Children, fallback to Parent links.
	children := map[session.ID][]session.ID{}
	parents := map[session.ID]*session.ID{}
	for id, t := range p.graph.Sessions {
		if t.Parent != nil {
			pid := *t.Parent
			parents[id] = &pid
			children[pid] = appendUnique(children[pid], id)
		}
		for _, c := range t.Children {
			children[id] = appendUnique(children[id], c)
		}
	}
	for pid := range children {
		sort.Slice(children[pid], func(i, j int) bool { return children[pid][i] < children[pid][j] })
	}

	// Render a session forest: each root session is a session root.
	var roots []session.ID
	for id, t := range p.graph.Sessions {
		if t.Parent == nil {
			roots = append(roots, id)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	if len(roots) == 0 {
		for id := range p.graph.Sessions {
			roots = append(roots, id)
		}
		sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	}

	// DFS render with cycle guard.
	var out []string
	seen := map[session.ID]bool{}
	overview := session.Overview{Graph: p.graph, AgentStatuses: p.agentStatusBySession}
	renderLabel := func(t *session.Session) string {
		status := overview.DisplayStatus(t.ID)
		color := "[white]"
		// Map displayed status to TUI color.
		switch status {
		case "working":
			color = "[yellow]"
		case "idle":
			color = "[blue]"
		case "request_decision":
			color = "[magenta]"
		case "finished":
			color = "[green]"
		case "aborted":
			color = "[red]"
		case "pending":
			color = "[white]"
		}
		if t.Parent == nil {
			return fmt.Sprintf("%d %s(%s)[-] [gray]%s[-]", t.ID, color, status, t.Role.Normalize())
		}
		return fmt.Sprintf("%d %s(%s)[-]", t.ID, color, status)
	}
	var walk func(id session.ID, prefix string, isLast bool, isRoot bool)
	walk = func(id session.ID, prefix string, isLast bool, isRoot bool) {
		if seen[id] {
			return
		}
		seen[id] = true
		t, ok := p.graph.Sessions[id]
		if !ok {
			return
		}

		line := renderLabel(t)
		if !isRoot {
			branch := "├── "
			if isLast {
				branch = "└── "
			}
			line = prefix + branch + line
		}
		out = append(out, line)

		childPrefix := prefix
		if !isRoot {
			if isLast {
				childPrefix += "    "
			} else {
				childPrefix += "│   "
			}
		}
		for i, cid := range children[id] {
			walk(cid, childPrefix, i == len(children[id])-1, false)
		}
	}
	for _, r := range roots {
		walk(r, "", true, true)
	}

	// Include any disconnected nodes.
	var rest []session.ID
	for id := range p.graph.Sessions {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	for _, id := range rest {
		walk(id, "", true, true)
	}

	_ = parents // reserved for future (breadcrumbs)
	return out
}

func (p *Projection) SnapshotPendingApprovals() []PendingApproval {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.pendingUserApprovals) == 0 {
		return nil
	}
	bySession := make(map[session.ID]PendingApproval, len(p.pendingUserApprovals))
	for _, item := range p.pendingUserApprovals {
		cp := item
		cp.Input = cloneMap(item.Input)
		if existing, ok := bySession[cp.SessionID]; ok {
			if existing.Seq < cp.Seq || (existing.Seq == cp.Seq && existing.ActionID < cp.ActionID) {
				continue
			}
		}
		bySession[cp.SessionID] = cp
	}
	out := make([]PendingApproval, 0, len(bySession))
	for _, item := range bySession {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq != out[j].Seq {
			return out[i].Seq < out[j].Seq
		}
		return out[i].ActionID < out[j].ActionID
	})
	return out
}

func FormatEventOneLine(evt event.Event) string {
	ts := evt.TS
	if ts.IsZero() {
		ts = time.Now()
	}
	sid := "-"
	if evt.SessionID != nil {
		sid = fmt.Sprintf("%d", *evt.SessionID)
	}
	aid := "-"
	if evt.AgentID != nil {
		aid = fmt.Sprintf("%d", *evt.AgentID)
	}
	msg := payloadMessageSnippet(evt)
	if msg != "" {
		msg = " | " + msg
	}
	return fmt.Sprintf("%s  %-18s t=%s a=%s%s", ts.Format("15:04:05"), evt.Type, sid, aid, msg)
}

func payloadMessageSnippet(evt event.Event) string {
	switch evt.Type {
	case event.TypeSayRequested, event.TypeSayDelivered:
		var p event.SayRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(content.PartsSummary(p.Parts))
	case event.TypeSayDiscarded:
		var p event.SayDiscardedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		msg := strings.TrimSpace(content.PartsSummary(p.Parts))
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			return strings.TrimSpace(msg + " discarded")
		}
		return strings.TrimSpace(msg + " discarded: " + reason)
	case event.TypeStopRequested, event.TypeStopApplied:
		var p event.StopRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Reason)
	case event.TypeInterruptRequested, event.TypeInterruptApplied:
		var p event.InterruptRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Reason)
	case event.TypeUserApprovalRequested:
		var p event.UserApprovalRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(fmt.Sprintf("%s %d %s", p.Tool, p.ActionID, p.Reason))
	case event.TypeUserApprovalGranted:
		var p event.UserApprovalGrantedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(fmt.Sprintf("%s approved %d %s", p.Tool, p.ActionID, p.Reason))
	case event.TypeUserApprovalRejected:
		var p event.UserApprovalRejectedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(fmt.Sprintf("%s rejected %d %s", p.Tool, p.ActionID, p.Reason))
	case event.TypePermissionRequested:
		var p event.PermissionRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Target + " " + p.Tool + " " + p.Reason)
	case event.TypePermissionRejected:
		var p event.PermissionRejectedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Tool + " " + p.Reason)
	case event.TypeStatusUpdated:
		if st, ok := statusFromEvent(evt); ok {
			return strings.TrimSpace(string(st.State) + " " + st.Target)
		}
	case event.TypeActionProgress:
		var p event.ActionProgressPayload
		_ = json.Unmarshal(evt.Payload, &p)
		parts := make([]string, 0, 4)
		if p.Name != "" {
			parts = append(parts, p.Name)
		}
		if p.ActionID != 0 {
			parts = append(parts, fmt.Sprintf("action_id=%d", p.ActionID))
		}
		if p.Status != "" {
			parts = append(parts, p.Status)
		}
		if p.Summary != "" {
			parts = append(parts, p.Summary)
		}
		if p.RenderKey != "" {
			parts = append(parts, "key="+p.RenderKey)
		}
		return strings.TrimSpace(strings.Join(parts, " "))
	case event.TypeActionStart, event.TypeActionEnd:
		var p event.ActionStartPayload
		_ = json.Unmarshal(evt.Payload, &p)
		if p.Name != "" {
			return p.Name
		}
		var p2 event.ActionEndPayload
		_ = json.Unmarshal(evt.Payload, &p2)
		if p2.Name != "" {
			return p2.Name + " " + p2.Status
		}
	case event.TypeSessionInfo:
		var p event.SessionInfoPayload
		if err := json.Unmarshal(evt.Payload, &p); err == nil {
			return strings.TrimSpace(p.Text)
		}
	}
	return ""
}

func statusFromEvent(evt event.Event) (llmreply.AgentStatus, bool) {
	if evt.Type != event.TypeStatusUpdated {
		return llmreply.AgentStatus{}, false
	}
	var p event.StatusUpdatedPayload
	if err := json.Unmarshal(evt.Payload, &p); err != nil {
		return llmreply.AgentStatus{}, false
	}
	if p.Status.State == "" {
		return llmreply.AgentStatus{}, false
	}
	return p.Status, true
}

func decodeLLMMessages(raws []json.RawMessage) []llm.Message {
	if len(raws) == 0 {
		return nil
	}
	out := make([]llm.Message, 0, len(raws))
	for _, raw := range raws {
		var msg llm.Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if strings.TrimSpace(msg.Role) == "" {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func cloneMaterializationTransforms(items []llm.MaterializationTransform) []llm.MaterializationTransform {
	if len(items) == 0 {
		return nil
	}
	out := make([]llm.MaterializationTransform, len(items))
	copy(out, items)
	for i := range out {
		out[i].ToParts = content.CloneParts(items[i].ToParts)
	}
	return out
}

func totalLLMMessageSize(msgs []llm.Message) int {
	total := 0
	for _, msg := range msgs {
		total += msg.ApproxCharCount()
	}
	return total
}

func formatLLMPrompt(msgs []llm.Message) string {
	if len(msgs) == 0 {
		return "(empty prompt)"
	}
	var b strings.Builder
	for i, msg := range msgs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("[")
		b.WriteString(strings.TrimSpace(msg.Role))
		b.WriteString("]\n")
		b.WriteString(strings.TrimSpace(msg.Summary()))
	}
	return b.String()
}

func formatLLMCallMeta(call LLMCallSnapshot) string {
	var b strings.Builder
	b.WriteString("session_id: ")
	b.WriteString(strconv.FormatUint(uint64(call.SessionID), 10))
	if strings.TrimSpace(call.RequestID) != "" {
		b.WriteString("\nrequest_id: ")
		b.WriteString(strings.TrimSpace(call.RequestID))
	}
	if strings.TrimSpace(call.Provider) != "" || strings.TrimSpace(call.Model) != "" {
		b.WriteString("\nmodel: ")
		if strings.TrimSpace(call.Provider) != "" {
			b.WriteString(strings.TrimSpace(call.Provider))
			if strings.TrimSpace(call.Model) != "" {
				b.WriteString("/")
			}
		}
		b.WriteString(strings.TrimSpace(call.Model))
	}
	if call.TotalTokens > 0 {
		b.WriteString("\ntotal_tokens: ")
		b.WriteString(strconv.Itoa(call.TotalTokens))
	}
	if call.PromptTokens > 0 {
		b.WriteString("\nprompt_tokens: ")
		b.WriteString(strconv.Itoa(call.PromptTokens))
	}
	if call.OutputTokens > 0 {
		b.WriteString("\noutput_tokens: ")
		b.WriteString(strconv.Itoa(call.OutputTokens))
	}
	if call.TotalTokens == 0 {
		b.WriteString("\nsize: ")
		b.WriteString(fmt.Sprintf("%.2fKB", float32(call.PromptSize+call.ResponseSize)/1024))
	}
	if strings.TrimSpace(call.FinishReason) != "" {
		b.WriteString("\nfinish_reason: ")
		b.WriteString(strings.TrimSpace(call.FinishReason))
	}
	if strings.TrimSpace(call.FailedReason) != "" {
		b.WriteString("\nfailed_reason: ")
		b.WriteString(strings.TrimSpace(call.FailedReason))
	}
	if strings.TrimSpace(call.MaterializationKey) != "" {
		b.WriteString("\nmaterialization_key: ")
		b.WriteString(strings.TrimSpace(call.MaterializationKey))
	}
	if len(call.ReplyAnomaly) > 0 {
		b.WriteString("\nreply_status: abnormal")
		b.WriteString("\nreply_anomalies:")
		for _, item := range call.ReplyAnomaly {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			b.WriteString("\n- ")
			b.WriteString(item)
		}
	}
	if len(call.Transforms) > 0 {
		b.WriteString("\ntransforms:")
		for _, item := range call.Transforms {
			summary := strings.TrimSpace(content.PartsSummary(item.ToParts))
			if summary == "" {
				summary = "(empty)"
			}
			b.WriteString("\n- message ")
			b.WriteString(strconv.Itoa(item.MessageIndex))
			b.WriteString(" part ")
			b.WriteString(strconv.Itoa(item.PartIndex))
			b.WriteString(": ")
			b.WriteString(string(item.FromType))
			b.WriteString(" -> ")
			b.WriteString(summary)
			if reason := strings.TrimSpace(item.Reason); reason != "" {
				b.WriteString(" | ")
				b.WriteString(reason)
			}
		}
	}
	if len(call.CanonicalMessages) > 0 {
		b.WriteString("\n\ncanonical_prompt:\n")
		b.WriteString(formatLLMPrompt(call.CanonicalMessages))
	}
	if len(call.Messages) > 0 {
		b.WriteString("\n\neffective_prompt:\n")
		b.WriteString(formatLLMPrompt(call.Messages))
	}
	return b.String()
}

func formatLLMCallSummary(call LLMCallSnapshot) string {
	text := ""
	if call.TotalTokens > 0 {
		text = fmt.Sprintf("tokens=%d", call.TotalTokens)
	} else {
		text = fmt.Sprintf("size=%fKB", float32(call.PromptSize+call.ResponseSize)/1024)
	}
	if len(call.ReplyAnomaly) > 0 {
		return "abnormal | " + text
	}
	return text
}

func firstNonEmptyLine(text string) string {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

type applyPatchCmdLogResult struct {
	Path          string
	PathExists    bool
	Applied       bool
	LastMatchLine int
	Err           string
}

func summarizeApplyPatchProgressForCmdLog(ts time.Time, sid session.ID, pld event.ActionProgressPayload) []CmdLogEntry {
	results := applyPatchCmdLogResultsFromAny(pld.Output["results"])
	if len(results) > 0 {
		return summarizeApplyPatchResultEntries(ts, sid, pld, results)
	}
	files := stringSliceFromAny(pld.Output["files"])
	diff, _ := pld.Output["diff"].(string)
	text := strings.TrimSpace(pld.Summary)
	switch len(files) {
	case 0:
		if text == "" {
			text = "apply_patch completed"
		}
	case 1:
		text = "apply_patch: " + files[0]
	default:
		text = fmt.Sprintf("apply_patch: %d files: %s", len(files), strings.Join(files, ", "))
	}

	var detail strings.Builder
	if len(files) > 0 {
		detail.WriteString("Modified files:\n")
		for _, file := range files {
			detail.WriteString("- ")
			detail.WriteString(file)
			detail.WriteByte('\n')
		}
	}
	diff = strings.TrimSpace(diff)
	if diff != "" {
		if detail.Len() > 0 {
			detail.WriteString("\n")
		}
		detail.WriteString("Diff:\n")
		detail.WriteString(diff)
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	kind := CmdLogOK
	if strings.EqualFold(strings.TrimSpace(pld.Status), "errored") || strings.EqualFold(strings.TrimSpace(pld.Status), "timed_out") || strings.EqualFold(strings.TrimSpace(pld.Status), "cancelled") {
		kind = CmdLogError
		if summaryLine := firstNonEmptyLine(pld.Summary); summaryLine != "" {
			text = "apply_patch: " + summaryLine
		}
		if detail.Len() == 0 {
			detail.WriteString(strings.TrimSpace(pld.Summary))
		}
	}
	return []CmdLogEntry{{
		TS:     ts,
		Kind:   kind,
		SID:    sid,
		Text:   text,
		Detail: strings.TrimSpace(detail.String()),
	}}
}

func summarizeApplyPatchResultEntries(ts time.Time, sid session.ID, pld event.ActionProgressPayload, results []applyPatchCmdLogResult) []CmdLogEntry {
	diffsByPath := applyPatchDiffsByPath(pld.Output["diff"])
	entries := make([]CmdLogEntry, 0, len(results))
	for idx, result := range results {
		path := strings.TrimSpace(result.Path)
		if path == "" {
			path = "(unknown path)"
		}
		kind := CmdLogOK
		if !result.Applied || strings.TrimSpace(result.Err) != "" {
			kind = CmdLogError
		}
		text := "apply_patch: " + path
		if kind == CmdLogError {
			text += " failed"
		}
		var detail strings.Builder
		detail.WriteString("Path existed before patch: ")
		if result.PathExists {
			detail.WriteString("yes")
		} else {
			detail.WriteString("no")
		}
		detail.WriteByte('\n')
		if result.LastMatchLine > 0 {
			detail.WriteString("Last matched line: ")
			detail.WriteString(strconv.Itoa(result.LastMatchLine))
			detail.WriteByte('\n')
		}
		errText := strings.TrimSpace(result.Err)
		if errText == "" && kind == CmdLogError {
			errText = strings.TrimSpace(pld.Summary)
		}
		if errText != "" {
			detail.WriteString("Error:\n")
			detail.WriteString(errText)
		}
		if patchText := strings.TrimSpace(diffsByPath[path]); patchText != "" {
			if detail.Len() > 0 {
				detail.WriteString("\n\n")
			}
			detail.WriteString("Patch:\n")
			detail.WriteString(patchText)
		}
		entries = append(entries, CmdLogEntry{
			TS:     ts,
			Kind:   kind,
			Key:    fmt.Sprintf("apply_patch:%d:%d:%s", pld.ActionID, idx, path),
			SID:    sid,
			Text:   text,
			Detail: strings.TrimSpace(detail.String()),
		})
	}
	return entries
}

func summarizeCodeMoveProgressForCmdLog(ts time.Time, sid session.ID, pld event.ActionProgressPayload) (CmdLogEntry, bool) {
	output := pld.Output
	fromPath := strings.TrimSpace(firstNonEmptyStringFromAny(
		output["from_path"],
		output["from"],
	))
	toPath := strings.TrimSpace(firstNonEmptyStringFromAny(
		output["to_path"],
		output["to"],
	))

	text := ""
	switch {
	case fromPath != "" && toPath != "":
		text = "code.move: " + fromPath + " -> " + toPath
	case fromPath != "":
		text = "code.move: " + fromPath
	case toPath != "":
		text = "code.move: " + toPath
	default:
		text = strings.TrimSpace(pld.Summary)
	}
	if strings.TrimSpace(text) == "" {
		return CmdLogEntry{}, false
	}

	detail := strings.TrimSpace(firstNonEmptyStringFromAny(output["display"]))
	if detail == "" {
		var b strings.Builder
		fromAbs := strings.TrimSpace(firstNonEmptyStringFromAny(output["from_path_abs"]))
		toAbs := strings.TrimSpace(firstNonEmptyStringFromAny(output["to_path_abs"]))
		if fromAbs != "" {
			b.WriteString("from:\n")
			b.WriteString(fromAbs)
		}
		if toAbs != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString("to:\n")
			b.WriteString(toAbs)
		}
		if b.Len() == 0 {
			b.WriteString(strings.TrimSpace(pld.Summary))
		}
		detail = strings.TrimSpace(b.String())
	}

	kind := CmdLogOK
	status := strings.TrimSpace(pld.Status)
	if strings.EqualFold(status, "errored") || strings.EqualFold(status, "timed_out") || strings.EqualFold(status, "cancelled") {
		kind = CmdLogError
		if summaryLine := firstNonEmptyLine(pld.Summary); summaryLine != "" {
			text = "code.move: " + summaryLine
		}
		if detail == "" {
			detail = strings.TrimSpace(pld.Summary)
		}
	}

	return CmdLogEntry{
		TS:     ts,
		Kind:   kind,
		Key:    fmt.Sprintf("code_move:%d", pld.ActionID),
		SID:    sid,
		Text:   text,
		Detail: detail,
	}, true
}

func isCodeTranscodeProgress(pld event.ActionProgressPayload) bool {
	name := strings.TrimSpace(pld.Name)
	if strings.EqualFold(name, "code_transcode") {
		return true
	}
	if !strings.EqualFold(strings.TrimSpace(pld.Kind), string(action.KindCodeWrite)) {
		return false
	}
	output := pld.Output
	if strings.TrimSpace(firstNonEmptyStringFromAny(output["encoding"], output["target_encoding"])) != "" {
		return true
	}
	summary := strings.TrimSpace(pld.Summary)
	return strings.HasPrefix(strings.ToLower(summary), "code.transcode")
}

func summarizeCodeTranscodeProgressForCmdLog(ts time.Time, sid session.ID, pld event.ActionProgressPayload) (CmdLogEntry, bool) {
	output := pld.Output
	path := strings.TrimSpace(firstNonEmptyStringFromAny(
		output["path"],
		output["file_path"],
	))
	encoding := strings.TrimSpace(firstNonEmptyStringFromAny(
		output["encoding"],
		output["target_encoding"],
	))
	changed := boolFromAny(output["changed"])

	text := ""
	switch {
	case path != "" && encoding != "":
		text = "code.transcode: " + path + " -> " + encoding
	case path != "":
		text = "code.transcode: " + path
	case encoding != "":
		text = "code.transcode: " + encoding
	default:
		text = strings.TrimSpace(pld.Summary)
	}
	if strings.TrimSpace(text) == "" {
		return CmdLogEntry{}, false
	}

	var detailParts []string
	if path != "" {
		detailParts = append(detailParts, "path:\n"+path)
	}
	if encoding != "" {
		detailParts = append(detailParts, "encoding:\n"+encoding)
	}
	if len(detailParts) > 0 {
		if changed {
			detailParts = append(detailParts, "changed:\nyes")
		} else {
			detailParts = append(detailParts, "changed:\nno")
		}
	}
	detail := strings.Join(detailParts, "\n\n")
	if strings.TrimSpace(detail) == "" {
		detail = strings.TrimSpace(firstNonEmptyStringFromAny(output["display"]))
	}
	if strings.TrimSpace(detail) == "" {
		detail = strings.TrimSpace(pld.Summary)
	}

	kind := CmdLogOK
	status := strings.TrimSpace(pld.Status)
	if strings.EqualFold(status, "errored") || strings.EqualFold(status, "timed_out") || strings.EqualFold(status, "cancelled") {
		kind = CmdLogError
		if summaryLine := firstNonEmptyLine(pld.Summary); summaryLine != "" {
			text = "code.transcode: " + summaryLine
		}
		if strings.TrimSpace(detail) == "" {
			detail = strings.TrimSpace(pld.Summary)
		}
	}

	return CmdLogEntry{
		TS:     ts,
		Kind:   kind,
		Key:    fmt.Sprintf("code_transcode:%d", pld.ActionID),
		SID:    sid,
		Text:   text,
		Detail: detail,
	}, true
}

func applyPatchCmdLogResultsFromAny(raw any) []applyPatchCmdLogResult {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	results := make([]applyPatchCmdLogResult, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		path, _ := m["path"].(string)
		errText, _ := m["err"].(string)
		results = append(results, applyPatchCmdLogResult{
			Path:       strings.TrimSpace(path),
			PathExists: boolFromAny(m["path_exists"]),
			Applied:    strings.TrimSpace(errText) == "",
			Err:        strings.TrimSpace(errText),
		})
	}
	return results
}

func applyPatchDiffsByPath(raw any) map[string]string {
	diff, _ := raw.(string)
	diff = strings.TrimSpace(diff)
	if diff == "" {
		return nil
	}
	doc, err := tool.ParseApplyPatchDocument(diff)
	if err != nil {
		return nil
	}
	blocksByPath := map[string][]string{}
	for _, op := range doc.Ops {
		path := strings.TrimSpace(op.Path)
		if path == "" {
			continue
		}
		blocksByPath[path] = append(blocksByPath[path], renderApplyPatchOp(op))
	}
	if len(blocksByPath) == 0 {
		return nil
	}
	out := make(map[string]string, len(blocksByPath))
	for path, blocks := range blocksByPath {
		var b strings.Builder
		b.WriteString("*** Begin Patch\n")
		for i, block := range blocks {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(strings.TrimRight(block, "\n"))
			b.WriteByte('\n')
		}
		b.WriteString("*** End Patch")
		out[path] = b.String()
	}
	return out
}

func renderApplyPatchOp(op tool.PatchOp) string {
	var b strings.Builder
	switch op.Kind {
	case tool.PatchOpAdd:
		b.WriteString("*** Add File: ")
		b.WriteString(op.Path)
		b.WriteByte('\n')
		for _, line := range op.Add {
			b.WriteByte('+')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	case tool.PatchOpDelete:
		b.WriteString("*** Delete File: ")
		b.WriteString(op.Path)
		b.WriteByte('\n')
	case tool.PatchOpUpdate:
		b.WriteString("*** Update File: ")
		b.WriteString(op.Path)
		b.WriteByte('\n')
		if moveTo := strings.TrimSpace(op.MoveTo); moveTo != "" {
			b.WriteString("*** Move to: ")
			b.WriteString(moveTo)
			b.WriteByte('\n')
		}
		for _, hunk := range op.Hunks {
			b.WriteString("@@\n")
			for _, line := range hunk.Lines {
				b.WriteByte(line.Kind)
				b.WriteString(line.Text)
				b.WriteByte('\n')
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func boolFromAny(raw any) bool {
	value, _ := raw.(bool)
	return value
}

func intFromAny(raw any) int {
	switch value := raw.(type) {
	case int:
		return value
	case int32:
		return int(value)
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}

func stringSliceFromAny(raw any) []string {
	switch items := raw.(type) {
	case []string:
		out := make([]string, 0, len(items))
		for _, item := range items {
			item = strings.TrimSpace(item)
			if item != "" {
				out = append(out, item)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			text, _ := item.(string)
			text = strings.TrimSpace(text)
			if text != "" {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func formatLLMReplyForDisplay(text string) string {
	return strings.TrimSpace(text)
}

func analyzeLLMReplyAnomalies(text string) []string {
	normalized := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	if normalized == "" {
		return []string{"empty LLM response"}
	}

	protocol := detectLLMReplyProtocol(normalized)
	anomalies := make([]string, 0, 4)
	accepted, err := llmreply.AcceptedReplyText(protocol, normalized)
	if err != nil {
		return []string{err.Error()}
	}
	if protocol == llmreply.ProtocolXMLReply && accepted != normalized {
		anomalies = append(anomalies, "extra content outside the first <reply>...</reply> block was ignored")
	}
	parsed := llmreply.ParseLLMReply(protocol, accepted)
	for _, item := range parsed.ParseErrors {
		item = normalizeReplyAnomaly(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		anomalies = append(anomalies, item)
	}
	return anomalies
}

func detectLLMReplyProtocol(text string) llmreply.Protocol {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "{") {
		return llmreply.ProtocolResponsesJSON
	}
	return llmreply.ProtocolXMLReply
}

func normalizeReplyAnomaly(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	for _, field := range []string{"state", "target", "speak", "script"} {
		openTag := "<" + field + ">"
		closeTag := "</" + field + ">"
		if text == fmt.Sprintf("status: missing `%s` opening tag", openTag) ||
			text == fmt.Sprintf("status: missing `%s` closing tag", closeTag) ||
			text == fmt.Sprintf("%s: missing `%s` opening tag", field, openTag) ||
			text == fmt.Sprintf("%s: missing `%s` closing tag", field, closeTag) {
			prefix := text[:strings.Index(text, ":")+1]
			return prefix + " missing required `" + openTag + "..." + closeTag + "` block"
		}
	}
	return text
}

func terminalPreviewCmdLogEntry(ts time.Time, sid session.ID, pld event.ActionProgressPayload) (CmdLogEntry, bool) {
	if !strings.EqualFold(strings.TrimSpace(pld.Kind), string(action.KindTerminal)) && !strings.EqualFold(strings.TrimSpace(pld.Name), "terminal") {
		return CmdLogEntry{}, false
	}
	output := pld.Output
	if !strings.EqualFold(strings.TrimSpace(firstNonEmptyStringFromAny(output["preview_kind"])), "terminal_request") {
		return CmdLogEntry{}, false
	}
	cmdline := strings.TrimSpace(firstNonEmptyStringFromAny(output["command_line"]))
	if cmdline == "" {
		cmdline = strings.TrimSpace(pld.Summary)
	}
	if cmdline == "" {
		return CmdLogEntry{}, false
	}
	return CmdLogEntry{
		TS:     ts,
		Kind:   CmdLogAction,
		Key:    fmt.Sprintf("terminal-preview:%d", pld.ActionID),
		SID:    sid,
		Text:   cmdline,
		Detail: strings.TrimSpace(pld.Display),
	}, true
}

func appendRing[T any](buf []T, v T, max int) []T {
	if max <= 0 {
		return buf
	}
	if len(buf) < max {
		return append(buf, v)
	}
	copy(buf[0:], buf[1:])
	buf[len(buf)-1] = v
	return buf
}

func appendUnique(xs []session.ID, v session.ID) []session.ID {
	for _, x := range xs {
		if x == v {
			return xs
		}
	}
	return append(xs, v)
}

func cloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func decodeRequestedScope(raw any) session.Scope {
	if raw == nil {
		return session.Scope{}
	}
	var scope session.Scope
	data, err := json.Marshal(raw)
	if err != nil {
		return session.Scope{}
	}
	if err := json.Unmarshal(data, &scope); err != nil {
		return session.Scope{}
	}
	return scope
}

func summarizeApprovalInput(toolName string, input map[string]any) string {
	toolName = strings.TrimSpace(strings.ToLower(toolName))
	switch toolName {
	case "terminal":
		pid, _ := numberToIntLike(input["pid"])
		text, _ := input["content"].(string)
		text = compactSnippet(text, 140)
		if pid > 0 && text != "" {
			return fmt.Sprintf("execute in pid=%d: %s", pid, strconv.Quote(text))
		}
		if pid > 0 {
			return fmt.Sprintf("execute in pid=%d", pid)
		}
		terminalType, _ := input["terminal_type"].(string)
		terminalType = strings.TrimSpace(terminalType)
		if terminalType != "" && text != "" {
			return fmt.Sprintf("new %s: %s", terminalType, strconv.Quote(text))
		}
		if terminalType != "" {
			return "new terminal " + terminalType
		}
		if text != "" {
			return strconv.Quote(text)
		}
		return "terminal execution"
	case "filesystem":
		method, _ := input["method"].(string)
		path, _ := input["path"].(string)
		method = strings.TrimSpace(method)
		path = strings.TrimSpace(path)
		if method != "" && path != "" {
			return method + " " + path
		}
		if method != "" {
			return method
		}
	case "code_move":
		from, _ := input["from"].(string)
		to, _ := input["to"].(string)
		if strings.TrimSpace(from) == "" {
			from, _ = input["from_path"].(string)
		}
		if strings.TrimSpace(to) == "" {
			to, _ = input["to_path"].(string)
		}
		from = strings.TrimSpace(from)
		to = strings.TrimSpace(to)
		if from == "" && to == "" {
			targets := stringSliceFromAny(input["targets"])
			if len(targets) >= 2 {
				from = strings.TrimSpace(targets[0])
				to = strings.TrimSpace(targets[1])
			}
		}
		switch {
		case from != "" && to != "":
			return "from: " + from + "\n  to: " + to
		case from != "":
			return "from: " + from
		case to != "":
			return "to: " + to
		}
	case "web":
		rawURL, _ := input["url"].(string)
		rawURL = strings.TrimSpace(rawURL)
		if rawURL != "" {
			return "url: " + rawURL
		}
		query, _ := input["query"].(string)
		query = strings.TrimSpace(query)
		if query != "" {
			return "query: " + strconv.Quote(query)
		}
	}
	if len(input) == 0 {
		return ""
	}
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, compactSnippet(fmt.Sprint(input[k]), 48)))
	}
	return strings.Join(parts, ", ")
}

func compactSnippet(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if max <= 0 || len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func numberToIntLike(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case uint64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func formatUint64Key(id uint64) string {
	if id == 0 {
		return ""
	}
	return fmt.Sprintf("%d", id)
}

func firstNonEmptyStringFromAny(values ...any) string {
	for _, value := range values {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}
