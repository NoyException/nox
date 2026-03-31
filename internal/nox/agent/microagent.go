package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
	"go.uber.org/zap"
)

type AgentID uint64

// MicroAgent is an actor bound to exactly one session.
// It receives events via Mailbox() and emits actions via a callback.
//
// ECS direction: Agent is primarily data + a cheap event-react loop.
// Prompt/messages for LLM are assembled by Runtime.
type MicroAgent interface {
	ID() AgentID
	SessionID() session.ID
	Mailbox() chan<- event.Event
	Status() llmreply.AgentStatus
	TryParkNowForExit() bool
	InterruptAndParkForExit(reason string)
	UnparkAfterExitAbort()
	ExitParked() bool
	Run(ctx context.Context, emit func(action.Action))
}

type ControlState struct {
	Status            llmreply.AgentStatus
	Blocked           bool
	SafePoint         bool
	ExitParkRequested bool
	ExitParked        bool
}

type discardedUserMessage struct {
	Text   string
	Reason string
}

type loopEffects struct {
	actions             []action.Action
	cancelActionIDs     []uint64
	discardedMessages   []discardedUserMessage
	diagnosticRequestID string
	publishStatus       bool
	publishSpeech       string
	requestLLMResume    bool
	persist             bool
	shouldContinue      bool
}

type LLMMessage struct {
	Role    string
	Content string
}

type LLMRequest struct {
	RequestID string
	Messages  []LLMMessage
}

type LLMRequester interface {
	RequestLLM(ctx context.Context, aid AgentID, sid session.ID, req LLMRequest) error
}

type actionSnapshotUpdater interface {
	UpdateDetachedAction(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error)
}

type detachedActionCanceler interface {
	CancelDetachedAction(ctx context.Context, actionID uint64, input map[string]any) error
}

type speechPublisher interface {
	EmitAgentSpeech(sid session.ID, speech string) error
}

type infoPublisher interface {
	EmitSessionInfo(sid session.ID, text string) error
}

type sayDeliveryPublisher interface {
	EmitSayDelivered(sid session.ID, message string) error
	EmitSayDiscarded(sid session.ID, message string, reason string) error
	EmitContinueDelivered(sid session.ID) error
}

type snapshotPersistencePublisher interface {
	PersistSessionState(sid session.ID) error
}

// Agent is the unified MicroAgent implementation.
//
// It runs a cheap loop by default (reacting to events, maintaining tiny local state).
// Runtime owns prompt generation + LLM scheduling; reasoning results are delivered back as events.
type Agent struct {
	id        AgentID
	sessionID session.ID
	mb        chan event.Event

	permissionGroups *PermissionGroups

	// ---- agent loop state (long-lived) ----
	blocked                   bool
	statusBlocked             bool
	approvalBlocked           bool
	llmInFlight               bool
	awaitingReplyScriptResult bool

	overviewProvider session.OverviewProvider
	llmRequester     LLMRequester

	// Timestamp of the latest LLM request issued by this agent; used when recording
	// structured reply memory so the reply inherits the request start time.
	lastLLMRequestUnix      int64
	activeLLMRequestID      string
	nextLLMRequestSeq       uint64
	lastSettledRequestID    string
	lastSettledRequestSeq   uint64
	lastPublishedStatus     llmreply.AgentStatus
	lastPublishedBlocked    bool
	lastPublishedSafePoint  bool
	hasPublishedStatus      bool
	llmResumeRequested      bool
	discardReplyScriptTurn  uint64
	pendingContinueDelivery bool
	stopRequested           bool
	stopReason              string
	exitParkRequested       bool
	exitParked              bool

	// Local-only state.
	local   LocalContext
	localMu sync.RWMutex

	statusMu     sync.RWMutex
	publishMu    sync.Mutex
	controlState ControlState

	pendingApprovalActionIDs             map[uint64]struct{}
	pendingDescendantBlockers            map[session.ID]struct{}
	pendingActionIDs                     map[uint64]struct{}
	historyCompressionTriggerTokenBudget int
	historyCompressionTargetTokenBudget  int
	llmResumeCh                          chan struct{}
	unparkCh                             chan struct{}
}

type CompressionConfig struct {
	HistoryTriggerTokenBudget int
	HistoryTargetTokenBudget  int
}

// NewAgent creates a unified agent.
// Agent permissions are derived from session role; the agent does not depend on tool registry.
func NewAgent(id AgentID, sessionID session.ID, args ...any) *Agent {
	var provider session.OverviewProvider
	var llmRequester LLMRequester
	compressionTriggerBudget := DefaultHistoryCompressionTriggerTokenBudget()
	compressionTargetBudget := DefaultHistoryCompressionTargetTokenBudget()
	for _, arg := range args {
		if v, ok := arg.(session.OverviewProvider); ok {
			provider = v
		}
		if v, ok := arg.(LLMRequester); ok {
			llmRequester = v
		}
		if v, ok := arg.(CompressionConfig); ok {
			if v.HistoryTriggerTokenBudget > 0 {
				compressionTriggerBudget = v.HistoryTriggerTokenBudget
			}
			if v.HistoryTargetTokenBudget > 0 {
				compressionTargetBudget = v.HistoryTargetTokenBudget
			}
		}
	}
	if compressionTargetBudget > compressionTriggerBudget {
		compressionTargetBudget = compressionTriggerBudget
	}
	return &Agent{
		id:               id,
		sessionID:        sessionID,
		mb:               make(chan event.Event, 64),
		permissionGroups: NewPermissionGroupsForSessionRole(session.RoleWorker),
		blocked:          true,
		statusBlocked:    true,
		overviewProvider: provider,
		llmRequester:     llmRequester,
		local: LocalContext{
			SelfStatus: llmreply.AgentStatus{State: llmreply.StateIdle, Target: "Agent initialized and idle"},
		},
		lastPublishedStatus:                  llmreply.AgentStatus{State: llmreply.StateIdle, Target: "Agent initialized and idle"},
		lastPublishedBlocked:                 true,
		lastPublishedSafePoint:               true,
		hasPublishedStatus:                   true,
		llmResumeRequested:                   false,
		pendingContinueDelivery:              false,
		pendingApprovalActionIDs:             map[uint64]struct{}{},
		pendingDescendantBlockers:            map[session.ID]struct{}{},
		pendingActionIDs:                     map[uint64]struct{}{},
		historyCompressionTriggerTokenBudget: compressionTriggerBudget,
		historyCompressionTargetTokenBudget:  compressionTargetBudget,
		llmResumeCh:                          make(chan struct{}, 1),
		unparkCh:                             make(chan struct{}, 1),
		controlState: ControlState{
			Status:    llmreply.AgentStatus{State: llmreply.StateIdle, Target: "Agent initialized and idle"},
			Blocked:   true,
			SafePoint: true,
		},
	}
}

func (a *Agent) ID() AgentID                 { return a.id }
func (a *Agent) SessionID() session.ID       { return a.sessionID }
func (a *Agent) Mailbox() chan<- event.Event { return a.mb }
func (a *Agent) Status() llmreply.AgentStatus {
	return a.ControlState().Status
}

func (a *Agent) LocalContextSnapshot() LocalContext {
	a.localMu.RLock()
	defer a.localMu.RUnlock()
	return cloneLocalContext(a.local)
}

func (a *Agent) ControlState() ControlState {
	if a == nil {
		return ControlState{}
	}
	a.statusMu.RLock()
	defer a.statusMu.RUnlock()
	return a.controlState
}

func (a *Agent) TryParkNowForExit() bool {
	if a == nil {
		return false
	}
	if !a.localMu.TryLock() {
		return false
	}
	a.recomputeControlStateLocked()
	if !a.exitParkReadyLocked() {
		a.localMu.Unlock()
		return false
	}
	a.exitParkRequested = true
	a.llmResumeRequested = false
	a.pendingContinueDelivery = false
	a.exitParked = true
	a.recomputeControlStateLocked()
	a.localMu.Unlock()
	a.invalidatePublishedStatus()
	a.publishStatus(false)
	return true
}

