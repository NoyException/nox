package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/log"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
	"github.com/nox/internal/nox/state"
	"github.com/nox/internal/nox/store"
)

type Runtime struct {
	mu        sync.Mutex
	persistMu sync.Mutex
	gateMu    sync.RWMutex

	rootCtx          context.Context
	rootCancel       context.CancelFunc
	shutdownPrepared bool
	closeOnce        sync.Once
	closeErr         error

	store       *store.MemStore
	bus         *EventBus
	scheduler   *Scheduler
	state       *state.Backend
	tools       *tool.Registry
	toolCleanup func()
	agentConfig noxconfig.Agent

	actions protocol.Engine
	nextSID session.ID
	nextAID agent.AgentID

	agents              map[agent.AgentID]context.CancelFunc
	agentObjs           map[agent.AgentID]agent.MicroAgent
	agentStatuses       map[session.ID]llmreply.AgentStatus
	agentSafePoints     map[session.ID]bool
	stopReasons         map[session.ID]string
	interruptReasons    map[session.ID]string
	pendingResumeInputs map[session.ID]int
	runningAgents       int

	llms               *llm.Registry
	syncProviders      func() (*llm.Registry, error)
	llmDefaultProvName string
	llmDefaultProvType llm.ProviderType
	llmDefaultModel    string
	llmStream          bool
	sessionProviders   map[session.ID]sessionLLMConfig
	sessionLastInputAt map[session.ID]time.Time

	historyCompressionTriggerTokenBudget int
	historyCompressionTargetTokenBudget  int

	replayNoLLM bool
	llmReplay   map[string]event.LLMRespondedPayload
	llmReqMu    sync.Mutex
	llmReqs     map[session.ID]map[string]context.CancelFunc

	// permission queue (serial arbitration). Minimal MVP: FIFO.
	permMu                   sync.Mutex
	permQueue                []permissionRequest
	visibleApprovalBySession map[session.ID]uint64

	actionSubs       []chan log.Entry
	controlEventSubs []chan event.Event
	sessionEventSubs map[session.ID][]chan event.Event
	pers             *persist.SessionStore
	lazy             *sessionLazyLoader
	gateState        runtimeGateState
}

type runtimeGateState uint8

const (
	runtimeGateOpen runtimeGateState = iota
	runtimeGateClosing
	runtimeGateClosed
)

var (
	errRuntimeClosing = errors.New("runtime is exiting")
	errRuntimeClosed  = errors.New("runtime is closed")
)

type sessionLazyLoader struct {
	store *persist.SessionStore
}

func newSessionLazyLoader(store *persist.SessionStore) *sessionLazyLoader {
	if store == nil {
		return nil
	}
	return &sessionLazyLoader{store: store}
}

func (l *sessionLazyLoader) SessionEvents(sid session.ID) ([]event.Event, error) {
	if l == nil || sid == 0 {
		return nil, nil
	}
	return l.store.ReadSessionEvents(sid)
}

func (l *sessionLazyLoader) AllEvents() ([]event.Event, error) {
	if l == nil {
		return nil, nil
	}
	return l.store.ReadAllEvents()
}

type sessionLLMConfig struct {
	ProviderName string
	ProviderType llm.ProviderType
	Model        string
}

type runtimeSessionSnapshot struct {
	SessionID             session.ID
	AgentID               agent.AgentID
	Lifecycle             session.Status
	Status                llmreply.AgentStatus
	HasAgentBinding       bool
	HasLiveAgent          bool
	AgentBlocked          bool
	AgentExitParked       bool
	AgentSafePoint        bool
	HasPendingApproval    bool
	HasPendingResumeInput bool
	StopRequested         bool
	InterruptRequested    bool
}

func runtimeControlTransitionReady(status session.Status, requested bool, agentSafePoint bool, hasPendingApproval bool) bool {
	if !requested || !agentSafePoint || hasPendingApproval {
		return false
	}
	switch status {
	case session.StatusStopping, session.StatusInterrupting:
		return true
	default:
		return false
	}
}

func (s runtimeSessionSnapshot) controlTransitionReady(status session.Status) bool {
	switch status {
	case session.StatusStopping:
		return runtimeControlTransitionReady(status, s.StopRequested, s.AgentSafePoint, s.HasPendingApproval)
	case session.StatusInterrupting:
		return runtimeControlTransitionReady(status, s.InterruptRequested, s.AgentSafePoint, s.HasPendingApproval)
	default:
		return false
	}
}

func (s runtimeSessionSnapshot) exitReady() bool {
	switch s.Lifecycle {
	case session.StatusPending, session.StatusFinished:
		return true
	}
	if !s.HasLiveAgent {
		return true
	}
	return s.AgentExitParked
}

func (s runtimeSessionSnapshot) exitBlockReason() string {
	if !s.HasLiveAgent || s.AgentExitParked {
		return ""
	}
	switch s.Lifecycle {
	case session.StatusStopping:
		return "session is still stopping toward an exit park"
	case session.StatusInterrupting:
		return "session is still interrupting toward an exit park"
	}
	if s.HasPendingApproval {
		return "session still has pending approval work"
	}
	if s.HasPendingResumeInput {
		return "session still has queued input that could resume later"
	}
	if reason := strings.TrimSpace(s.Status.Target); reason != "" {
		return reason
	}
	return "agent not at safe point"
}

