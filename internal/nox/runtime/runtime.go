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

type sessionPersistenceCandidate struct {
	record           persist.SessionRecord
	agent            *agent.Agent
	shutdownPrepared bool
}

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

func (r *Runtime) Overview() *session.Overview {
	graph := session.NewGraph()
	if r != nil && r.store != nil && r.store.Graph != nil {
		graph = r.store.Graph.Clone()
	}
	agentStatuses := make(map[session.ID]llmreply.AgentStatus)
	sessionLastInputAt := map[session.ID]time.Time{}
	if r != nil {
		r.mu.Lock()
		for sid, st := range r.agentStatuses {
			agentStatuses[sid] = st
		}
		for sid, ts := range r.sessionLastInputAt {
			sessionLastInputAt[sid] = ts
		}
		r.mu.Unlock()
	}
	return &session.Overview{
		Graph:         graph,
		AgentStatuses: agentStatuses,
		SessionOrder:  sessionOrderFromLastInputMap(graph, sessionLastInputAt),
	}
}

func (r *Runtime) agentIDForSession(sid session.ID) (agent.AgentID, bool) {
	if r == nil || sid == 0 {
		return 0, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store == nil {
		return 0, false
	}
	aid, ok := r.store.AgentForSession(sid)
	return aid, ok
}

func sessionOrderFromLastInputRecords(graph *session.Graph, records []persist.SessionRecord) []session.ID {
	if graph == nil || len(graph.Sessions) == 0 {
		return nil
	}
	lastInputAt := make(map[session.ID]time.Time, len(records))
	for _, record := range records {
		sid := session.ID(record.SessionID)
		if sid == 0 {
			continue
		}
		if _, ok := graph.Get(sid); !ok {
			continue
		}
		if current := lastInputAt[sid]; current.Before(record.LastUserInputAt) {
			lastInputAt[sid] = record.LastUserInputAt
		}
	}
	return sessionOrderFromLastInputMap(graph, lastInputAt)
}

func runtimeSessionOrderLess(sessionLastInputAt map[session.ID]time.Time, left session.ID, right session.ID) bool {
	leftAt := sessionLastInputAt[left]
	rightAt := sessionLastInputAt[right]
	leftHasTS := !leftAt.IsZero()
	rightHasTS := !rightAt.IsZero()
	if leftHasTS != rightHasTS {
		return !leftHasTS
	}
	if leftHasTS && !leftAt.Equal(rightAt) {
		return leftAt.After(rightAt)
	}
	return left > right
}

func sessionOrderFromLastInputMap(graph *session.Graph, lastInputAt map[session.ID]time.Time) []session.ID {
	if graph == nil || len(graph.Sessions) == 0 {
		return nil
	}
	order := make([]session.ID, 0, len(graph.Sessions))
	for sid := range graph.Sessions {
		order = append(order, sid)
	}
	sort.Slice(order, func(i, j int) bool {
		return runtimeSessionOrderLess(lastInputAt, order[i], order[j])
	})
	return order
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

type Config = noxconfig.Runtime

// Deps carries non-config runtime collaborators so configuration stays
// independent from protocol/tool/runtime packages.
type Deps struct {
	ActionEngine  protocol.Engine
	ToolRegistry  *tool.Registry
	ToolCleanup   func()
	LLMRegistry   *llm.Registry
	SyncProviders func() (*llm.Registry, error)
}

func New(logPath string) (*Runtime, error) {
	cfg, err := noxconfig.DefaultRuntimeWithLogPath(logPath).Normalize()
	if err != nil {
		return nil, err
	}
	return NewWithConfig(cfg, Deps{})
}

func NewWithConfig(cfg Config, deps Deps) (*Runtime, error) {
	global := cfg.Global
	agentCfg := cfg.Agent

	if strings.TrimSpace(agentCfg.WorkspaceRoot) == "" {
		return nil, fmt.Errorf("runtime: workspace root is empty; normalize config before NewWithConfig")
	}

	logPath := global.LogPath
	if logPath == "" {
		logPath = os.DevNull
	}

	w, err := event.NewWriterAppend(logPath)
	if err != nil {
		return nil, err
	}

	reg := deps.ToolRegistry
	toolCleanup := deps.ToolCleanup
	if reg == nil {
		return nil, fmt.Errorf("runtime: tool registry is nil; assemble tools outside runtime and pass runtime.Deps.ToolRegistry")
	}
	llmReg := deps.LLMRegistry
	if llmReg == nil {
		return nil, fmt.Errorf("runtime: llm registry is nil; assemble llms outside runtime and pass runtime.Deps.LLMRegistry")
	}

	defProvName := strings.TrimSpace(global.LLM.Provider)
	defProvType := llm.ProviderType(defProvName)
	if client, ok := llmReg.Get(defProvName); ok && client != nil {
		defProvType = client.ProviderType()
	}
	defModel := global.LLM.Model
	defStream := global.LLM.Stream
	compressionTriggerBudget := global.HistoryCompression.TriggerTokenBudget
	compressionTargetBudget := global.HistoryCompression.TargetTokenBudget

	memStore := store.NewMemStore()
	pers := persist.NewSessionStoreFromLogPath(logPath)
	rootCtx, rootCancel := context.WithCancel(context.Background())
	rt := &Runtime{
		rootCtx:                              rootCtx,
		rootCancel:                           rootCancel,
		store:                                memStore,
		bus:                                  NewEventBus(),
		scheduler:                            NewScheduler(8),
		state:                                state.New(w, memStore, pers),
		tools:                                reg,
		toolCleanup:                          toolCleanup,
		agentConfig:                          agentCfg,
		agents:                               map[agent.AgentID]context.CancelFunc{},
		agentObjs:                            map[agent.AgentID]agent.MicroAgent{},
		agentStatuses:                        map[session.ID]llmreply.AgentStatus{},
		agentSafePoints:                      map[session.ID]bool{},
		stopReasons:                          map[session.ID]string{},
		interruptReasons:                     map[session.ID]string{},
		pendingResumeInputs:                  map[session.ID]int{},
		nextSID:                              1,
		nextAID:                              1,
		llms:                                 llmReg,
		llmDefaultProvName:                   defProvName,
		llmDefaultProvType:                   defProvType,
		llmDefaultModel:                      defModel,
		llmStream:                            defStream,
		sessionProviders:                     map[session.ID]sessionLLMConfig{},
		sessionLastInputAt:                   map[session.ID]time.Time{},
		historyCompressionTriggerTokenBudget: compressionTriggerBudget,
		historyCompressionTargetTokenBudget:  compressionTargetBudget,
		replayNoLLM:                          false,
		llmReplay:                            map[string]event.LLMRespondedPayload{},
		llmReqs:                              map[session.ID]map[string]context.CancelFunc{},
		controlEventSubs:                     []chan event.Event{},
		sessionEventSubs:                     map[session.ID][]chan event.Event{},
		visibleApprovalBySession:             map[session.ID]uint64{},
		pers:                                 pers,
		lazy:                                 newSessionLazyLoader(pers),
	}
	rt.syncProviders = deps.SyncProviders
	rt.actions = deps.ActionEngine
	return rt, nil
}

func (r *Runtime) beginExternalMutation() (func(), error) {
	if r == nil {
		return func() {}, nil
	}
	r.gateMu.RLock()
	switch r.gateState {
	case runtimeGateOpen:
		return r.gateMu.RUnlock, nil
	case runtimeGateClosed:
		r.gateMu.RUnlock()
		return nil, errRuntimeClosed
	default:
		r.gateMu.RUnlock()
		return nil, errRuntimeClosing
	}
}

func (r *Runtime) beginExitAttempt() (func(success bool), error) {
	if r == nil {
		return func(bool) {}, nil
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	switch r.gateState {
	case runtimeGateOpen:
		r.gateState = runtimeGateClosing
	case runtimeGateClosed:
		return nil, errRuntimeClosed
	default:
		return nil, errRuntimeClosing
	}
	return func(success bool) {
		if success || r == nil {
			return
		}
		r.gateMu.Lock()
		defer r.gateMu.Unlock()
		if r.gateState == runtimeGateClosing {
			r.gateState = runtimeGateOpen
		}
	}, nil
}

func (r *Runtime) beginPermanentClose() {
	if r == nil {
		return
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	if r.gateState == runtimeGateOpen {
		r.gateState = runtimeGateClosing
	}
}

func (r *Runtime) finishPermanentClose() {
	if r == nil {
		return
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	r.gateState = runtimeGateClosed
}

func (r *Runtime) closeRuntime() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		r.beginPermanentClose()
		defer r.finishPermanentClose()
		if r.rootCancel != nil {
			r.rootCancel()
		}
		if r.toolCleanup != nil {
			r.toolCleanup()
		}
		if err := r.flushSessionPersistence(); err != nil {
			r.closeErr = err
			return
		}
		if r.state != nil {
			r.closeErr = r.state.Close()
		}
	})
	return r.closeErr
}

func (r *Runtime) SafeExit(ctx context.Context, reason string) ([]session.ID, error) {
	release, err := r.beginExitAttempt()
	if err != nil {
		if errors.Is(err, errRuntimeClosed) {
			return nil, nil
		}
		return nil, err
	}
	var parked []*agent.Agent
	blockers := make([]session.ID, 0)
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if !item.HasLiveAgent {
			continue
		}
		if !item.canTryParkNow() {
			blockers = append(blockers, item.SessionID)
			continue
		}
		a, ok := r.liveAgentForSession(item.SessionID)
		if !ok {
			blockers = append(blockers, item.SessionID)
			continue
		}
		if a.TryParkNowForExit() {
			parked = append(parked, a)
			continue
		}
		blockers = append(blockers, item.SessionID)
	}
	if len(blockers) > 0 {
		r.rollbackExitPark(parked)
		release(false)
		return blockers, nil
	}
	blockers, err = r.tryExit(ctx, reason)
	if err != nil {
		r.rollbackExitPark(parked)
		release(false)
		return nil, err
	}
	if len(blockers) > 0 {
		r.rollbackExitPark(parked)
		release(false)
		return blockers, nil
	}
	release(true)
	return nil, nil
}

func (r *Runtime) ForceExit(ctx context.Context, reason string) ([]session.ID, error) {
	release, err := r.beginExitAttempt()
	if err != nil {
		if errors.Is(err, errRuntimeClosed) {
			return nil, nil
		}
		return nil, err
	}
	var (
		touched     []*agent.Agent
		interrupted []session.ID
	)
	rollback := func() {
		r.rollbackExitPark(touched)
		release(false)
	}
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if !item.HasLiveAgent {
			continue
		}
		a, ok := r.liveAgentForSession(item.SessionID)
		if !ok {
			continue
		}
		if item.canTryParkNow() && a.TryParkNowForExit() {
			touched = append(touched, a)
			continue
		}
		a.InterruptAndParkForExit(reason)
		touched = append(touched, a)
		if err := r.InterruptSessionWithoutUserInput(ctx, item.SessionID, reason); err != nil {
			rollback()
			return nil, err
		}
		interrupted = append(interrupted, item.SessionID)
	}
	if err := r.waitForInterruptedExitParks(ctx, interrupted); err != nil {
		rollback()
		return nil, err
	}
	blockers, err := r.tryExit(ctx, reason)
	if err != nil {
		rollback()
		return nil, err
	}
	if len(blockers) > 0 {
		panic(fmt.Sprintf("runtime: ForceExit reached tryExit with remaining blockers: %v", blockers))
	}
	release(true)
	return nil, nil
}