func (a *Agent) InterruptAndParkForExit(reason string) {
	if a == nil {
		return
	}
	a.localMu.Lock()
	a.exitParkRequested = true
	a.clearStopRequest()
	if requestID := strings.TrimSpace(a.activeLLMRequestID); requestID != "" {
		a.lastSettledRequestID = requestID
		if seq, ok := parseAgentLLMRequestSeq(requestID); ok {
			a.lastSettledRequestSeq = seq
		}
		a.activeLLMRequestID = ""
	}
	if a.awaitingReplyScriptResult && a.local.CurrentTurn != 0 {
		clearAssistantReplyInTurnBundle(&a.local, a.local.CurrentTurn)
		a.discardReplyScriptTurn = a.local.CurrentTurn
	}
	a.llmResumeRequested = false
	a.pendingContinueDelivery = false
	a.local.LLMParseErrors = nil
	_ = discardAllPendingUserMessages(&a.local)
	_ = discardUnansweredFutureTurnMessages(&a.local)
	a.pendingApprovalActionIDs = map[uint64]struct{}{}
	a.pendingDescendantBlockers = map[session.ID]struct{}{}
	a.settleLLMWait(false)
	a.setStatusBlocked(true)
	a.setAgentStatusLocked(llmreply.AgentStatus{
		State:  llmreply.StateIdle,
		Target: interruptReasonText(reason),
	})
	a.exitParked = a.exitParkReadyLocked()
	a.recomputeControlStateLocked()
	a.localMu.Unlock()
	a.invalidatePublishedStatus()
	a.publishStatus(false)
}

func (a *Agent) UnparkAfterExitAbort() {
	if a == nil {
		return
	}
	a.localMu.Lock()
	a.exitParkRequested = false
	a.exitParked = false
	a.recomputeControlStateLocked()
	a.localMu.Unlock()
	a.publishStatus(false)
	select {
	case a.unparkCh <- struct{}{}:
	default:
	}
}

func (a *Agent) ExitParked() bool {
	return a.ControlState().ExitParked
}

func (a *Agent) RestoreLocalContext(snapshot LocalContext) {
	if a == nil {
		return
	}
	a.localMu.Lock()
	restored := cloneLocalContext(snapshot)
	if restored.SelfStatus.State == "" {
		restored.SelfStatus = a.local.SelfStatus
	}
	a.local = restored
	a.recomputeControlStateLocked()
	a.localMu.Unlock()
	a.invalidatePublishedStatus()
}

func (a *Agent) overview() *session.Overview {
	if a.overviewProvider != nil {
		if overview := a.overviewProvider.Overview(); overview != nil {
			if overview.Graph == nil {
				overview.Graph = session.NewGraph()
			}
			if overview.AgentStatuses == nil {
				overview.AgentStatuses = map[session.ID]llmreply.AgentStatus{}
			}
			return overview
		}
	}
	return &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}
}

func (a *Agent) publishStatus(blocked bool) {
	if a == nil || a.overviewProvider == nil {
		return
	}
	state := a.ControlState()
	status := state.Status
	status.Speech = ""
	blocked = state.Blocked
	safePoint := state.SafePoint
	a.publishMu.Lock()
	defer a.publishMu.Unlock()
	if a.hasPublishedStatus && a.lastPublishedBlocked == blocked && a.lastPublishedSafePoint == safePoint && a.lastPublishedStatus == status {
		return
	}
	a.lastPublishedStatus = status
	a.lastPublishedBlocked = blocked
	a.lastPublishedSafePoint = safePoint
	a.hasPublishedStatus = true
	_ = a.overviewProvider.UpdateAgentStatus(a.sessionID, status, blocked, safePoint)
}

func (a *Agent) invalidatePublishedStatus() {
	if a == nil {
		return
	}
	a.publishMu.Lock()
	a.hasPublishedStatus = false
	a.publishMu.Unlock()
}

func (a *Agent) publishSpeech(speech string) {
	if a == nil || a.overviewProvider == nil {
		return
	}
	speech = strings.TrimSpace(speech)
	if speech == "" {
		return
	}
	if publisher, ok := a.overviewProvider.(speechPublisher); ok {
		_ = publisher.EmitAgentSpeech(a.sessionID, speech)
	}
}

func (a *Agent) persistSessionState() {
	if a == nil || a.sessionID == 0 || a.overviewProvider == nil {
		return
	}
	if publisher, ok := a.overviewProvider.(snapshotPersistencePublisher); ok {
		_ = publisher.PersistSessionState(a.sessionID)
	}
}

func (a *Agent) buildLLMRequest(ctx context.Context) LLMRequest {
	sys, devPolicy, devContext, currentState, devReturn := a.compressHistoryForPrompt(ctx, 0)
	if pub, ok := a.overviewProvider.(sayDeliveryPublisher); ok {
		if a.pendingContinueDelivery {
			_ = pub.EmitContinueDelivered(a.sessionID)
			a.pendingContinueDelivery = false
		}
		for _, msg := range consumePendingUserMessages(&a.local) {
			_ = pub.EmitSayDelivered(a.sessionID, msg)
		}
	}
	captureCurrentTurnHistoryStatusUpdates(a.overview(), a.sessionID, &a.local)
	history := BuildConversationHistoryMessages(a.overview(), a.sessionID, a.local)
	a.local.LLMParseErrors = nil
	a.local.SessionTreePrompted = true
	a.local.StatusUpdates = StatusUpdateState{}
	a.lastLLMRequestUnix = time.Now().UnixMilli()

	msgs := make([]LLMMessage, 0, 6+len(history))
	if strings.TrimSpace(sys) != "" {
		msgs = append(msgs, LLMMessage{Role: "system", Content: sys})
	}
	if strings.TrimSpace(devPolicy) != "" {
		msgs = append(msgs, LLMMessage{Role: "developer", Content: devPolicy})
	}
	if strings.TrimSpace(devContext) != "" {
		msgs = append(msgs, LLMMessage{Role: "developer", Content: devContext})
	}
	msgs = append(msgs, history...)
	if strings.TrimSpace(currentState) != "" {
		msgs = append(msgs, LLMMessage{Role: "developer", Content: currentState})
	}
	if strings.TrimSpace(devReturn) != "" {
		msgs = append(msgs, LLMMessage{Role: "developer", Content: devReturn})
	}
	return LLMRequest{Messages: msgs}
}

func discardAllPendingUserMessages(lc *LocalContext) []string {
	if lc == nil || len(lc.TurnBundles) == 0 {
		return nil
	}
	var discarded []string
	for i := range lc.TurnBundles {
		if lc.TurnBundles[i].Turn == 0 {
			continue
		}
		kept := lc.TurnBundles[i].UserMessages[:0]
		for _, msg := range lc.TurnBundles[i].UserMessages {
			if msg.Delivered {
				kept = append(kept, msg)
				continue
			}
			text := strings.TrimSpace(msg.Text)
			if text != "" {
				discarded = append(discarded, text)
			}
		}
		lc.TurnBundles[i].UserMessages = kept
	}
	return discarded
}

func discardUnansweredFutureTurnMessages(lc *LocalContext) []string {
	if lc == nil || len(lc.TurnBundles) == 0 {
		return nil
	}
	var discarded []string
	for i := range lc.TurnBundles {
		bundle := &lc.TurnBundles[i]
		if bundle.Turn <= lc.CurrentTurn || strings.TrimSpace(bundle.AssistantReply) != "" {
			continue
		}
		for _, msg := range bundle.UserMessages {
			text := strings.TrimSpace(msg.Text)
			if text != "" {
				discarded = append(discarded, text)
			}
		}
		bundle.UserMessages = nil
	}
	return discarded
}