func (s runtimeSessionSnapshot) canTryParkNow() bool {
	if !s.HasLiveAgent {
		return false
	}
	switch s.Lifecycle {
	case session.StatusStopping, session.StatusInterrupting:
		return false
	}
	if s.HasPendingApproval || s.HasPendingResumeInput || !s.AgentSafePoint {
		return false
	}
	switch s.Status.State {
	case "", llmreply.StateIdle, llmreply.StateRequestDecision, llmreply.StateFinished:
		return true
	default:
		return false
	}
}

func runtimeSessionIsDescendant(sid session.ID, root session.ID, parents map[session.ID]session.ID) bool {
	if sid == 0 || root == 0 || sid == root {
		return sid == root
	}
	seen := map[session.ID]struct{}{}
	current := sid
	for current != 0 {
		parent, ok := parents[current]
		if !ok || parent == 0 {
			return false
		}
		if parent == root {
			return true
		}
		if _, dup := seen[parent]; dup {
			return false
		}
		seen[parent] = struct{}{}
		current = parent
	}
	return false
}

func (r *Runtime) collectRuntimeSessionSnapshots() []runtimeSessionSnapshot {
	if r == nil || r.store == nil || r.store.Graph == nil {
		return nil
	}

	r.mu.Lock()
	items := make([]runtimeSessionSnapshot, 0, len(r.store.Graph.Sessions))
	parents := make(map[session.ID]session.ID, len(r.store.Graph.Sessions))
	liveAgentObjs := make(map[session.ID]agent.MicroAgent, len(r.store.Graph.Sessions))
	for sid, sess := range r.store.Graph.Sessions {
		if sess == nil {
			continue
		}
		item := runtimeSessionSnapshot{
			SessionID:             sid,
			Lifecycle:             sess.Status,
			Status:                r.agentStatuses[sid],
			StopRequested:         r.stopReasons[sid] != "",
			InterruptRequested:    r.interruptReasons[sid] != "",
			HasPendingResumeInput: r.pendingResumeInputs[sid] > 0,
			AgentSafePoint:        true,
		}
		if sess.Parent != nil {
			parents[sid] = *sess.Parent
		}
		if aid, ok := r.store.AgentForSession(sid); ok && aid != 0 {
			item.AgentID = aid
			item.HasAgentBinding = true
			_, hasCancel := r.agents[aid]
			agentObj, hasObj := r.agentObjs[aid]
			item.HasLiveAgent = hasCancel || hasObj
			if item.HasLiveAgent {
				item.AgentSafePoint = r.agentSafePoints[sid]
				if hasObj {
					liveAgentObjs[sid] = agentObj
				}
			}
		}
		items = append(items, item)
	}
	r.mu.Unlock()

	for i := range items {
		if agentObj, ok := liveAgentObjs[items[i].SessionID]; ok && agentObj != nil {
			if a, ok := agentObj.(*agent.Agent); ok {
				control := a.ControlState()
				items[i].Status = control.Status
				items[i].AgentBlocked = control.Blocked
				items[i].AgentSafePoint = control.SafePoint
				items[i].AgentExitParked = control.ExitParked
				if published, ok := r.agentStatuses[items[i].SessionID]; ok && (published.State == llmreply.StateWorking || !r.agentSafePoints[items[i].SessionID]) {
					items[i].Status = published
				}
				if publishedSafe, ok := r.agentSafePoints[items[i].SessionID]; ok && !publishedSafe {
					items[i].AgentSafePoint = false
				}
				continue
			}
			items[i].AgentExitParked = agentObj.ExitParked()
		}
	}

	r.permMu.Lock()
	approvalSessions := make(map[session.ID]struct{}, len(r.permQueue))
	for _, q := range r.permQueue {
		if q.SessionID != 0 {
			approvalSessions[q.SessionID] = struct{}{}
		}
	}
	r.permMu.Unlock()

	for i := range items {
		for approvalSID := range approvalSessions {
			if runtimeSessionIsDescendant(approvalSID, items[i].SessionID, parents) {
				items[i].HasPendingApproval = true
				break
			}
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].SessionID < items[j].SessionID })
	return items
}