func (r *Runtime) liveAgentForSession(sid session.ID) (*agent.Agent, bool) {
	if r == nil || sid == 0 || r.store == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	aid, ok := r.store.AgentForSession(sid)
	if !ok || aid == 0 {
		return nil, false
	}
	obj, ok := r.agentObjs[aid]
	if !ok || obj == nil {
		return nil, false
	}
	a, ok := obj.(*agent.Agent)
	return a, ok
}

func (r *Runtime) rollbackExitPark(agents []*agent.Agent) {
	if r == nil || len(agents) == 0 {
		return
	}
	seen := map[*agent.Agent]struct{}{}
	for _, a := range agents {
		if a == nil {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		a.UnparkAfterExitAbort()
	}
}

func (r *Runtime) waitForInterruptedExitParks(ctx context.Context, sids []session.ID) error {
	if r == nil || len(sids) == 0 {
		return nil
	}
	pending := make(map[session.ID]struct{}, len(sids))
	for _, sid := range sids {
		if sid != 0 {
			pending[sid] = struct{}{}
		}
	}
	if len(pending) == 0 {
		return nil
	}
	for {
		if err := r.stabilizeControlTransitions(ctx); err != nil {
			return err
		}
		snapshots := r.collectRuntimeSessionSnapshots()
		snapshotByID := make(map[session.ID]runtimeSessionSnapshot, len(snapshots))
		for _, item := range snapshots {
			snapshotByID[item.SessionID] = item
		}
		remaining := 0
		remainingIDs := make([]session.ID, 0, len(pending))
		for sid := range pending {
			item, ok := snapshotByID[sid]
			if !ok || !item.HasLiveAgent || item.AgentExitParked {
				continue
			}
			remaining++
			remainingIDs = append(remainingIDs, sid)
		}
		if remaining == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w waiting for exit park on sessions %v", ctx.Err(), remainingIDs)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (r *Runtime) tryExit(ctx context.Context, reason string) ([]session.ID, error) {
	if r == nil {
		return nil, nil
	}
	if err := r.stabilizeControlTransitions(ctx); err != nil {
		return nil, err
	}
	issues := r.exitSafetyIssues()
	if len(issues) > 0 {
		blockers := make([]session.ID, 0, len(issues))
		for _, item := range issues {
			if item.SessionID != 0 {
				blockers = append(blockers, item.SessionID)
			}
		}
		return blockers, nil
	}
	if err := r.sealSessionsForExit(ctx, reason); err != nil {
		return nil, err
	}
	if err := r.closeRuntime(); err != nil {
		return nil, err
	}
	return nil, nil
}

func (r *Runtime) exitSafetyIssues() []runtimeSessionSnapshot {
	items := r.collectRuntimeSessionSnapshots()
	issues := make([]runtimeSessionSnapshot, 0, len(items))
	for _, item := range items {
		if item.exitReady() {
			continue
		}
		issues = append(issues, item)
	}
	return issues
}

func (r *Runtime) sealSessionsForExit(ctx context.Context, _ string) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.shutdownPrepared = true
	r.pendingResumeInputs = map[session.ID]int{}
	r.stopReasons = map[session.ID]string{}
	r.interruptReasons = map[session.ID]string{}
	r.mu.Unlock()
	for _, item := range r.collectRuntimeSessionSnapshots() {
		switch item.Lifecycle {
		case session.StatusRunning, session.StatusStopping, session.StatusInterrupting:
			if err := r.transitionSessionStatus(ctx, item.SessionID, item.AgentID, session.StatusAborted); err != nil {
				return err
			}
		}
	}
	return nil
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

func (r *Runtime) PersistSessionState(sid session.ID) error {
	if r == nil || r.pers == nil || sid == 0 {
		return nil
	}
	candidate, ok := r.sessionPersistenceCandidate(sid)
	if !ok {
		return nil
	}
	record := finalizeSessionPersistenceRecord(candidate)
	r.persistMu.Lock()
	defer r.persistMu.Unlock()
	return r.pers.WriteSessionRecord(record)
}

func (r *Runtime) PersistSessionStates(ids ...session.ID) error {
	if r == nil || r.pers == nil || len(ids) == 0 {
		return nil
	}
	seen := make(map[session.ID]struct{}, len(ids))
	candidates := make([]sessionPersistenceCandidate, 0, len(ids))
	for _, sid := range ids {
		if sid == 0 {
			continue
		}
		if _, ok := seen[sid]; ok {
			continue
		}
		seen[sid] = struct{}{}
		candidate, ok := r.sessionPersistenceCandidate(sid)
		if !ok {
			continue
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) == 0 {
		return nil
	}
	r.persistMu.Lock()
	defer r.persistMu.Unlock()
	for _, candidate := range candidates {
		if err := r.pers.WriteSessionRecord(finalizeSessionPersistenceRecord(candidate)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) sessionPersistenceCandidate(sid session.ID) (sessionPersistenceCandidate, bool) {
	if r == nil || r.store == nil || r.store.Graph == nil || sid == 0 {
		return sessionPersistenceCandidate{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return sessionPersistenceCandidate{}, false
	}
	llmCfg := r.persistedLLMConfigLocked(sid, sess)
	item := sessionPersistenceCandidate{
		record: persist.SessionRecord{
			SessionID:       uint64(sid),
			Session:         cloneRuntimeSession(sess),
			LastUserInputAt: r.sessionLastInputAt[sid],
			LLMConfig: persist.SessionLLMConfig{
				ProviderName: llmCfg.ProviderName,
			},
			Status:       string(sess.Status),
			LastEventSeq: r.state.Seq(),
		},
		shutdownPrepared: r.shutdownPrepared,
	}
	if aid, ok := r.store.AgentForSession(sid); ok {
		item.record.AgentID = uint64(aid)
		if agentObj, ok := r.agentObjs[aid]; ok {
			if a, ok := agentObj.(*agent.Agent); ok {
				item.agent = a
			}
		}
	}
	if st, ok := r.agentStatuses[sid]; ok {
		item.record.AgentStatus = st
	}
	return item, true
}

func finalizeSessionPersistenceRecord(item sessionPersistenceCandidate) persist.SessionRecord {
	record := item.record
	if item.agent != nil {
		record.LocalContext = item.agent.LocalContextSnapshot()
		record.AgentMeta = item.agent.PersistedMetaSnapshot()
		// Reply-script execution does not survive restart, so persisting that
		// execution wait only creates unrecoverable stale blocks on replay.
		record.AgentMeta.AwaitingReplyScriptResult = false
		record.AgentMeta.Blocked = record.AgentMeta.StatusBlocked || record.AgentMeta.ApprovalBlocked
	}
	if item.shutdownPrepared && (record.Status == string(session.StatusRunning) || record.Status == string(session.StatusStopping) || record.Status == string(session.StatusInterrupting)) {
		record.Status = string(session.StatusAborted)
		if record.Session != nil {
			record.Session.Status = session.StatusAborted
		}
	}
	return record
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

func (r *Runtime) CreateWorkerSession(ctx context.Context, summary string, deps []session.ID) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	return r.CreateSessionAs(ctx, summary, deps, nil, nil, session.RoleWorker)
}

func (r *Runtime) CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	sid, err := r.CreateSessionAs(ctx, summary, nil, nil, nil, role)
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	t, ok := r.store.Graph.Get(sid)
	if !ok || t == nil {
		r.mu.Unlock()
		return sid, nil
	}
	providerName = strings.TrimSpace(providerName)
	model = strings.TrimSpace(model)
	if providerName == "" {
		providerName = r.llmDefaultProvName
	}
	if model == "" {
		model = r.llmDefaultModel
	}
	t.Provider = providerName
	t.Model = model
	providerType := r.llmDefaultProvType
	if providerName != "" {
		if client, ok := r.llms.Get(providerName); ok && client != nil {
			providerType = client.ProviderType()
		} else {
			providerType = llm.ProviderType(providerName)
		}
	}
	r.sessionProviders[sid] = sessionLLMConfig{
		ProviderName: providerName,
		ProviderType: providerType,
		Model:        model,
	}
	r.mu.Unlock()
	if err := r.markSessionUserInputAccepted(ctx, sid, "create"); err != nil {
		return 0, err
	}
	if err := r.PersistSessionState(sid); err != nil {
		return 0, err
	}
	return sid, nil
}

func (r *Runtime) CreateSessionDetailed(ctx context.Context, summary string, deps []session.ID, parent *session.ID, splittable *bool) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	return r.CreateSessionAs(ctx, summary, deps, parent, splittable, session.RoleWorker)
}

func (r *Runtime) CreateSessionAs(ctx context.Context, summary string, deps []session.ID, parent *session.ID, splittable *bool, role session.Role) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	r.mu.Lock()
	id := r.nextSID
	r.nextSID++
	r.mu.Unlock()
	return r.CreateSessionWithIDDetailedAs(ctx, id, summary, deps, parent, splittable, role)
}

// It updates nextSID to avoid future collisions.
func (r *Runtime) CreateSessionWithID(ctx context.Context, id session.ID, summary string, deps []session.ID) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	return r.CreateSessionWithIDDetailedAs(ctx, id, summary, deps, nil, nil, session.RoleWorker)
}

func (r *Runtime) CreateSessionWithIDDetailedAs(ctx context.Context, id session.ID, summary string, deps []session.ID, parent *session.ID, splittable *bool, role session.Role) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	if id == 0 {
		return 0, fmt.Errorf("session id is 0")
	}
	if parent != nil {
		if _, ok := r.store.Graph.Get(*parent); !ok {
			return 0, fmt.Errorf("unknown parent session %d", *parent)
		}
	}

	r.mu.Lock()
	if id >= r.nextSID {
		r.nextSID = id + 1
	}
	r.mu.Unlock()

	defaultScope := session.Scope{Paths: []string{"."}, Perms: session.ScopeRW, Network: session.NetworkDeny}
	if root := r.WorkspaceRoot(); root != "" {
		defaultScope.Paths = []string{root}
	}
	resolvedSplittable := parent == nil
	if splittable != nil {
		resolvedSplittable = *splittable
	}
	t := session.Session{
		ID:         id,
		Role:       role.Normalize(),
		Priority:   session.P2,
		Status:     session.StatusPending,
		Summary:    summary,
		Deps:       deps,
		Parent:     parent,
		Scope:      defaultScope,
		Splittable: resolvedSplittable,
	}
	_, err = r.emit(ctx, event.TypeSessionCreated, "runtime", &id, nil, struct {
		Session session.Session `json:"session"`
	}{Session: t})
	if err != nil {
		return 0, err
	}
	if parent != nil {
		if err := r.PersistSessionStates(id, *parent); err != nil {
			return 0, err
		}
	} else {
		if err := r.PersistSessionState(id); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (r *Runtime) PatchSession(ctx context.Context, sid session.ID, patch session.Patch) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.patchSession(ctx, sid, patch, true)
}

func (r *Runtime) PatchSessionWithoutUserInput(ctx context.Context, sid session.ID, patch session.Patch) error {
	return r.patchSession(ctx, sid, patch, false)
}

func (r *Runtime) patchSession(ctx context.Context, sid session.ID, patch session.Patch, recordUserInput bool) error {
	// Emit requested for audit/replay friendliness.
	_, _ = r.emit(ctx, event.TypePatchRequested, "runtime", &sid, nil, event.PatchRequestedPayload{Patch: patch})

	// Validate against a snapshot copy so append-style fields are not applied twice.
	snap := r.Snapshot().Graph
	if err := snap.PatchSession(sid, patch); err != nil {
		_, _ = r.emit(ctx, event.TypePatchRejected, "runtime", &sid, nil, event.PatchRejectedPayload{Patch: patch, Reason: err.Error()})
		return err
	}

	// Persist as event so replay can re-apply.
	_, err := r.emit(ctx, event.TypePatchApplied, "runtime", &sid, nil, event.PatchAppliedPayload{Patch: patch})
	if err != nil {
		return err
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "patch"); err != nil {
			return err
		}
	}
	return r.PersistSessionState(sid)
}

func (r *Runtime) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	t, ok := r.store.Graph.Get(sid)
	if !ok {
		return fmt.Errorf("unknown session %d", sid)
	}
	parentID := session.ID(0)
	if t.Parent != nil {
		parentID = *t.Parent
	}
	recursive := len(allowChildren) > 0 && allowChildren[0]
	if !recursive && len(t.Children) > 0 {
		return fmt.Errorf("session %d still has child sessions; use /delete recursive to delete the subtree", sid)
	}

	deleteIDs := []session.ID{sid}
	if recursive {
		deleteIDs = collectSessionSubtreeIDs(r.store.Graph, sid)
	}
	for _, deleteID := range deleteIDs {
		target, exists := r.store.Graph.Get(deleteID)
		if !exists || target == nil {
			return fmt.Errorf("unknown session %d", deleteID)
		}
		if target.Status == session.StatusRunning && r.sessionDeleteIsWorking(deleteID) {
			return fmt.Errorf("session %d is still working", deleteID)
		}
	}

	snap := r.Snapshot().Graph
	if err := snap.DeleteSessions(deleteIDs); err != nil {
		return err
	}

	for _, deleteID := range deleteIDs {
		if aid, ok := r.store.AgentForSession(deleteID); ok {
			r.bus.Unregister(aid)
			r.mu.Lock()
			cancel := r.agents[aid]
			if cancel != nil {
				cancel()
			}
			delete(r.agents, aid)
			delete(r.agentObjs, aid)
			r.mu.Unlock()
		}
		r.clearAgentStatus(deleteID)
		r.mu.Lock()
		delete(r.sessionProviders, deleteID)
		r.mu.Unlock()
	}
	_, err = r.emit(ctx, event.TypeSessionDeleted, "runtime", &sid, nil, event.SessionDeletedPayload{
		SessionID:         uint64(sid),
		DeletedSessionIDs: sessionIDsToUint64(deleteIDs),
	})
	if err != nil {
		return err
	}
	if r.pers != nil {
		if err := r.pers.DeleteSessionData(deleteIDs); err != nil {
			return err
		}
	}
	if parentID != 0 {
		if err := r.PersistSessionState(parentID); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) sessionDeleteIsWorking(sid session.ID) bool {
	if r == nil || sid == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.agentStatuses[sid]
	if !ok {
		return true
	}
	return st.State == llmreply.StateWorking
}

func collectSessionSubtreeIDs(graph *session.Graph, rootID session.ID) []session.ID {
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
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sessionIDsToUint64(ids []session.ID) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		out = append(out, uint64(id))
	}
	return out
}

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
	if strings.TrimSpace(message) == "" {
		return fmt.Errorf("say message is empty")
	}
	pl := event.SayRequestedPayload{TargetSessionID: uint64(sid), Message: message}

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
	r.markPendingResumeInput(sid)
	if err := r.emitAndDeliver(ctx, aid, event.TypeSayRequested, "runtime", sid, pl); err != nil {
		r.settlePendingResumeInput(sid)
		return err
	}
	if recordUserInput {
		r.waitForPendingSaySnapshot(sid, message)
		if err := r.markSessionUserInputAccepted(ctx, sid, "say"); err != nil {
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
	} else if s != nil && s.Status == session.StatusRunning {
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
	r.markPendingResumeInput(sid)
	if err := r.emitAndDeliver(ctx, aid, event.TypeContinueRequested, "runtime", sid, pl); err != nil {
		r.settlePendingResumeInput(sid)
		return err
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "continue"); err != nil {
			return err
		}
		return r.PersistSessionState(sid)
	}
	return nil
}