func (a *Agent) compressHistoryForPrompt(ctx context.Context, manualTarget int) (string, string, string, string, string) {
	a.refreshPermissionGroups()
	a.refreshActionSnapshots(ctx)
	sys := BuildSystemPrompt(a.overview(), a.sessionID, a.local, a.permissionGroups)
	devPolicy := BuildDeveloperPolicyPrompt(a.permissionGroups)
	devContext := BuildDeveloperContextPrompt(a.overview(), a.sessionID)
	currentState := BuildDeveloperCurrentStatePrompt(a.overview(), a.sessionID, a.local)
	devReturn := BuildDeveloperReturnFormatPrompt(hasPendingUserMessages(a.local))
	fixed := nonEmptyPromptMessages(
		LLMMessage{Role: "system", Content: sys},
		LLMMessage{Role: "developer", Content: devPolicy},
		LLMMessage{Role: "developer", Content: devContext},
		LLMMessage{Role: "developer", Content: currentState},
		LLMMessage{Role: "developer", Content: devReturn},
	)
	if manualTarget > 0 {
		compressTurnBundleHistoryToTarget(&a.local, manualTarget, fixed...)
	} else {
		compressTurnBundleHistoryWithThresholds(&a.local, a.historyCompressionTriggerBudget(), a.historyCompressionTargetBudget(), fixed...)
	}
	return sys, devPolicy, devContext, currentState, devReturn
}

func (a *Agent) historyCompressionTriggerBudget() int {
	if a == nil || a.historyCompressionTriggerTokenBudget <= 0 {
		return DefaultHistoryCompressionTriggerTokenBudget()
	}
	return a.historyCompressionTriggerTokenBudget
}

func (a *Agent) historyCompressionTargetBudget() int {
	if a == nil || a.historyCompressionTargetTokenBudget <= 0 {
		return DefaultHistoryCompressionTargetTokenBudget()
	}
	return a.historyCompressionTargetTokenBudget
}

func scriptPlanItemsFromState(state PlanState) []action.ScriptPlanItem {
	if len(state.Items) == 0 {
		return nil
	}
	out := make([]action.ScriptPlanItem, 0, len(state.Items))
	for _, item := range state.Items {
		step := strings.TrimSpace(item.Step)
		status := strings.TrimSpace(item.Status)
		if step == "" || status == "" {
			continue
		}
		out = append(out, action.ScriptPlanItem{
			Step:   step,
			Status: status,
			Note:   strings.TrimSpace(item.Note),
		})
	}
	return out
}

func nonEmptyPromptMessages(msgs ...LLMMessage) []LLMMessage {
	out := make([]LLMMessage, 0, len(msgs))
	for _, msg := range msgs {
		if strings.TrimSpace(msg.Role) == "" || strings.TrimSpace(msg.Content) == "" {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func (a *Agent) nextLLMRequestID() string {
	a.nextLLMRequestSeq++
	return fmt.Sprintf("agent:%d:session:%d:req:%d", a.id, a.sessionID, a.nextLLMRequestSeq)
}

func (a *Agent) reasoningTurnForIncomingUserSay() uint64 {
	turn := a.local.CurrentTurn + 1
	if a.llmInFlight || strings.TrimSpace(a.activeLLMRequestID) != "" {
		turn++
	}
	// If there is already a future turn with undelivered user input waiting for
	// the next assistant reply, append into that same turn. But do not merge
	// back into an older turn whose user input was already delivered to a prior
	// LLM request and is merely waiting for a reply.
	for _, bundle := range a.local.TurnBundles {
		if bundle.Turn < turn {
			continue
		}
		if len(bundle.UserMessages) == 0 {
			continue
		}
		hasUndelivered := false
		for _, msg := range bundle.UserMessages {
			if !msg.Delivered {
				hasUndelivered = true
				break
			}
		}
		if strings.TrimSpace(bundle.AssistantReply) == "" && hasUndelivered {
			return bundle.Turn
		}
		if bundle.Turn >= turn {
			turn = bundle.Turn + 1
		}
	}
	return turn
}

func parseAgentLLMRequestSeq(requestID string) (uint64, bool) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return 0, false
	}
	var aid, sid, seq uint64
	if _, err := fmt.Sscanf(requestID, "agent:%d:session:%d:req:%d", &aid, &sid, &seq); err != nil || seq == 0 {
		return 0, false
	}
	return seq, true
}

func nextPendingUserMessage(lc LocalContext) (string, bool) {
	for _, bundle := range sortedTurnBundles(lc.TurnBundles) {
		if bundle.Turn <= lc.CurrentTurn {
			continue
		}
		if strings.TrimSpace(bundle.AssistantReply) != "" {
			continue
		}
		for _, msg := range bundle.UserMessages {
			text := strings.TrimSpace(msg.Text)
			if text != "" {
				return text, true
			}
		}
	}
	return "", false
}

func discardNextPendingUserMessage(lc *LocalContext, want string) {
	if lc == nil {
		return
	}
	want = strings.TrimSpace(want)
	if want == "" {
		return
	}
	for i := range lc.TurnBundles {
		if lc.TurnBundles[i].Turn <= lc.CurrentTurn || strings.TrimSpace(lc.TurnBundles[i].AssistantReply) != "" {
			continue
		}
		dst := lc.TurnBundles[i].UserMessages[:0]
		removed := false
		for _, msg := range lc.TurnBundles[i].UserMessages {
			text := strings.TrimSpace(msg.Text)
			if !removed && text == want {
				removed = true
				continue
			}
			dst = append(dst, msg)
		}
		lc.TurnBundles[i].UserMessages = dst
		if removed {
			// Drop an emptied future turn entirely so later SAY/CONTINUE cannot
			// resurrect the discarded pending message from a stale bundle.
			if len(lc.TurnBundles[i].UserMessages) == 0 {
				lc.TurnBundles = append(lc.TurnBundles[:i], lc.TurnBundles[i+1:]...)
			}
			return
		}
	}
}

func (a *Agent) refreshActionSnapshots(ctx context.Context) {
	if a == nil || len(a.local.ActionSnapshots) == 0 {
		return
	}
	updater, ok := a.overviewProvider.(actionSnapshotUpdater)
	if !ok {
		return
	}

	next := cloneActionSnapshots(a.local.ActionSnapshots)
	if next == nil {
		next = map[string]ActionSnapshot{}
	}
	for key, snap := range a.local.ActionSnapshots {
		if snap.ActionID == 0 {
			continue
		}
		state, rendered, err := updater.UpdateDetachedAction(ctx, snap.ActionID, nil)
		if err != nil {
			continue
		}
		refreshed := snap
		refreshed.Status = strings.TrimSpace(string(state.Status))
		if summary := strings.TrimSpace(rendered.Summary); summary != "" {
			refreshed.Summary = summary
		} else if summary := strings.TrimSpace(state.Summary); summary != "" {
			refreshed.Summary = summary
		} else if summary := strings.TrimSpace(state.Error); summary != "" {
			refreshed.Summary = summary
		}
		if renderKey := strings.TrimSpace(rendered.RenderKey); renderKey != "" {
			refreshed.RenderKey = renderKey
		}
		refreshed.Display = strings.TrimSpace(rendered.Display)
		refreshed.Output = cloneAnyMap(rendered.Output)
		setActionSnapshotTurnMetadata(a.local.CurrentTurn, snap, &refreshed)

		delete(next, key)
		if strings.EqualFold(refreshed.Status, string(tool.StatusRunning)) {
			nextKey := actionSnapshotKey(refreshed.ActionID, refreshed.RenderKey)
			if nextKey == "" {
				nextKey = key
			}
			next[nextKey] = refreshed
			continue
		}
		markActionUpdatedTurn(&a.local, refreshed.ActionID)
		if item, ok := actionEventFromSnapshotState(refreshed); ok {
			upsertActionEvent(&a.local, item)
		}
	}
	a.local.ActionSnapshots = next
	if len(a.local.ActionSnapshots) == 0 {
		a.local.ActionSnapshots = nil
	}
}

func cloneLocalContext(in LocalContext) LocalContext {
	out := in
	out.ActionSnapshots = cloneActionSnapshots(in.ActionSnapshots)
	out.ActionPolicies = cloneActionPolicyMap(in.ActionPolicies)
	out.TurnBundles = cloneTurnBundles(in.TurnBundles)
	out.ActionStartedTurns = cloneUint64Map(in.ActionStartedTurns)
	out.ActionUpdatedTurns = cloneUint64Map(in.ActionUpdatedTurns)
	out.DurableState = cloneDurableState(in.DurableState)
	out.PlanState = clonePlanState(in.PlanState)
	out.LLMParseErrors = append([]string(nil), in.LLMParseErrors...)
	return out
}

func markActionUpdatedTurn(lc *LocalContext, actionID uint64) {
	if lc == nil || actionID == 0 {
		return
	}
	if lc.ActionUpdatedTurns == nil {
		lc.ActionUpdatedTurns = map[uint64]uint64{}
	}
	lc.ActionUpdatedTurns[actionID] = lc.CurrentTurn
}

func pruneActionUpdatedTurns(lc *LocalContext) {
	if lc == nil || (len(lc.ActionUpdatedTurns) == 0 && len(lc.ActionStartedTurns) == 0) {
		return
	}
	keep := make(map[uint64]struct{}, len(lc.ActionUpdatedTurns)+len(lc.ActionStartedTurns))
	for _, snap := range lc.ActionSnapshots {
		if snap.ActionID != 0 {
			keep[snap.ActionID] = struct{}{}
		}
	}
	for _, bundle := range lc.TurnBundles {
		for _, item := range bundle.ActionEvents {
			if item.ActionID != 0 {
				keep[item.ActionID] = struct{}{}
			}
		}
	}
	for actionID := range lc.ActionUpdatedTurns {
		if _, ok := keep[actionID]; !ok {
			delete(lc.ActionUpdatedTurns, actionID)
		}
	}
	for actionID := range lc.ActionStartedTurns {
		if _, ok := keep[actionID]; !ok {
			delete(lc.ActionStartedTurns, actionID)
		}
	}
	for actionID := range lc.ActionPolicies {
		if _, ok := keep[actionID]; !ok {
			delete(lc.ActionPolicies, actionID)
		}
	}
	if len(lc.ActionUpdatedTurns) == 0 {
		lc.ActionUpdatedTurns = nil
	}
	if len(lc.ActionStartedTurns) == 0 {
		lc.ActionStartedTurns = nil
	}
	if len(lc.ActionPolicies) == 0 {
		lc.ActionPolicies = nil
	}
}

func actionSnapshotKey(actionID uint64, renderKey string) string {
	if key := strings.TrimSpace(renderKey); key != "" {
		return key
	}
	if actionID == 0 {
		return ""
	}
	return fmt.Sprintf("%d", actionID)
}

func actionPolicySnapshotFromProgress(p event.ActionProgressPayload) (ActionPolicySnapshot, bool) {
	if p.ActionID == 0 {
		return ActionPolicySnapshot{}, false
	}
	return ActionPolicySnapshot{
		ExecutionMode: strings.TrimSpace(p.ExecutionMode),
		Visibility:    strings.TrimSpace(p.Visibility),
		ClosePolicy:   strings.TrimSpace(p.ClosePolicy),
	}, true
}

func actionPolicySnapshotFromStart(p event.ActionStartPayload) (ActionPolicySnapshot, bool) {
	if p.ActionID == 0 {
		return ActionPolicySnapshot{}, false
	}
	return ActionPolicySnapshot{
		ExecutionMode: strings.TrimSpace(p.ExecutionMode),
		Visibility:    strings.TrimSpace(p.Visibility),
		ClosePolicy:   strings.TrimSpace(p.ClosePolicy),
	}, true
}

func shouldTrackPendingAction(p event.ActionStartPayload) bool {
	if p.ActionID == 0 {
		return false
	}
	if action.ActionVisibility(strings.TrimSpace(p.Visibility)) != action.VisibilityAttached {
		return false
	}
	switch action.ActionExecutionMode(strings.TrimSpace(p.ExecutionMode)) {
	case action.ExecutionAsync:
		return true
	default:
		return false
	}
}

func shouldTrackActionSnapshot(p event.ActionProgressPayload) bool {
	switch action.ActionVisibility(strings.TrimSpace(p.Visibility)) {
	case action.VisibilityAttached:
		return strings.EqualFold(strings.TrimSpace(p.Status), string(tool.StatusRunning))
	case action.VisibilityEphemeral:
		return false
	}
	if !isLegacyTrackedActionKind(p.Kind) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(p.Status), string(tool.StatusRunning))
}