func (r *Runtime) stabilizeControlTransitions(ctx context.Context) error {
	for _, item := range r.collectRuntimeSessionSnapshots() {
		switch item.Lifecycle {
		case session.StatusStopping:
			if item.controlTransitionReady(session.StatusStopping) {
				if err := r.finalizeControlTransition(ctx, item.SessionID, item.AgentID, session.StatusStopping); err != nil {
					return err
				}
			}
		case session.StatusInterrupting:
			if item.controlTransitionReady(session.StatusInterrupting) {
				if err := r.finalizeControlTransition(ctx, item.SessionID, item.AgentID, session.StatusInterrupting); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func controlRejectReason(prefix string, reason string) string {
	prefix = strings.TrimSpace(prefix)
	reason = strings.TrimSpace(reason)
	switch {
	case prefix == "" && reason == "":
		return ""
	case reason == "":
		return prefix
	case prefix == "":
		return reason
	default:
		return prefix + ": " + reason
	}
}

func (r *Runtime) sessionStatus(sid session.ID) (session.Status, bool) {
	if r == nil || r.store == nil || r.store.Graph == nil || sid == 0 {
		return "", false
	}
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return "", false
	}
	return sess.Status, true
}

func (r *Runtime) transitionSessionStatus(ctx context.Context, sid session.ID, aid agent.AgentID, to session.Status) error {
	if r == nil || sid == 0 || to == "" {
		return nil
	}
	current, ok := r.sessionStatus(sid)
	if !ok || current == to {
		return nil
	}
	_, err := r.emit(ctx, event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{
		From: string(current),
		To:   string(to),
	})
	return err
}

func (r *Runtime) controlTransitionReadyLocked(sid session.ID, status session.Status) bool {
	if r == nil || r.store == nil || sid == 0 {
		return false
	}
	switch status {
	case session.StatusStopping, session.StatusInterrupting:
	default:
		return false
	}
	aid, ok := r.store.AgentForSession(sid)
	if !ok || aid == 0 {
		return runtimeControlTransitionReady(status, true, true, false)
	}
	_, hasCancel := r.agents[aid]
	obj, hasObj := r.agentObjs[aid]
	agentSafePoint := (!hasCancel && !hasObj) || r.agentSafePoints[sid]
	if hasObj {
		if a, ok := obj.(*agent.Agent); ok {
			agentSafePoint = a.ControlState().SafePoint
		}
	}
	requested := false
	switch status {
	case session.StatusStopping:
		_, requested = r.stopReasons[sid]
	case session.StatusInterrupting:
		_, requested = r.interruptReasons[sid]
	}
	return runtimeControlTransitionReady(status, requested, agentSafePoint, false)
}

func (r *Runtime) finalizeControlTransition(ctx context.Context, sid session.ID, aid agent.AgentID, status session.Status) error {
	if r == nil || sid == 0 {
		return nil
	}
	var (
		ready  bool
		reason string
	)
	r.mu.Lock()
	ready = r.controlTransitionReadyLocked(sid, status)
	if !ready {
		r.mu.Unlock()
		return nil
	}
	switch status {
	case session.StatusStopping:
		var ok bool
		reason, ok = r.stopReasons[sid]
		if !ok {
			r.mu.Unlock()
			return nil
		}
		delete(r.stopReasons, sid)
	case session.StatusInterrupting:
		var ok bool
		reason, ok = r.interruptReasons[sid]
		if !ok {
			r.mu.Unlock()
			return nil
		}
		delete(r.interruptReasons, sid)
	}
	r.mu.Unlock()

	if err := r.transitionSessionStatus(ctx, sid, aid, session.StatusAborted); err != nil {
		return err
	}
	switch status {
	case session.StatusStopping:
		_, err := r.emit(ctx, event.TypeStopApplied, "runtime", &sid, &aid, event.StopRequestedPayload{Reason: reason})
		return err
	case session.StatusInterrupting:
		payload := event.InterruptRequestedPayload{Reason: reason}
		_, err := r.emit(ctx, event.TypeInterruptApplied, "runtime", &sid, &aid, payload)
		if err == nil && aid != 0 {
			r.bus.Deliver(aid, event.Event{Type: event.TypeInterruptApplied, Payload: event.MustMarshalPayload(payload)})
		}
		return err
	default:
		return nil
	}
}

func (r *Runtime) finalizeSessionControlState(ctx context.Context, sid session.ID, aid agent.AgentID) error {
	status, ok := r.sessionStatus(sid)
	if !ok {
		return nil
	}
	switch status {
	case session.StatusStopping, session.StatusInterrupting:
		return r.finalizeControlTransition(ctx, sid, aid, status)
	default:
		return nil
	}
}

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

func (r *Runtime) WorkspaceRoot() string {
	if r == nil {
		return ""
	}
	return r.agentConfig.WorkspaceRoot
}

func (r *Runtime) SetActionEngine(engine protocol.Engine) {
	if r == nil {
		return
	}
	r.actions = engine
}

func (r *Runtime) SyncProviders() error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	if r == nil {
		return nil
	}
	if r.syncProviders == nil {
		return fmt.Errorf("runtime: provider sync is unavailable")
	}
	reg, err := r.syncProviders()
	if err != nil {
		return err
	}
	if reg == nil {
		return fmt.Errorf("runtime: synced llm registry is nil")
	}
	r.mu.Lock()
	r.llms = reg
	if strings.TrimSpace(r.llmDefaultProvName) != "" {
		if client, ok := reg.Get(r.llmDefaultProvName); ok && client != nil {
			r.llmDefaultProvType = client.ProviderType()
		} else {
			r.llmDefaultProvType = llm.ProviderType(r.llmDefaultProvName)
		}
	}
	r.mu.Unlock()
	return nil
}

func (r *Runtime) emit(_ context.Context, typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
	evt, err := r.state.Emit(typ, actor, sid, agentID, payload)
	if err == nil {
		r.mu.Lock()
		r.applySessionOrderEventLocked(evt)
		r.mu.Unlock()
		r.publishEvent(evt)
	}
	return evt, err
}

func (r *Runtime) applySessionOrderEventLocked(evt event.Event) {
	if r == nil {
		return
	}
	if !runtimeShouldTouchSessionOrder(evt) {
		if evt.Type == event.TypeSessionDeleted {
			var pl event.SessionDeletedPayload
			if err := json.Unmarshal(evt.Payload, &pl); err == nil {
				ids := runtimeSessionDeleteIDsFromPayload(evt.SessionID, pl)
				for _, sid := range ids {
					delete(r.sessionLastInputAt, sid)
				}
			}
		}
		return
	}
	if evt.Type == event.TypeSessionDeleted {
		var pl event.SessionDeletedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err == nil {
			ids := runtimeSessionDeleteIDsFromPayload(evt.SessionID, pl)
			for _, sid := range ids {
				delete(r.sessionLastInputAt, sid)
			}
			return
		}
	}
	sid := runtimeEventSessionID(evt)
	if sid == 0 {
		return
	}
	r.setSessionLastInputAtLocked(sid, evt.TS)
}

func runtimeShouldTouchSessionOrder(evt event.Event) bool {
	switch evt.Type {
	case event.TypeSessionInputAccepted:
		return true
	default:
		return false
	}
}

func runtimeEventSessionID(evt event.Event) session.ID {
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
	return 0
}

func (r *Runtime) markSessionUserInputAccepted(ctx context.Context, sid session.ID, kind string) error {
	if r == nil || sid == 0 {
		return nil
	}
	_, err := r.emit(ctx, event.TypeSessionInputAccepted, "runtime", &sid, nil, event.SessionInputAcceptedPayload{
		Kind: strings.TrimSpace(kind),
	})
	return err
}

func (r *Runtime) setSessionLastInputAtLocked(sid session.ID, ts time.Time) {
	if r == nil || sid == 0 || ts.IsZero() {
		return
	}
	if r.sessionLastInputAt == nil {
		r.sessionLastInputAt = map[session.ID]time.Time{}
	}
	if current := r.sessionLastInputAt[sid]; current.Before(ts) {
		r.sessionLastInputAt[sid] = ts
	}
}

func runtimeSessionDeleteIDsFromPayload(evtSessionID *uint64, pl event.SessionDeletedPayload) []session.ID {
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

func (r *Runtime) emitAndDeliver(ctx context.Context, aid agent.AgentID, typ string, actor string, sid session.ID, payload any) error {
	evt, err := r.emit(ctx, typ, actor, &sid, &aid, payload)
	if err != nil {
		return err
	}
	r.bus.Deliver(aid, evt)
	return nil
}

func (r *Runtime) UpdateAgentStatus(sid session.ID, status llmreply.AgentStatus, blocked bool, safePoint bool) error {
	if r == nil {
		return nil
	}
	speech := strings.TrimSpace(status.Speech)
	status.Speech = ""
	var aid agent.AgentID
	var prev llmreply.AgentStatus
	var currentSessionStatus session.Status
	var hasSession bool
	var transitionTo session.Status
	var finalizeControlStatus session.Status
	shouldTransition := false
	adjustRunningBy := 0
	r.mu.Lock()
	if r.agentStatuses == nil {
		r.agentStatuses = map[session.ID]llmreply.AgentStatus{}
	}
	if r.agentSafePoints == nil {
		r.agentSafePoints = map[session.ID]bool{}
	}
	prev = r.agentStatuses[sid]
	r.agentStatuses[sid] = status
	r.agentSafePoints[sid] = safePoint
	if r.store != nil {
		aid, _ = r.store.AgentForSession(sid)
		if t, ok := r.store.Graph.Get(sid); ok && t != nil {
			currentSessionStatus = t.Status
			hasSession = true
		}
	}
	if prev.State != llmreply.StateFinished && status.State == llmreply.StateFinished {
		adjustRunningBy = -1
	}
	if prev.State == llmreply.StateFinished && status.State != llmreply.StateFinished {
		adjustRunningBy = 1
	}
	if hasSession {
		switch {
		case currentSessionStatus == session.StatusStopping && safePoint:
			if _, ok := r.stopReasons[sid]; !ok {
				break
			}
			finalizeControlStatus = session.StatusStopping
		case currentSessionStatus == session.StatusInterrupting && safePoint:
			if _, ok := r.interruptReasons[sid]; !ok {
				break
			}
			finalizeControlStatus = session.StatusInterrupting
		case currentSessionStatus != session.StatusAborted && status.State == llmreply.StateFinished && currentSessionStatus != session.StatusFinished:
			transitionTo = session.StatusFinished
			shouldTransition = true
		case currentSessionStatus == session.StatusFinished && prev.State == llmreply.StateFinished && status.State != llmreply.StateFinished:
			transitionTo = session.StatusRunning
			shouldTransition = true
		}
	}
	if adjustRunningBy < 0 && r.runningAgents > 0 {
		r.runningAgents--
	}
	if adjustRunningBy > 0 {
		r.runningAgents++
	}
	r.mu.Unlock()

	if shouldTransition {
		_, err := r.emit(context.Background(), event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{
			From: string(currentSessionStatus),
			To:   string(transitionTo),
		})
		if err != nil {
			return err
		}
	}
	if finalizeControlStatus != "" {
		if err := r.finalizeControlTransition(context.Background(), sid, aid, finalizeControlStatus); err != nil {
			return err
		}
	}

	_, err := r.emit(context.Background(), event.TypeStatusUpdated, "runtime", &sid, &aid, event.StatusUpdatedPayload{
		Status:    status,
		Blocked:   blocked,
		SafePoint: safePoint,
	})
	if err != nil {
		return err
	}
	if speech != "" {
		_, err = r.emit(context.Background(), event.TypeAgentSpoke, "runtime", &sid, &aid, event.AgentSpokePayload{
			Speech: speech,
		})
	}
	return err
}

func (r *Runtime) EmitAgentSpeech(sid session.ID, speech string) error {
	if r == nil {
		return nil
	}
	speech = strings.TrimSpace(speech)
	if speech == "" {
		return nil
	}
	var aid agent.AgentID
	r.mu.Lock()
	if r.store != nil {
		aid, _ = r.store.AgentForSession(sid)
	}
	r.mu.Unlock()
	_, err := r.emit(context.Background(), event.TypeAgentSpoke, "runtime", &sid, &aid, event.AgentSpokePayload{
		Speech: speech,
	})
	return err
}

func (r *Runtime) EmitSessionInfo(sid session.ID, text string) error {
	if r == nil {
		return nil
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var aid agent.AgentID
	r.mu.Lock()
	if r.store != nil {
		aid, _ = r.store.AgentForSession(sid)
	}
	r.mu.Unlock()
	_, err := r.emit(context.Background(), event.TypeSessionInfo, "runtime", &sid, &aid, event.SessionInfoPayload{
		Text: text,
	})
	return err
}

func (r *Runtime) clearAgentStatus(sid session.ID) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.agentStatuses, sid)
	delete(r.agentSafePoints, sid)
	delete(r.stopReasons, sid)
	delete(r.interruptReasons, sid)
	delete(r.pendingResumeInputs, sid)
	r.mu.Unlock()
}

func (r *Runtime) markPendingResumeInput(sid session.ID) {
	if r == nil || sid == 0 {
		return
	}
	r.mu.Lock()
	if r.pendingResumeInputs == nil {
		r.pendingResumeInputs = map[session.ID]int{}
	}
	r.pendingResumeInputs[sid]++
	r.mu.Unlock()
}

func (r *Runtime) settlePendingResumeInput(sid session.ID) {
	if r == nil || sid == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pendingResumeInputs == nil {
		return
	}
	switch n := r.pendingResumeInputs[sid]; {
	case n <= 1:
		delete(r.pendingResumeInputs, sid)
	default:
		r.pendingResumeInputs[sid] = n - 1
	}
}

func (r *Runtime) clearPendingResumeInputs(sid session.ID) {
	if r == nil || sid == 0 {
		return
	}
	r.mu.Lock()
	if r.pendingResumeInputs != nil {
		delete(r.pendingResumeInputs, sid)
	}
	r.mu.Unlock()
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

func cloneScopePaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	return append([]string(nil), paths...)
}

func sessionScopeEqual(a, b session.Scope) bool {
	if a.Perms != b.Perms || a.Network != b.Network || len(a.Paths) != len(b.Paths) {
		return false
	}
	for i := range a.Paths {
		if a.Paths[i] != b.Paths[i] {
			return false
		}
	}
	return true
}

func persistentScopeFromSupervisorGrant(current, granted session.Scope) (session.Scope, bool) {
	persistent := session.Scope{
		Paths:   cloneScopePaths(granted.Paths),
		Perms:   granted.Perms,
		Network: granted.Network,
	}
	// Network approval is always one-shot. The resumed action skips the
	// permission check once, but the session's long-lived scope stays unchanged.
	if current.Network != session.NetworkAllow && granted.Network == session.NetworkAllow {
		persistent.Network = current.Network
	}
	return persistent, !sessionScopeEqual(current, persistent)
}

func (r *Runtime) applyPersistentSupervisorGrant(ctx context.Context, sid session.ID, granted session.Scope) error {
	current, ok := r.SessionByID(sid)
	if !ok {
		return fmt.Errorf("session %d not found", sid)
	}
	persistent, changed := persistentScopeFromSupervisorGrant(current.Scope, granted)
	if !changed {
		return nil
	}
	return r.PatchSessionWithoutUserInput(ctx, sid, session.Patch{Scope: &persistent})
}

// GrantPermission resolves pending supervisor requests for (session,agent).
// Path/perms scope expansion is persisted; network approval is single-use only.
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

func (r *Runtime) ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.approveUserTool(ctx, sid, actionID, reason, true)
}

func (r *Runtime) ApproveUserToolWithoutUserInput(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return r.approveUserTool(ctx, sid, actionID, reason, false)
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

func (r *Runtime) RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.rejectUserTool(ctx, sid, actionID, reason, true)
}

func (r *Runtime) RejectUserToolWithoutUserInput(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return r.rejectUserTool(ctx, sid, actionID, reason, false)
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

type Snapshot struct {
	Seq     event.Seq
	Graph   session.Graph
	Agents  map[agent.AgentID]session.ID
	Now     time.Time
	LogPath string
}

// Snapshot returns a copy of the current in-memory state for inspection/debugging.
func (r *Runtime) Snapshot() Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Copy graph
	g := session.Graph{Sessions: map[session.ID]*session.Session{}}
	for id, t := range r.store.Graph.Sessions {
		cp := *t
		g.Sessions[id] = &cp
	}

	agents := map[agent.AgentID]session.ID{}
	for aid, sid := range r.store.Agents {
		agents[aid] = sid
	}

	logPath := ""
	if r.pers != nil {
		logPath = r.pers.RootDir()
	}
	return Snapshot{
		Seq:     r.state.Seq(),
		Graph:   g,
		Agents:  agents,
		Now:     time.Now(),
		LogPath: logPath,
	}
}

func (r *Runtime) initIDsFromStoreLocked() {
	var maxS session.ID
	for id := range r.store.Graph.Sessions {
		if id > maxS {
			maxS = id
		}
	}
	var maxA agent.AgentID
	for id := range r.store.Agents {
		if id > maxA {
			maxA = id
		}
	}
	if maxS > 0 {
		r.nextSID = maxS + 1
	}
	if maxA > 0 {
		r.nextAID = maxA + 1
	}
}

func (r *Runtime) Replay(ctx context.Context, eventsPath string) (*store.MemStore, error) {
	_ = ctx
	evts, err := replayEvents(eventsPath)
	if err != nil {
		s, lastSeq, agentStatuses, agentSafePoints, sessionProviders, sessionLastInputAt, snapErr := replaySessionSnapshot(eventsPath)
		if snapErr != nil {
			return nil, err
		}
		r.applyReplayedState(s, lastSeq, map[string]event.LLMRespondedPayload{}, agentStatuses, agentSafePoints, sessionProviders, sessionLastInputAt)
		return s, nil
	}
	if len(evts) == 0 {
		if s, lastSeq, agentStatuses, agentSafePoints, sessionProviders, sessionLastInputAt, snapErr := replaySessionSnapshot(eventsPath); snapErr == nil {
			r.applyReplayedState(s, lastSeq, map[string]event.LLMRespondedPayload{}, agentStatuses, agentSafePoints, sessionProviders, sessionLastInputAt)
			return s, nil
		}
	}

	s := store.NewMemStore()
	llmReplay := map[string]event.LLMRespondedPayload{}
	agentStatuses := map[session.ID]llmreply.AgentStatus{}
	agentSafePoints := map[session.ID]bool{}
	restoredProviders := map[session.ID]sessionLLMConfig{}
	sessionLastInputAt := map[session.ID]time.Time{}
	if _, _, _, _, snapProviders, snapLastInputAt, snapErr := replaySessionSnapshot(eventsPath); snapErr == nil {
		restoredProviders = snapProviders
		sessionLastInputAt = snapLastInputAt
	}
	var lastSeq event.Seq
	for _, e := range evts {
		if err := s.Apply(e); err != nil {
			if snap, snapLastSeq, snapAgentStatuses, snapAgentSafePoints, snapProviders, snapLastInputAt, snapErr := replaySessionSnapshot(eventsPath); snapErr == nil {
				r.applyReplayedState(snap, snapLastSeq, map[string]event.LLMRespondedPayload{}, snapAgentStatuses, snapAgentSafePoints, snapProviders, snapLastInputAt)
				return snap, nil
			}
			return nil, err
		}
		if e.Seq > lastSeq {
			lastSeq = e.Seq
		}
		if e.Type == event.TypeLLMResponded {
			var p event.LLMRespondedPayload
			if err := json.Unmarshal(e.Payload, &p); err == nil {
				if p.RequestID != "" {
					llmReplay[p.RequestID] = p
				}
			}
		}
		if e.SessionID != nil {
			sid := session.ID(*e.SessionID)
			switch e.Type {
			case event.TypeStatusUpdated:
				var p event.StatusUpdatedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil && p.Status.State != "" {
					agentStatuses[sid] = p.Status
					agentSafePoints[sid] = p.SafePoint
				}
			case event.TypeAgentExit, event.TypeSessionStatusChanged:
				delete(agentStatuses, sid)
				delete(agentSafePoints, sid)
			}
		}
		if runtimeShouldTouchSessionOrder(e) {
			if sid := runtimeEventSessionID(e); sid != 0 {
				if current := sessionLastInputAt[sid]; current.Before(e.TS) {
					sessionLastInputAt[sid] = e.TS
				}
			}
		}
		if e.Type == event.TypeSessionDeleted {
			var pl event.SessionDeletedPayload
			if err := json.Unmarshal(e.Payload, &pl); err == nil {
				for _, sid := range runtimeSessionDeleteIDsFromPayload(e.SessionID, pl) {
					delete(sessionLastInputAt, sid)
				}
			}
		}
	}

	r.applyReplayedState(s, lastSeq, llmReplay, agentStatuses, agentSafePoints, restoredProviders, sessionLastInputAt)

	return s, nil
}

func (r *Runtime) applyReplayedState(s *store.MemStore, lastSeq event.Seq, llmReplay map[string]event.LLMRespondedPayload, agentStatuses map[session.ID]llmreply.AgentStatus, agentSafePoints map[session.ID]bool, restoredProviders map[session.ID]sessionLLMConfig, sessionLastInputAt map[session.ID]time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.store = s
	r.state.SetStore(s)
	r.state.SetSeq(lastSeq)
	r.initIDsFromStoreLocked()
	r.replayNoLLM = true
	r.llmReplay = llmReplay
	r.agentStatuses = agentStatuses
	r.agentSafePoints = make(map[session.ID]bool, len(agentSafePoints))
	r.pendingResumeInputs = map[session.ID]int{}
	for sid, safePoint := range agentSafePoints {
		r.agentSafePoints[sid] = safePoint
	}
	r.sessionProviders = r.restoreSessionProvidersLocked(s, restoredProviders)
	r.sessionLastInputAt = make(map[session.ID]time.Time, len(sessionLastInputAt))
	for sid, ts := range sessionLastInputAt {
		r.sessionLastInputAt[sid] = ts
	}
}

func replaySessionSnapshot(eventsPath string) (*store.MemStore, event.Seq, map[session.ID]llmreply.AgentStatus, map[session.ID]bool, map[session.ID]sessionLLMConfig, map[session.ID]time.Time, error) {
	pers := persist.NewSessionStoreFromLogPath(eventsPath)
	if pers == nil {
		return nil, 0, nil, nil, nil, nil, os.ErrNotExist
	}
	records, err := pers.ReadAllRecords()
	if err != nil {
		return nil, 0, nil, nil, nil, nil, err
	}
	if len(records) == 0 {
		return nil, 0, nil, nil, nil, nil, os.ErrNotExist
	}

	s := store.NewMemStore()
	agentStatuses := map[session.ID]llmreply.AgentStatus{}
	agentSafePoints := map[session.ID]bool{}
	sessionProviders := map[session.ID]sessionLLMConfig{}
	sessionLastInputAt := map[session.ID]time.Time{}
	var lastSeq event.Seq
	sessionsByID := make(map[session.ID]*session.Session, len(records))
	parentToChildren := make(map[session.ID][]session.ID, len(records))
	for _, record := range records {
		sid := session.ID(record.SessionID)
		if sid == 0 || record.Session == nil {
			continue
		}
		sess := session.CloneSession(record.Session)
		if sess.ID == 0 {
			sess.ID = sid
		}
		if record.Status != "" {
			sess.Status = session.Status(record.Status)
		}
		if sess.Status == "" {
			sess.Status = session.StatusPending
		}
		if providerName := strings.TrimSpace(record.LLMConfig.ProviderName); providerName != "" {
			sess.Provider = providerName
		}
		sessionsByID[sid] = sess
		if sess.Parent != nil && *sess.Parent != 0 {
			parentToChildren[*sess.Parent] = append(parentToChildren[*sess.Parent], sid)
		}
		if record.AgentID != 0 {
			s.Agents[agent.AgentID(record.AgentID)] = sid
		}
		if record.AgentStatus.State != "" {
			agentStatuses[sid] = record.AgentStatus
		}
		if record.AgentMeta.StatusBlocked && !record.AgentMeta.ApprovalBlocked && !record.AgentMeta.AwaitingReplyScriptResult {
			agentSafePoints[sid] = true
		}
		if strings.TrimSpace(record.LLMConfig.ProviderName) != "" {
			sessionProviders[sid] = sessionLLMConfig{
				ProviderName: strings.TrimSpace(record.LLMConfig.ProviderName),
			}
		}
		if record.LastEventSeq > lastSeq {
			lastSeq = record.LastEventSeq
		}
		sessionLastInputAt[sid] = record.LastUserInputAt
	}

	for parentID, childIDs := range parentToChildren {
		parent, ok := sessionsByID[parentID]
		if !ok || parent == nil {
			return nil, 0, nil, nil, nil, nil, fmt.Errorf("missing parent session %d during snapshot replay", parentID)
		}
		sort.Slice(childIDs, func(i, j int) bool { return childIDs[i] < childIDs[j] })
		parent.Children = append([]session.ID(nil), childIDs...)
	}

	rootIDs := make([]session.ID, 0, len(sessionsByID))
	for sid, sess := range sessionsByID {
		if sess == nil || sess.Parent == nil || *sess.Parent == 0 {
			rootIDs = append(rootIDs, sid)
		}
	}

	seen := make(map[session.ID]struct{}, len(sessionsByID))
	var addSubtree func(session.ID) error
	addSubtree = func(sid session.ID) error {
		if sid == 0 {
			return nil
		}
		if _, ok := seen[sid]; ok {
			return nil
		}
		sess, ok := sessionsByID[sid]
		if !ok || sess == nil {
			return fmt.Errorf("missing session %d during snapshot replay", sid)
		}
		if err := s.Graph.Add(sess); err != nil {
			return err
		}
		seen[sid] = struct{}{}
		for _, childID := range sess.Children {
			if childID == 0 {
				continue
			}
			if err := addSubtree(childID); err != nil {
				return err
			}
		}
		return nil
	}

	sort.Slice(rootIDs, func(i, j int) bool { return rootIDs[i] < rootIDs[j] })
	for _, sid := range rootIDs {
		if err := addSubtree(sid); err != nil {
			return nil, 0, nil, nil, nil, nil, err
		}
	}
	for sid := range sessionsByID {
		if _, ok := seen[sid]; ok {
			continue
		}
		if err := addSubtree(sid); err != nil {
			return nil, 0, nil, nil, nil, nil, err
		}
	}
	if len(s.Graph.Sessions) == 0 {
		return nil, 0, nil, nil, nil, nil, os.ErrNotExist
	}
	return s, lastSeq, agentStatuses, agentSafePoints, sessionProviders, sessionLastInputAt, nil
}

func (r *Runtime) restoreSessionProvidersLocked(s *store.MemStore, restored map[session.ID]sessionLLMConfig) map[session.ID]sessionLLMConfig {
	out := make(map[session.ID]sessionLLMConfig, len(restored))
	for sid, cfg := range restored {
		out[sid] = r.normalizeRestoredSessionProviderLocked(cfg)
	}
	if s == nil || s.Graph == nil {
		return out
	}
	for sid, sess := range s.Graph.Sessions {
		if sess == nil {
			continue
		}
		if _, ok := out[sid]; ok {
			continue
		}
		cfg := sessionLLMConfig{
			ProviderName: strings.TrimSpace(sess.Provider),
		}
		if cfg.ProviderName == "" {
			continue
		}
		out[sid] = r.normalizeRestoredSessionProviderLocked(cfg)
	}
	return out
}

func (r *Runtime) normalizeRestoredSessionProviderLocked(cfg sessionLLMConfig) sessionLLMConfig {
	cfg.ProviderName = strings.TrimSpace(cfg.ProviderName)
	if cfg.ProviderType == "" {
		switch {
		case cfg.ProviderName != "":
			if client, ok := r.llms.Get(cfg.ProviderName); ok && client != nil {
				cfg.ProviderType = client.ProviderType()
			} else {
				cfg.ProviderType = llm.ProviderType(cfg.ProviderName)
			}
		default:
			cfg.ProviderType = r.llmDefaultProvType
		}
	}
	if cfg.Model == "" {
		cfg.Model = strings.TrimSpace(r.providerRegistryModelLocked(cfg.ProviderName))
	}
	return cfg
}

func (r *Runtime) providerRegistryModelLocked(providerName string) string {
	providerName = strings.TrimSpace(providerName)
	if providerName == "" {
		return strings.TrimSpace(r.llmDefaultModel)
	}
	if strings.EqualFold(providerName, strings.TrimSpace(r.llmDefaultProvName)) {
		return strings.TrimSpace(r.llmDefaultModel)
	}
	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		return ""
	}
	for _, provider := range providers {
		item := provider.Normalize()
		if !strings.EqualFold(item.Name, providerName) {
			continue
		}
		return strings.TrimSpace(item.Model)
	}
	return ""
}