func (r *Runtime) waitForPendingSaySnapshot(sid session.ID, message string) {
	message = strings.TrimSpace(message)
	if r == nil || sid == 0 || message == "" {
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
				if runtimeLocalContextHasPendingUserMessage(a.LocalContextSnapshot(), message) {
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

func runtimeLocalContextHasPendingUserMessage(local agent.LocalContext, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, bundle := range local.TurnBundles {
		for _, msg := range bundle.UserMessages {
			if strings.TrimSpace(msg.Text) == want && !msg.Delivered {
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
	r.settlePendingResumeInput(sid)
	pl := event.SayRequestedPayload{TargetSessionID: uint64(sid), Message: message}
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
	r.settlePendingResumeInput(sid)
	pl := event.SayDiscardedPayload{
		TargetSessionID: uint64(sid),
		Message:         message,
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

func (r *Runtime) EmitContinueDelivered(sid session.ID) error {
	if r == nil {
		return nil
	}
	r.settlePendingResumeInput(sid)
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

func (r *Runtime) ensureLiveAgentForSession(ctx context.Context, sid session.ID) (agent.AgentID, error) {
	if r == nil {
		return 0, fmt.Errorf("runtime is nil")
	}
	if sid == 0 {
		return 0, fmt.Errorf("session id is 0")
	}
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return 0, fmt.Errorf("session %d not found", sid)
	}
	if aid, ok := r.store.AgentForSession(sid); ok && aid != 0 {
		if r.agentIsLive(aid) {
			return aid, nil
		}
		delete(r.store.Agents, aid)
	}
	switch sess.Status {
	case session.StatusPending:
		if !r.store.Graph.DepsFinished(sess) {
			return 0, fmt.Errorf("session %d is waiting on deps", sid)
		}
		return r.SpawnAgent(ctx, sid)
	default:
		return r.spawnRecoveredAgent(ctx, sid)
	}
}

func (r *Runtime) agentIsLive(aid agent.AgentID) bool {
	if r == nil || aid == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, hasCancel := r.agents[aid]
	_, hasObj := r.agentObjs[aid]
	return hasCancel || hasObj
}

func (r *Runtime) loadPersistedSessionRecord(sid session.ID) (persist.SessionRecord, bool) {
	if r == nil || r.pers == nil || sid == 0 {
		return persist.SessionRecord{}, false
	}
	record, err := r.pers.ReadSessionRecord(sid)
	if err != nil {
		return persist.SessionRecord{}, false
	}
	return record, true
}

func (r *Runtime) spawnRecoveredAgent(ctx context.Context, sid session.ID) (agent.AgentID, error) {
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return 0, fmt.Errorf("session %d not found", sid)
	}
	record, hasRecord := r.loadPersistedSessionRecord(sid)

	r.mu.Lock()
	aid := agent.AgentID(record.AgentID)
	if aid == 0 {
		aid = r.nextAID
	}
	if aid >= r.nextAID {
		r.nextAID = aid + 1
	}
	if sess.Status == session.StatusRunning {
		r.runningAgents++
	}
	r.mu.Unlock()

	a := agent.NewAgent(
		aid,
		sid,
		r,
		agent.AgentOptions{
			Compression: agent.CompressionConfig{
				HistoryTriggerTokenBudget: r.historyCompressionTriggerTokenBudget,
				HistoryTargetTokenBudget:  r.historyCompressionTargetTokenBudget,
			},
		},
	)
	if hasRecord {
		a.RestorePersistedMeta(record.AgentMeta)
		snapshot := record.LocalContext
		if record.AgentStatus.State != "" {
			snapshot.SelfStatus = record.AgentStatus
		}
		a.RestoreLocalContext(snapshot)
	}
	r.bus.Register(aid, a.Mailbox())
	r.store.Agents[aid] = sid

	r.mu.Lock()
	if r.agentObjs == nil {
		r.agentObjs = map[agent.AgentID]agent.MicroAgent{}
	}
	r.agentObjs[aid] = a
	r.store.Agents[aid] = sid
	r.mu.Unlock()

	ctxA, cancel := r.newAgentContext()
	r.mu.Lock()
	r.agents[aid] = cancel
	r.mu.Unlock()

	if _, err := r.emit(ctx, event.TypeAgentSpawned, "runtime", &sid, &aid, event.AgentSpawnedPayload{SessionID: uint64(sid)}); err != nil {
		return 0, err
	}
	initial := a.ControlState()
	if err := r.UpdateAgentStatus(sid, initial.Status, initial.Blocked, initial.SafePoint); err != nil {
		return 0, err
	}

	go a.Run(ctxA)

	return aid, nil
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
		// Graceful stop is resumable: keep the agent alive so CHECK and SAY still work.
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
	if r.pendingResumeInputs != nil {
		delete(r.pendingResumeInputs, sid)
	}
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
		// Interrupt immediately cancels in-flight work and keeps the agent alive
		// only long enough to converge its local state to a safe point.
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

func (r *Runtime) SpawnAgent(ctx context.Context, sid session.ID) (agent.AgentID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	// Enforce idempotency: one agent per session.
	if aid, ok := r.store.AgentForSession(sid); ok && aid != 0 {
		return aid, nil
	}

	// Only pending sessions with finished deps should be spawned.
	if t, ok := r.store.Graph.Get(sid); ok {
		if t.Status != session.StatusPending {
			return 0, fmt.Errorf("session %d is not spawnable (status=%s)", sid, t.Status)
		}
		if !r.store.Graph.DepsFinished(t) {
			return 0, fmt.Errorf("session %d is waiting on deps", sid)
		}
	}

	r.mu.Lock()
	// Strict concurrency gate.
	if !r.scheduler.CanSpawn(r.runningAgents) {
		r.mu.Unlock()
		return 0, fmt.Errorf("agent concurrency limit reached")
	}
	aid := r.nextAID
	r.nextAID++
	r.runningAgents++
	r.mu.Unlock()

	// Transition session to running.
	from := ""
	if t, ok := r.store.Graph.Get(sid); ok {
		from = string(t.Status)
	}
	to := string(session.StatusRunning)
	if _, err := r.emit(ctx, event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{From: from, To: to}); err != nil {
		// Rollback the runningAgents counter best-effort.
		r.mu.Lock()
		if r.runningAgents > 0 {
			r.runningAgents--
		}
		r.mu.Unlock()
		return 0, err
	}

	// Unified agent: cheap loop + conditional expensive (LLM) loop.
	// Prompt/messages are assembled by the agent.
	a := agent.NewAgent(
		aid,
		sid,
		r,
		agent.AgentOptions{
			Compression: agent.CompressionConfig{
				HistoryTriggerTokenBudget: r.historyCompressionTriggerTokenBudget,
				HistoryTargetTokenBudget:  r.historyCompressionTargetTokenBudget,
			},
		},
	)
	r.bus.Register(aid, a.Mailbox())

	// Store the instance in runtime (not in EventBus).
	r.mu.Lock()
	if r.agentObjs == nil {
		r.agentObjs = map[agent.AgentID]agent.MicroAgent{}
	}
	r.agentObjs[aid] = a
	r.mu.Unlock()

	ctxA, cancel := r.newAgentContext()
	r.mu.Lock()
	r.agents[aid] = cancel
	r.mu.Unlock()

	if _, err := r.emit(ctx, event.TypeAgentSpawned, "runtime", &sid, &aid, event.AgentSpawnedPayload{SessionID: uint64(sid)}); err != nil {
		return 0, err
	}
	initial := a.ControlState()
	if err := r.UpdateAgentStatus(sid, initial.Status, initial.Blocked, initial.SafePoint); err != nil {
		return 0, err
	}

	go a.Run(ctxA)

	return aid, nil
}

func (r *Runtime) newAgentContext() (context.Context, context.CancelFunc) {
	if r != nil && r.rootCtx != nil {
		return context.WithCancel(r.rootCtx)
	}
	return context.WithCancel(context.Background())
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

func (r *Runtime) flushSessionPersistence() error {
	if r == nil || r.pers == nil {
		return nil
	}
	r.mu.Lock()
	ids := make([]session.ID, 0, len(r.store.Graph.Sessions))
	for sid := range r.store.Graph.Sessions {
		ids = append(ids, sid)
	}
	r.mu.Unlock()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	pending := make([]sessionPersistenceCandidate, 0, len(ids))
	for _, sid := range ids {
		item, ok := r.sessionPersistenceCandidate(sid)
		if !ok {
			continue
		}
		pending = append(pending, item)
	}
	records := make([]persist.SessionRecord, 0, len(pending))
	for _, item := range pending {
		records = append(records, finalizeSessionPersistenceRecord(item))
	}
	r.persistMu.Lock()
	defer r.persistMu.Unlock()
	return r.pers.WriteSessionRecords(records)
}

func (r *Runtime) persistedLLMConfigLocked(sid session.ID, sess *session.Session) sessionLLMConfig {
	cfg, ok := r.sessionProviders[sid]
	if !ok {
		cfg = sessionLLMConfig{}
	}
	cfg.ProviderName = strings.TrimSpace(cfg.ProviderName)
	if cfg.ProviderName == "" && sess != nil {
		cfg.ProviderName = strings.TrimSpace(sess.Provider)
	}
	if cfg.ProviderName == "" {
		cfg.ProviderName = strings.TrimSpace(r.llmDefaultProvName)
	}
	return cfg
}

func cloneRuntimeSession(in *session.Session) *session.Session {
	if in == nil {
		return nil
	}
	cp := *in
	if len(in.Deps) > 0 {
		cp.Deps = append([]session.ID(nil), in.Deps...)
	}
	if len(in.Children) > 0 {
		cp.Children = append([]session.ID(nil), in.Children...)
	}
	if len(in.Notes) > 0 {
		cp.Notes = append([]string(nil), in.Notes...)
	}
	return &cp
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
		sess := cloneRuntimeSession(record.Session)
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

const defaultRootSessionSummary = "satisfy user requests; if none, wait for the user"

func DefaultRootSessionSummary() string {
	return defaultRootSessionSummary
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

func errorsIsDeadlineExceeded(err error) bool {
	return err != nil && errors.Is(err, context.DeadlineExceeded)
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
		fmt.Sprintf("pending_resume_input: %t", snapshot.HasPendingResumeInput),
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
	if err := r.markSessionUserInputAccepted(ctx, sid, "compress"); err != nil {
		return err
	}
	return r.PersistSessionState(sid)
}

func (r *Runtime) CreateChildSession(ctx context.Context, parentID session.ID, summary string, deps []session.ID, splittable bool) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	if parentID == 0 {
		return 0, fmt.Errorf("parent session id is 0")
	}
	parent, ok := r.store.Graph.Get(parentID)
	if !ok {
		return 0, fmt.Errorf("unknown parent session %d", parentID)
	}
	if !parent.Splittable {
		return 0, fmt.Errorf("session %d is not splittable", parentID)
	}
	return r.CreateSessionAs(ctx, summary, deps, &parentID, &splittable, parent.Role.Normalize())
}