func actionSnapshotFromProgress(p event.ActionProgressPayload) (string, ActionSnapshot, bool) {
	if !shouldTrackActionSnapshot(p) {
		return "", ActionSnapshot{}, false
	}
	key := actionSnapshotKey(p.ActionID, p.RenderKey)
	if key == "" {
		return "", ActionSnapshot{}, false
	}
	return key, ActionSnapshot{
		ActionID:      p.ActionID,
		Kind:          strings.TrimSpace(p.Kind),
		Name:          strings.TrimSpace(p.Name),
		Status:        strings.TrimSpace(p.Status),
		Summary:       strings.TrimSpace(p.Summary),
		RenderKey:     strings.TrimSpace(p.RenderKey),
		Display:       strings.TrimSpace(p.Display),
		Output:        cloneAnyMap(p.Output),
		ExecutionMode: strings.TrimSpace(p.ExecutionMode),
		Visibility:    strings.TrimSpace(p.Visibility),
		ClosePolicy:   strings.TrimSpace(p.ClosePolicy),
	}, true
}

func terminalLastInput(snapshot ActionSnapshot) string {
	if snapshot.Output == nil {
		return ""
	}
	if lastInput, _ := snapshot.Output["last_input"].(string); strings.TrimSpace(lastInput) != "" {
		return strings.TrimSpace(lastInput)
	}
	return ""
}

func setActionSnapshotTurnMetadata(currentTurn uint64, prev ActionSnapshot, next *ActionSnapshot) {
	if next == nil || next.Output == nil {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(next.Kind), string(action.KindTerminal)) {
		return
	}
	lastInput := terminalLastInput(*next)
	if lastInput == "" {
		return
	}
	if terminalLastInput(prev) != lastInput {
		next.Output["last_input_turn"] = currentTurn
		return
	}
	if prev.Output == nil {
		return
	}
	if turn, ok := prev.Output["last_input_turn"]; ok {
		next.Output["last_input_turn"] = turn
	}
}

func setActionSnapshotStartTurn(lc *LocalContext, prev ActionSnapshot, next *ActionSnapshot) {
	if lc == nil || next == nil || next.ActionID == 0 {
		return
	}
	switch {
	case prev.StartTurn != 0:
		next.StartTurn = prev.StartTurn
	case lc.ActionStartedTurns != nil && lc.ActionStartedTurns[next.ActionID] != 0:
		next.StartTurn = lc.ActionStartedTurns[next.ActionID]
	case lc.CurrentTurn != 0:
		next.StartTurn = lc.CurrentTurn
	}
}

func formatActionProgressSummary(p event.ActionProgressPayload) string {
	summary := strings.TrimSpace(p.Summary)
	name := strings.TrimSpace(p.Name)
	switch {
	case summary != "":
		return summary
	case name != "":
		return name
	default:
		return "action progress"
	}
}

func appendPreviousTurnActionID(ids []uint64, actionID uint64) []uint64 {
	if actionID == 0 {
		return ids
	}
	for _, existing := range ids {
		if existing == actionID {
			return ids
		}
	}
	return append(ids, actionID)
}

func formatActionTimeoutSummary(p event.ActionTimeoutPayload) string {
	name := strings.TrimSpace(p.Name)
	reason := strings.TrimSpace(p.Reason)
	if name == "" {
		if reason == "" {
			return "action timed out"
		}
		return "action timed out: " + reason
	}
	if reason == "" {
		return fmt.Sprintf("%s timed out", name)
	}
	return fmt.Sprintf("%s timed out: %s", name, reason)
}