func replayEvents(eventsPath string) ([]event.Event, error) {
	pers := persist.NewSessionStoreFromLogPath(eventsPath)
	if pers != nil && pers.SplitMainLogBySession() {
		return replaySplitEvents(eventsPath, pers)
	}
	if _, err := os.Stat(eventsPath); err == nil {
		return event.ReadFile(eventsPath)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	loader := newSessionLazyLoader(pers)
	if loader != nil {
		evts, err := loader.AllEvents()
		if err != nil {
			return nil, err
		}
		if len(evts) > 0 {
			return evts, nil
		}
	}
	return event.ReadFile(eventsPath)
}

func replaySplitEvents(eventsPath string, pers *persist.SessionStore) ([]event.Event, error) {
	out := make([]event.Event, 0)
	if _, err := os.Stat(eventsPath); err == nil {
		evts, err := event.ReadFile(eventsPath)
		if err != nil {
			return nil, err
		}
		out = append(out, evts...)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if pers != nil {
		loader := newSessionLazyLoader(pers)
		if loader != nil {
			evts, err := loader.AllEvents()
			if err != nil {
				return nil, err
			}
			out = append(out, evts...)
		}
	}
	if len(out) == 0 {
		return nil, os.ErrNotExist
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq == out[j].Seq {
			return out[i].ID < out[j].ID
		}
		return out[i].Seq < out[j].Seq
	})
	return out, nil
}

func (r *Runtime) SubscribeActions(buffer int) (<-chan log.Entry, func()) {
	if r == nil {
		ch := make(chan log.Entry)
		close(ch)
		return ch, func() {}
	}
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan log.Entry, buffer)

	r.mu.Lock()
	r.actionSubs = append(r.actionSubs, ch)
	r.mu.Unlock()

	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, sub := range r.actionSubs {
			if sub == ch {
				r.actionSubs = append(r.actionSubs[:i], r.actionSubs[i+1:]...)
				close(ch)
				break
			}
		}
	}
}