func isLegacyTrackedActionKind(kind string) bool {
	switch action.ActionKind(strings.TrimSpace(kind)) {
	case action.KindFilesystem, action.KindWeb, action.KindTerminal:
		return true
	default:
		return false
	}
}

func removeActionSnapshotsByActionID(lc *LocalContext, actionID uint64) {
	if lc == nil || actionID == 0 || len(lc.ActionSnapshots) == 0 {
		return
	}
	for key, snap := range lc.ActionSnapshots {
		if snap.ActionID == actionID {
			delete(lc.ActionSnapshots, key)
		}
	}
	if len(lc.ActionSnapshots) == 0 {
		lc.ActionSnapshots = nil
	}
}

func (a *Agent) refreshPermissionGroups() {
	o := a.overview()
	role := session.RoleWorker
	base := NewPermissionGroupsForSessionRole(role)
	if t, ok := o.Graph.Get(a.sessionID); ok {
		base = NewPermissionGroupsForSessionRole(t.Role.Normalize())
	}
	if t, ok := o.Graph.Get(a.sessionID); ok && !t.Splittable {
		base.Deny(PermissionGroupSession)
		base.Deny(PermissionGroupControl)
	}
	a.permissionGroups = base
}

func (a *Agent) refreshBlocked() {
	a.recomputeControlStateLocked()
}

func (a *Agent) executionBlocked() bool {
	if a == nil {
		return false
	}
	return a.llmInFlight || a.awaitingReplyScriptResult
}

func (a *Agent) setStatusBlocked(v bool) {
	a.statusBlocked = v
	a.refreshBlocked()
}

func (a *Agent) addApprovalBlock(actionID uint64) {
	if actionID != 0 {
		a.pendingApprovalActionIDs[actionID] = struct{}{}
	}
	a.refreshBlocked()
}

func (a *Agent) removeApprovalBlock(actionID uint64) {
	if actionID != 0 {
		delete(a.pendingApprovalActionIDs, actionID)
	}
	a.refreshBlocked()
}

func (a *Agent) addDescendantApprovalBlock(sourceSessionID session.ID) {
	if sourceSessionID != 0 && sourceSessionID != a.sessionID {
		a.pendingDescendantBlockers[sourceSessionID] = struct{}{}
	}
	a.refreshBlocked()
}

func (a *Agent) removeDescendantApprovalBlock(sourceSessionID session.ID) {
	if sourceSessionID != 0 {
		delete(a.pendingDescendantBlockers, sourceSessionID)
	}
	a.refreshBlocked()
}

func (a *Agent) setLLMInFlight(v bool) {
	a.llmInFlight = v
	a.refreshBlocked()
}

func (a *Agent) setAwaitingReplyScriptResult(v bool) {
	a.awaitingReplyScriptResult = v
	a.refreshBlocked()
}

func (a *Agent) settleLLMWait(waitingOnReplyScript bool) {
	a.llmInFlight = false
	a.awaitingReplyScriptResult = waitingOnReplyScript
	a.refreshBlocked()
}

func (a *Agent) canResumeLLM() bool {
	return a.llmResumeRequested && !a.blocked && !a.llmInFlight && !a.awaitingReplyScriptResult && !a.exitParkRequested && !a.exitParked && len(a.mb) == 0
}

func (a *Agent) isSafePointLocked() bool {
	if a == nil {
		return false
	}
	return a.local.SelfStatus.State != llmreply.StateWorking
}

func (a *Agent) shouldResumeAfterUnblock(wasBlocked bool) bool {
	if a == nil || !wasBlocked || a.blocked || a.stopRequested || a.exitParkRequested || a.exitParked {
		return false
	}
	return a.local.SelfStatus.State == llmreply.StateWorking
}

func (a *Agent) exitParkReadyLocked() bool {
	if a == nil {
		return false
	}
	if !a.isSafePointLocked() {
		return false
	}
	if a.pendingContinueDelivery || a.llmResumeRequested {
		return false
	}
	return true
}

func (a *Agent) applyExitParkIfReadyLocked() bool {
	if a == nil || !a.exitParkRequested || a.exitParked || !a.exitParkReadyLocked() {
		return false
	}
	a.exitParked = true
	a.llmResumeRequested = false
	a.pendingContinueDelivery = false
	a.recomputeControlStateLocked()
	return true
}

func (a *Agent) canRemainNonWorkingLocked() bool {
	if a == nil || !a.statusBlocked {
		return false
	}
	if a.approvalBlocked || a.executionBlocked() {
		return false
	}
	if a.pendingContinueDelivery || a.llmResumeRequested {
		return false
	}
	return true
}

func (a *Agent) recomputeControlStateLocked() ControlState {
	if a == nil {
		return ControlState{}
	}
	a.approvalBlocked = len(a.pendingApprovalActionIDs) > 0 || len(a.pendingDescendantBlockers) > 0
	blocked := a.statusBlocked || a.approvalBlocked || a.executionBlocked()
	status := a.local.SelfStatus
	if status.State == "" {
		status.State = llmreply.StateIdle
	}
	if status.State != llmreply.StateWorking && !a.canRemainNonWorkingLocked() {
		status.State = llmreply.StateWorking
		if strings.TrimSpace(status.Target) == "" {
			status.Target = "continuing with pending work"
		}
	}
	a.local.SelfStatus = status
	a.blocked = blocked
	state := ControlState{
		Status:            status,
		Blocked:           blocked,
		SafePoint:         status.State != llmreply.StateWorking,
		ExitParkRequested: a.exitParkRequested,
		ExitParked:        a.exitParked,
	}
	a.statusMu.Lock()
	a.controlState = state
	a.statusMu.Unlock()
	return state
}

func (a *Agent) setAgentStatusLocked(status llmreply.AgentStatus) {
	if a == nil {
		return
	}
	a.local.SelfStatus = status
	a.recomputeControlStateLocked()
}

func (a *Agent) requestLLMResume() {
	a.llmResumeRequested = true
	select {
	case a.llmResumeCh <- struct{}{}:
	default:
	}
}

func stopReasonText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "stopped; waiting for SAY or CONTINUE to resume"
	}
	return fmt.Sprintf("stopped: %s; waiting for SAY or CONTINUE to resume", reason)
}

func interruptReasonText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "interrupting"
	}
	return fmt.Sprintf("interrupting: %s", reason)
}

func interruptedWaitingReasonText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "interrupted; waiting for SAY or CONTINUE to resume"
	}
	return fmt.Sprintf("interrupted: %s; waiting for SAY or CONTINUE to resume", reason)
}

func stoppingReasonText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "stopping; waiting to reach a safe point"
	}
	return fmt.Sprintf("stopping: %s; waiting to reach a safe point", reason)
}

func (a *Agent) clearStopRequest() {
	a.stopRequested = false
	a.stopReason = ""
}

func (a *Agent) queueStop(reason string) {
	a.stopRequested = true
	a.stopReason = stopReasonText(reason)
	if !a.isSafePointLocked() {
		a.local.SelfStatus.Target = stoppingReasonText(reason)
	}
}

func (a *Agent) applyPendingStopLocked() bool {
	if !a.stopRequested || a.executionBlocked() || a.approvalBlocked {
		return false
	}
	a.llmResumeRequested = false
	a.local.LLMParseErrors = nil
	a.setStatusBlocked(true)
	a.setAgentStatusLocked(llmreply.AgentStatus{
		State:  llmreply.StateIdle,
		Target: a.stopReason,
	})
	return true
}

func (a *Agent) tryRequestLLM(ctx context.Context) {
	if a.blocked || a.sessionID == 0 || a.llmRequester == nil || a.exitParkRequested || a.exitParked {
		return
	}
	a.setLLMInFlight(true)
	req := a.buildLLMRequest(ctx)
	req.RequestID = a.nextLLMRequestID()
	a.activeLLMRequestID = req.RequestID
	if err := a.llmRequester.RequestLLM(ctx, a.id, a.sessionID, req); err != nil {
		a.activeLLMRequestID = ""
		a.setLLMInFlight(false)
	}
	a.persistSessionState()
}

func (a *Agent) tryResumeLLM(ctx context.Context) {
	if !a.canResumeLLM() {
		return
	}
	if a.applyPendingStopLocked() {
		a.publishStatus(a.blocked)
		return
	}
	a.llmResumeRequested = false
	a.tryRequestLLM(ctx)
}

func (a *Agent) shouldDiscardReplyScriptProgressLocked(p event.ActionProgressPayload) bool {
	if a.discardReplyScriptTurn == 0 || !strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindScript)) {
		return false
	}
	if p.ActionID == 0 {
		return true
	}
	if turn, ok := a.local.ActionStartedTurns[p.ActionID]; ok && turn == a.discardReplyScriptTurn {
		return true
	}
	if turn, ok := a.local.ActionUpdatedTurns[p.ActionID]; ok && turn == a.discardReplyScriptTurn {
		return true
	}
	return false
}

func (a *Agent) clearDiscardedReplyScriptTurnLocked(actionID uint64) {
	if a.discardReplyScriptTurn == 0 {
		return
	}
	if actionID == 0 {
		a.discardReplyScriptTurn = 0
		return
	}
	if turn, ok := a.local.ActionStartedTurns[actionID]; ok && turn == a.discardReplyScriptTurn {
		a.discardReplyScriptTurn = 0
		return
	}
	if turn, ok := a.local.ActionUpdatedTurns[actionID]; ok && turn == a.discardReplyScriptTurn {
		a.discardReplyScriptTurn = 0
	}
}

func appendDiscardedMessages(dst []discardedUserMessage, msgs []string, reason string) []discardedUserMessage {
	reason = strings.TrimSpace(reason)
	for _, msg := range msgs {
		text := strings.TrimSpace(msg)
		if text == "" {
			continue
		}
		dst = append(dst, discardedUserMessage{Text: text, Reason: reason})
	}
	return dst
}

func (a *Agent) applyLoopEffects(ctx context.Context, effects loopEffects, emit func(action.Action)) {
	if effects.persist {
		a.persistSessionState()
	}
	if effects.publishStatus {
		a.publishStatus(false)
	}
	if speech := strings.TrimSpace(effects.publishSpeech); speech != "" {
		a.publishSpeech(speech)
	}
	if effects.diagnosticRequestID != "" {
		a.logDiagnosticSnapshot(effects.diagnosticRequestID)
	}
	for _, act := range effects.actions {
		emit(act)
	}
	if len(effects.discardedMessages) > 0 {
		if publisher, ok := a.overviewProvider.(sayDeliveryPublisher); ok {
			for _, msg := range effects.discardedMessages {
				if text := strings.TrimSpace(msg.Text); text != "" {
					_ = publisher.EmitSayDiscarded(a.sessionID, text, strings.TrimSpace(msg.Reason))
				}
			}
		}
	}
	if effects.requestLLMResume {
		a.requestLLMResume()
	}
	a.tryResumeLLM(ctx)
	if len(effects.cancelActionIDs) > 0 {
		if canceler, ok := a.overviewProvider.(detachedActionCanceler); ok {
			seen := map[uint64]struct{}{}
			for _, actionID := range effects.cancelActionIDs {
				if actionID == 0 {
					continue
				}
				if _, ok := seen[actionID]; ok {
					continue
				}
				seen[actionID] = struct{}{}
				_ = canceler.CancelDetachedAction(ctx, actionID, nil)
			}
		}
	}
}