func (r *Runtime) SubscribeControlEvents(buffer int) (<-chan event.Event, func()) {
	if r == nil {
		ch := make(chan event.Event)
		close(ch)
		return ch, func() {}
	}
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan event.Event, buffer)

	r.mu.Lock()
	r.controlEventSubs = append(r.controlEventSubs, ch)
	r.mu.Unlock()

	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, sub := range r.controlEventSubs {
			if sub == ch {
				r.controlEventSubs = append(r.controlEventSubs[:i], r.controlEventSubs[i+1:]...)
				close(ch)
				break
			}
		}
	}
}

func (r *Runtime) SubscribeSessionEvents(sid session.ID, buffer int) (<-chan event.Event, func()) {
	if r == nil || sid == 0 {
		ch := make(chan event.Event)
		close(ch)
		return ch, func() {}
	}
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan event.Event, buffer)

	r.mu.Lock()
	r.sessionEventSubs[sid] = append(r.sessionEventSubs[sid], ch)
	r.mu.Unlock()

	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		subs := r.sessionEventSubs[sid]
		for i, sub := range subs {
			if sub == ch {
				subs = append(subs[:i], subs[i+1:]...)
				close(ch)
				break
			}
		}
		if len(subs) == 0 {
			delete(r.sessionEventSubs, sid)
		} else {
			r.sessionEventSubs[sid] = subs
		}
	}
}