func (a *Agent) processEventLocked(ctx context.Context, e event.Event) loopEffects {
	effects := loopEffects{}

	switch e.Type {
	case event.TypeAgentDiagnosticRequested:
		var p event.AgentDiagnosticRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			effects.diagnosticRequestID = p.RequestID
		}
		effects.shouldContinue = true
		return effects

	case event.TypeAgentCompressionRequested:
		var p event.AgentCompressionRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.compressHistoryForPrompt(ctx, p.TargetTokens)
		} else {
			a.compressHistoryForPrompt(ctx, 0)
		}
		effects.shouldContinue = true
		return effects

	case event.TypeActionStart:
		var p event.ActionStartPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			if p.ActionID != 0 {
				if a.local.ActionStartedTurns == nil {
					a.local.ActionStartedTurns = map[uint64]uint64{}
				}
				if a.local.ActionStartedTurns[p.ActionID] == 0 {
					a.local.ActionStartedTurns[p.ActionID] = a.local.CurrentTurn
				}
			}
			if policy, ok := actionPolicySnapshotFromStart(p); ok {
				if a.local.ActionPolicies == nil {
					a.local.ActionPolicies = map[uint64]ActionPolicySnapshot{}
				}
				a.local.ActionPolicies[p.ActionID] = policy
			}
			if shouldTrackPendingAction(p) {
				if a.pendingActionIDs == nil {
					a.pendingActionIDs = map[uint64]struct{}{}
				}
				a.pendingActionIDs[p.ActionID] = struct{}{}
			}
			effects.persist = true
		}

	case event.TypeSayRequested:
		if a.exitParkRequested || a.exitParked {
			effects.persist = true
			break
		}
		var p event.SayRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			msg := strings.TrimSpace(p.Message)
			appendTurnUserMessage(&a.local, a.reasoningTurnForIncomingUserSay(), msg)
			if a.stopRequested && !a.isSafePointLocked() {
				effects.persist = true
				break
			}
			a.clearStopRequest()
			if a.statusBlocked {
				a.local.SelfStatus.State = llmreply.StateWorking
				if strings.TrimSpace(a.local.SelfStatus.Target) == "" {
					a.local.SelfStatus.Target = "resuming after user input"
				}
			}
			a.setStatusBlocked(false)
			effects.publishStatus = true
			effects.requestLLMResume = true
			effects.persist = true
		}

	case event.TypeContinueRequested:
		if a.exitParkRequested || a.exitParked {
			effects.persist = true
			break
		}
		if a.stopRequested && !a.isSafePointLocked() {
			effects.persist = true
			break
		}
		if a.statusBlocked {
			a.clearStopRequest()
			a.pendingContinueDelivery = true
			a.local.SelfStatus.State = llmreply.StateWorking
			if strings.TrimSpace(a.local.SelfStatus.Target) == "" {
				a.local.SelfStatus.Target = "resuming after continue"
			}
			a.setStatusBlocked(false)
			effects.publishStatus = true
			effects.requestLLMResume = true
			effects.persist = true
		}

	case event.TypeStopRequested:
		var p event.StopRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.queueStop(p.Reason)
			if a.applyPendingStopLocked() {
				effects.publishStatus = true
			}
			effects.persist = true
		}

	case event.TypeInterruptRequested:
		var p event.InterruptRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.clearStopRequest()
			if requestID := strings.TrimSpace(a.activeLLMRequestID); requestID != "" {
				a.lastSettledRequestID = requestID
				if seq, ok := parseAgentLLMRequestSeq(requestID); ok {
					a.lastSettledRequestSeq = seq
				}
				a.activeLLMRequestID = ""
			}
			if a.awaitingReplyScriptResult && a.local.CurrentTurn != 0 {
				clearAssistantReplyInTurnBundle(&a.local, a.local.CurrentTurn)
				a.discardReplyScriptTurn = a.local.CurrentTurn
			}
			a.llmResumeRequested = false
			a.pendingContinueDelivery = false
			a.local.LLMParseErrors = nil
			effects.discardedMessages = appendDiscardedMessages(effects.discardedMessages, discardAllPendingUserMessages(&a.local), "session interrupted")
			effects.discardedMessages = appendDiscardedMessages(effects.discardedMessages, discardUnansweredFutureTurnMessages(&a.local), "session interrupted")
			seenCancel := map[uint64]struct{}{}
			for actionID := range a.pendingActionIDs {
				if actionID == 0 {
					continue
				}
				if _, seen := seenCancel[actionID]; seen {
					continue
				}
				seenCancel[actionID] = struct{}{}
				effects.cancelActionIDs = append(effects.cancelActionIDs, actionID)
			}
			for _, snap := range a.local.ActionSnapshots {
				if snap.ActionID == 0 {
					continue
				}
				if _, seen := seenCancel[snap.ActionID]; seen {
					continue
				}
				seenCancel[snap.ActionID] = struct{}{}
				effects.cancelActionIDs = append(effects.cancelActionIDs, snap.ActionID)
			}
			a.pendingApprovalActionIDs = map[uint64]struct{}{}
			a.pendingDescendantBlockers = map[session.ID]struct{}{}
			a.settleLLMWait(false)
			a.setStatusBlocked(true)
			a.setAgentStatusLocked(llmreply.AgentStatus{
				State:  llmreply.StateIdle,
				Target: interruptReasonText(p.Reason),
			})
			effects.publishStatus = true
			effects.persist = true
		}

	case event.TypeInterruptApplied:
		var p event.InterruptRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.setStatusBlocked(true)
			a.setAgentStatusLocked(llmreply.AgentStatus{
				State:  llmreply.StateIdle,
				Target: interruptedWaitingReasonText(p.Reason),
			})
			effects.publishStatus = true
			effects.persist = true
		}

	case event.TypeUserApprovalRequested:
		var p event.UserApprovalRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.addApprovalBlock(p.ActionID)
			effects.persist = true
		}
	case event.TypePermissionRequested:
		var p event.PermissionRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.addApprovalBlock(p.ActionID)
			effects.persist = true
		}
	case event.TypeUserApprovalGranted:
		var p event.UserApprovalGrantedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			wasBlocked := a.blocked
			a.removeApprovalBlock(p.ActionID)
			effects.requestLLMResume = a.shouldResumeAfterUnblock(wasBlocked)
			effects.persist = true
		}
	case event.TypeUserApprovalRejected:
		var p event.UserApprovalRejectedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			wasBlocked := a.blocked
			a.removeApprovalBlock(p.ActionID)
			effects.requestLLMResume = a.shouldResumeAfterUnblock(wasBlocked)
			effects.persist = true
		}
	case event.TypePermissionGranted:
		var p event.PermissionGrantedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			wasBlocked := a.blocked
			a.removeApprovalBlock(p.ActionID)
			effects.requestLLMResume = a.shouldResumeAfterUnblock(wasBlocked)
			effects.persist = true
		}
	case event.TypePermissionRejected:
		var p event.PermissionRejectedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			wasBlocked := a.blocked
			a.removeApprovalBlock(p.ActionID)
			effects.requestLLMResume = a.shouldResumeAfterUnblock(wasBlocked)
			effects.persist = true
		}
	case event.TypeSessionApprovalBlocked:
		var p event.SessionApprovalBlockedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			a.addDescendantApprovalBlock(session.ID(p.SourceSessionID))
			markSessionTreeStatusUpdate(&a.local)
			effects.persist = true
		}
	case event.TypeSessionApprovalUnblocked:
		var p event.SessionApprovalUnblockedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			wasBlocked := a.blocked
			a.removeDescendantApprovalBlock(session.ID(p.SourceSessionID))
			markSessionTreeStatusUpdate(&a.local)
			effects.requestLLMResume = a.shouldResumeAfterUnblock(wasBlocked)
			effects.persist = true
		}
	case event.TypeStatusUpdated, event.TypeSessionStatusChanged, event.TypeSessionCreated, event.TypeSessionDeleted, event.TypePatchApplied, event.TypePatchRejected:
		markSessionTreeStatusUpdate(&a.local)

	case event.TypeActionProgress:
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			if a.shouldDiscardReplyScriptProgressLocked(p) {
				a.clearDiscardedReplyScriptTurnLocked(p.ActionID)
				effects.shouldContinue = true
				return effects
			}
			isCompletedScript := strings.TrimSpace(p.Kind) == string(action.KindScript) && strings.TrimSpace(p.Status) == "completed"
			isErroredScript := strings.TrimSpace(p.Kind) == string(action.KindScript) && strings.TrimSpace(p.Status) == string(tool.StatusErrored)
			isFinishedScript := isCompletedScript || isErroredScript
			if p.ActionID != 0 {
				delete(a.pendingActionIDs, p.ActionID)
			}
			markSupersededActionEventsByProgress(&a.local, p)
			markActionUpdatedTurn(&a.local, p.ActionID)
			if policy, ok := actionPolicySnapshotFromProgress(p); ok {
				if a.local.ActionPolicies == nil {
					a.local.ActionPolicies = map[uint64]ActionPolicySnapshot{}
				}
				a.local.ActionPolicies[p.ActionID] = policy
			}
			if key, snap, ok := actionSnapshotFromProgress(p); ok {
				if a.local.ActionSnapshots == nil {
					a.local.ActionSnapshots = map[string]ActionSnapshot{}
				}
				setActionSnapshotTurnMetadata(a.local.CurrentTurn, a.local.ActionSnapshots[key], &snap)
				setActionSnapshotStartTurn(&a.local, a.local.ActionSnapshots[key], &snap)
				a.local.ActionSnapshots[key] = snap
			} else if a.local.ActionSnapshots != nil {
				removeActionSnapshotsByActionID(&a.local, p.ActionID)
			}
			if applyDurableUpdateOutput(&a.local, a.local.CurrentTurn, p) {
				effects.requestLLMResume = true
				effects.persist = true
			}
			if applyPlanUpdateOutput(&a.local, p) {
				effects.requestLLMResume = true
				effects.persist = true
			}
			if strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindSession)) {
				markSessionTreeStatusUpdate(&a.local)
				effects.requestLLMResume = true
				effects.persist = true
			}
			if item, ok := actionEventFromProgress(p); ok {
				upsertActionEvent(&a.local, item)
			}
			if a.awaitingReplyScriptResult && isFinishedScript {
				a.setAwaitingReplyScriptResult(false)
				a.local.LLMParseErrors = nil
				if isCompletedScript {
					effects.requestLLMResume = a.local.SelfStatus.State == llmreply.StateWorking
				} else {
					a.setStatusBlocked(false)
					a.setAgentStatusLocked(llmreply.AgentStatus{State: llmreply.StateWorking, Target: "script failed; reviewing error output"})
					effects.publishStatus = true
					effects.requestLLMResume = true
				}
			} else if isErroredScript {
				if a.awaitingReplyScriptResult {
					a.setAwaitingReplyScriptResult(false)
				}
				effects.requestLLMResume = a.local.SelfStatus.State == llmreply.StateWorking
			}
			if !strings.EqualFold(strings.TrimSpace(p.Status), string(tool.StatusRunning)) {
				effects.persist = true
			}
		}

	case event.TypeActionEnd:
		var p event.ActionEndPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil && p.ActionID != 0 {
			wasBlocked := a.blocked
			if a.awaitingReplyScriptResult && strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindScript)) {
				a.setAwaitingReplyScriptResult(false)
			}
			if a.discardReplyScriptTurn != 0 && strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindScript)) {
				a.clearDiscardedReplyScriptTurnLocked(p.ActionID)
			}
			delete(a.local.ActionStartedTurns, p.ActionID)
			delete(a.pendingActionIDs, p.ActionID)
			removeActionSnapshotsByActionID(&a.local, p.ActionID)
			effects.requestLLMResume = a.shouldResumeAfterUnblock(wasBlocked)
			effects.persist = true
		}

	case event.TypeActionTimeout:
		var p event.ActionTimeoutPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			if p.ActionID != 0 {
				wasBlocked := a.blocked
				if a.awaitingReplyScriptResult && strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindScript)) {
					a.setAwaitingReplyScriptResult(false)
				}
				delete(a.local.ActionStartedTurns, p.ActionID)
				delete(a.pendingActionIDs, p.ActionID)
				effects.requestLLMResume = effects.requestLLMResume || a.shouldResumeAfterUnblock(wasBlocked)
			}
			markActionUpdatedTurn(&a.local, p.ActionID)
			if item, ok := actionEventFromTimeout(p, a.local.ActionPolicies[p.ActionID]); ok {
				upsertActionEvent(&a.local, item)
				effects.requestLLMResume = true
			}
			removeActionSnapshotsByActionID(&a.local, p.ActionID)
			effects.persist = true
		}

	case event.TypeLLMResultReady:
		var p event.LLMResultReadyPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			zap.L().Error("Failed to parse LLMResultReady payload", zap.Error(err), zap.ByteString("payload", e.Payload))
			effects.shouldContinue = true
			return effects
		}
		requestID := strings.TrimSpace(p.RequestID)
		if requestID != "" {
			if strings.TrimSpace(a.activeLLMRequestID) != "" && requestID != strings.TrimSpace(a.activeLLMRequestID) {
				effects.shouldContinue = true
				return effects
			}
			if strings.TrimSpace(a.activeLLMRequestID) == "" {
				if requestID == strings.TrimSpace(a.lastSettledRequestID) {
					effects.shouldContinue = true
					return effects
				}
				if seq, ok := parseAgentLLMRequestSeq(requestID); ok && seq <= a.lastSettledRequestSeq {
					effects.shouldContinue = true
					return effects
				}
			}
		}
		if requestID != "" {
			a.lastSettledRequestID = requestID
			if seq, ok := parseAgentLLMRequestSeq(requestID); ok {
				a.lastSettledRequestSeq = seq
			}
			if requestID == strings.TrimSpace(a.activeLLMRequestID) {
				a.activeLLMRequestID = ""
			}
		}
		replyText := strings.TrimSpace(strings.ReplaceAll(p.Text, "\r\n", "\n"))
		if replyText == "" {
			a.settleLLMWait(false)
			a.local.LLMParseErrors = []string{"LLM returned an empty response; retrying with the same session context."}
			a.setStatusBlocked(false)
			a.setAgentStatusLocked(llmreply.AgentStatus{State: llmreply.StateWorking, Target: "LLM returned empty response; retrying"})
			effects.publishStatus = true
			effects.requestLLMResume = true
			effects.persist = true
			break
		}
		parsed := llmreply.ParseLLMReply(replyText)
		a.local.CurrentTurn++
		acceptedReplyText, acceptedReplyErr := llmreply.AcceptedReplyText(replyText)
		if acceptedReplyErr != nil {
			acceptedReplyText = replyText
		}
		storeAssistantReplyInTurnBundle(&a.local, a.local.CurrentTurn, acceptedReplyText, parsed.Status.Speech)
		if len(parsed.ParseErrors) > 0 {
			a.settleLLMWait(false)
			a.local.LLMParseErrors = append([]string(nil), parsed.ParseErrors...)
			storeTurnParseErrors(&a.local, a.local.CurrentTurn, parsed.ParseErrors)
			a.setStatusBlocked(false)
			a.setAgentStatusLocked(llmreply.AgentStatus{State: llmreply.StateWorking, Target: "LLM reply parse failed; retrying"})
			effects.publishStatus = true
			effects.requestLLMResume = true
			effects.persist = true
			break
		}

		a.local.LLMParseErrors = nil
		storeTurnParseErrors(&a.local, a.local.CurrentTurn, nil)
		statusBlocks := parsed.Status.State == llmreply.StateIdle || parsed.Status.State == llmreply.StateFinished || parsed.Status.State == llmreply.StateRequestDecision
		if parsed.Status.State == llmreply.StateRequestDecision {
			effects.discardedMessages = appendDiscardedMessages(effects.discardedMessages, discardAllPendingUserMessages(&a.local), "assistant requested user decision")
		}
		if strings.TrimSpace(parsed.Script) == "" {
			a.settleLLMWait(false)
		} else {
			a.settleLLMWait(true)
		}
		a.setStatusBlocked(statusBlocks)
		a.setAgentStatusLocked(parsed.Status)
		effects.publishStatus = true
		effects.publishSpeech = parsed.Status.Speech
		a.refreshPermissionGroups()
		if (parsed.Status.State == llmreply.StateIdle || parsed.Status.State == llmreply.StateFinished) && hasPendingUserMessages(a.local) {
			a.setAgentStatusLocked(llmreply.AgentStatus{
				State:  llmreply.StateWorking,
				Target: "continuing with pending user input",
			})
			a.setStatusBlocked(false)
			effects.publishStatus = true
			effects.requestLLMResume = true
			effects.persist = true
			break
		}

		if strings.TrimSpace(parsed.Script) == "" {
			effects.requestLLMResume = parsed.Status.State == llmreply.StateWorking
			effects.persist = true
			break
		}

		effects.actions = append(effects.actions, action.NewScriptActionWithPlan(parsed.Script, scriptPlanItemsFromState(a.local.PlanState)))
		effects.persist = true

	case event.TypeLLMFailed:
		var p event.LLMFailedPayload
		if err := json.Unmarshal(e.Payload, &p); err == nil {
			requestID := strings.TrimSpace(p.RequestID)
			if requestID != "" {
				if strings.TrimSpace(a.activeLLMRequestID) != "" && requestID != strings.TrimSpace(a.activeLLMRequestID) {
					effects.shouldContinue = true
					return effects
				}
				if strings.TrimSpace(a.activeLLMRequestID) == "" {
					if requestID == strings.TrimSpace(a.lastSettledRequestID) {
						effects.shouldContinue = true
						return effects
					}
					if seq, ok := parseAgentLLMRequestSeq(requestID); ok && seq <= a.lastSettledRequestSeq {
						effects.shouldContinue = true
						return effects
					}
				}
			}
			a.settleLLMWait(false)
			if requestID != "" {
				a.lastSettledRequestID = requestID
				if seq, ok := parseAgentLLMRequestSeq(requestID); ok {
					a.lastSettledRequestSeq = seq
				}
				if requestID == strings.TrimSpace(a.activeLLMRequestID) {
					a.activeLLMRequestID = ""
				}
			}
			reason := strings.TrimSpace(p.Reason)
			if reason == "" {
				reason = "LLM request failed; waiting for SAY or CONTINUE to resume"
			}
			if p.Retryable || strings.Contains(strings.ToLower(reason), "deadline exceeded") || strings.Contains(strings.ToLower(reason), "timeout") {
				reason = "LLM request timed out; waiting for SAY or CONTINUE to resume"
			}
			a.setStatusBlocked(true)
			a.setAgentStatusLocked(llmreply.AgentStatus{
				State:  llmreply.StateIdle,
				Target: reason,
			})
			effects.publishStatus = true
			effects.persist = true
		}
	}

	if a.applyPendingStopLocked() {
		effects.requestLLMResume = false
		effects.publishStatus = true
		effects.persist = true
	}
	if a.applyExitParkIfReadyLocked() {
		effects.requestLLMResume = false
		effects.publishStatus = true
		effects.persist = true
	}
	return effects
}

func (a *Agent) Run(ctx context.Context, emit func(action.Action)) {
	processEvent := func(e event.Event) {
		a.localMu.Lock()
		effects := a.processEventLocked(ctx, e)
		a.localMu.Unlock()
		a.applyLoopEffects(ctx, effects, emit)
	}

outer:
	for {
		if a.ExitParked() {
			select {
			case <-ctx.Done():
				return
			case <-a.unparkCh:
				continue
			}
		}

		for {
			select {
			case <-ctx.Done():
				return
			case e := <-a.mb:
				processEvent(e)
				if a.ExitParked() {
					continue outer
				}
				continue
			default:
			}
			break
		}

		select {
		case <-ctx.Done():
			return
		case e := <-a.mb:
			processEvent(e)
			if a.ExitParked() {
				continue
			}
		case <-a.llmResumeCh:
			a.tryResumeLLM(ctx)
		}
	}
}