func (r *Runtime) publishAction(entry log.Entry) {
	if r == nil {
		return
	}
	r.mu.Lock()
	subs := append([]chan log.Entry(nil), r.actionSubs...)
	r.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- entry:
		default:
		}
	}
}

func (r *Runtime) publishEvent(evt event.Event) {
	if r == nil {
		return
	}
	r.mu.Lock()
	controlSubs := append([]chan event.Event(nil), r.controlEventSubs...)
	var sessionSubs []chan event.Event
	if evt.SessionID != nil {
		sessionSubs = append([]chan event.Event(nil), r.sessionEventSubs[session.ID(*evt.SessionID)]...)
	}
	r.mu.Unlock()

	sendToControl := evt.SessionID == nil
	switch evt.Type {
	case event.TypeSessionCreated,
		event.TypeSessionDeleted,
		event.TypeSessionStatusChanged,
		event.TypePatchApplied,
		event.TypeStatusUpdated:
		sendToControl = true
	}
	for _, ch := range sessionSubs {
		select {
		case ch <- evt:
		default:
		}
	}
	if sendToControl {
		for _, ch := range controlSubs {
			select {
			case ch <- evt:
			default:
			}
		}
	}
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

func (r *Runtime) Tick(ctx context.Context) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	for _, t := range r.store.ReadySessions() {
		if t.Status != session.StatusPending {
			continue
		}
		if !r.store.Graph.DepsFinished(t) {
			continue
		}
		if aid, ok := r.store.AgentForSession(t.ID); ok && aid != 0 {
			continue
		}
		r.mu.Lock()
		can := r.scheduler.CanSpawn(r.runningAgents)
		r.mu.Unlock()
		if !can {
			break
		}
		if _, err := r.SpawnAgent(ctx, t.ID); err != nil {
			continue
		}
	}
	return r.state.Flush()
}
