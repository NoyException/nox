package llmprompt

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

type LocalContext = promptstate.LocalContext
type TurnBundle = promptstate.TurnBundle
type ActionEventEntry = promptstate.ActionEventEntry
type TurnUserMessage = promptstate.TurnUserMessage
type ScriptOutputLogEntry = promptstate.ScriptOutputLogEntry
type ScriptOutputEntry = promptstate.ScriptOutputEntry
type ActionEventKind = promptstate.ActionEventKind
type DurableState = promptstate.DurableState
type DurableAssumptionState = promptstate.DurableAssumptionState
type DurableDecisionState = promptstate.DurableDecisionState
type DurableOpenThreadState = promptstate.DurableOpenThreadState
type DurableDeltaEntry = promptstate.DurableDeltaEntry
type PlanItemState = promptstate.PlanItemState
type PlanState = promptstate.PlanState
type PatchDeltaEntry = promptstate.PatchDeltaEntry
type SessionTreeLineState = promptstate.SessionTreeLineState
type ChildSessionStatusState = promptstate.ChildSessionStatusState
type SessionDeltaEntry = promptstate.SessionDeltaEntry
type PlanDeltaEntry = promptstate.PlanDeltaEntry
type PermissionGroups = promptstate.PermissionSnapshot
type PermissionGroup = promptstate.PermissionGroup

var cloneDurableState = promptstate.CloneDurableState
var clonePlanDeltas = promptstate.ClonePlanDeltas
var clonePatchDeltas = promptstate.ClonePatchDeltas
var cloneSessionDeltas = promptstate.CloneSessionDeltas
var cloneScriptOutputs = promptstate.CloneScriptOutputEntries

func allocateHistorySeq(lc *LocalContext) uint64 {
	if lc == nil {
		return 0
	}
	lc.NextHistorySeq++
	return lc.NextHistorySeq
}

const (
	ActionEventKindResult  = promptstate.ActionEventKindResult
	PermissionGroupFS      = promptstate.PermissionGroupFS
	PermissionGroupMatcher = promptstate.PermissionGroupMatcher
	PermissionGroupPlan    = promptstate.PermissionGroupPlan
	PermissionGroupLog     = promptstate.PermissionGroupLog
	PermissionGroupQuota   = promptstate.PermissionGroupQuota
	PermissionGroupCode    = promptstate.PermissionGroupCode
	PermissionGroupWeb     = promptstate.PermissionGroupWeb
	PermissionGroupSession = promptstate.PermissionGroupSession
	PermissionGroupDurable = promptstate.PermissionGroupDurable
	PermissionGroupTerm    = promptstate.PermissionGroupTerm
	PermissionGroupControl = promptstate.PermissionGroupControl
)

func allowPermission(permissionGroups *PermissionGroups, group PermissionGroup) bool {
	return permissionGroups == nil || permissionGroups.Allows(group)
}

func allActionEvents(lc LocalContext) []ActionEventEntry {
	return promptstate.AllActionEvents(lc)
}

func cloneActionEvents(in []ActionEventEntry) []ActionEventEntry {
	return promptstate.CloneActionEvents(in)
}

func ensureTurnBundleIndex(lc *LocalContext, turn uint64) int {
	if lc == nil {
		return -1
	}
	for i := range lc.TurnBundles {
		if lc.TurnBundles[i].Turn == turn {
			return i
		}
	}
	lc.TurnBundles = append(lc.TurnBundles, TurnBundle{Turn: turn})
	for i := range lc.TurnBundles {
		if lc.TurnBundles[i].Turn == turn {
			return i
		}
	}
	return -1
}

func durableStateEmpty(state DurableState) bool {
	return strings.TrimSpace(state.SpokenLanguage) == "" &&
		strings.TrimSpace(state.Objective) == "" &&
		len(state.Assumptions) == 0 &&
		len(state.Decisions) == 0 &&
		len(state.OpenThreads) == 0
}

func BuildHistoryMessagesFromBundles(overview *session.Overview, sid session.ID, lc LocalContext, replyProtocol llmreply.Protocol, permissionGroups *PermissionGroups) []session.LLMMessage {
	if len(lc.TurnBundles) == 0 {
		return nil
	}
	sorted := sortedTurnBundles(lc.TurnBundles)
	msgs := make([]session.LLMMessage, 0, len(sorted)*3)
	for _, bundle := range sorted {
		if bundle.Compressed {
			if rendered := RenderCompressedTurnBundleWithContext(bundle, lc); rendered != "" {
				msgs = append(msgs, content.NewTextMessage("developer", rendered))
			}
			continue
		}
		for _, userMsg := range bundle.UserMessages {
			if userMsg.HasContent() {
				msgs = append(msgs, session.LLMMessage{
					Role:  "user",
					Parts: content.CloneParts(userMsg.Parts),
				})
			}
		}
		if transcript, role := renderTurnTranscript(bundle, replyProtocol); transcript != "" {
			msgs = append(msgs, content.NewTextMessage(role, transcript))
		}
		historyLC := lc
		historyLC.TurnBundles = sorted
		if updates := renderTurnHistoryUpdateParts(overview, sid, bundle, historyLC, permissionGroups); content.HasUsableParts(updates) {
			msgs = append(msgs, session.LLMMessage{
				Role:  "developer",
				Parts: content.CloneParts(updates),
			})
		}
	}
	return msgs
}

func buildHistoryMessagesFromBundles(overview *session.Overview, sid session.ID, lc LocalContext, replyProtocol llmreply.Protocol, permissionGroups *PermissionGroups) []session.LLMMessage {
	return BuildHistoryMessagesFromBundles(overview, sid, lc, replyProtocol, permissionGroups)
}

func applyDurablePayloadToState(state *DurableState, payload action.DurablePayload) {
	if state == nil {
		return
	}
	switch payload.Method {
	case action.DurableMethodSetSpokenLanguage:
		state.SpokenLanguage = strings.TrimSpace(payload.SpokenLanguage)
	case action.DurableMethodSetObjective:
		state.Objective = strings.TrimSpace(payload.Objective)
	case action.DurableMethodAddAssumption:
		upsertDurableAssumption(state, DurableAssumptionState{
			ID:     strings.TrimSpace(payload.AssumptionID),
			Status: "active",
			Text:   strings.TrimSpace(payload.Text),
		})
	case action.DurableMethodValidateAssumption:
		updateDurableAssumptionStatus(state, strings.TrimSpace(payload.AssumptionID), "validated", "")
	case action.DurableMethodInvalidateAssumption:
		updateDurableAssumptionStatus(state, strings.TrimSpace(payload.AssumptionID), "invalidated", strings.TrimSpace(payload.Reason))
	case action.DurableMethodAcceptDecision:
		upsertDurableDecision(state, DurableDecisionState{
			ID:     strings.TrimSpace(payload.DecisionID),
			Status: "accepted",
			Text:   strings.TrimSpace(payload.Text),
			Basis:  strings.TrimSpace(payload.Basis),
		})
	case action.DurableMethodRejectDecision:
		upsertDurableDecision(state, DurableDecisionState{
			ID:     strings.TrimSpace(payload.DecisionID),
			Status: "rejected",
			Text:   strings.TrimSpace(payload.Text),
			Reason: strings.TrimSpace(payload.Reason),
		})
	case action.DurableMethodRetractDecision:
		removeDurableDecision(state, strings.TrimSpace(payload.DecisionID))
	case action.DurableMethodAddThread:
		upsertOpenThread(state, DurableOpenThreadState{
			ID:   strings.TrimSpace(payload.ThreadID),
			Text: strings.TrimSpace(payload.Text),
		})
	case action.DurableMethodResolveThread, action.DurableMethodDropThread:
		removeOpenThread(state, strings.TrimSpace(payload.ThreadID))
	}
}

func upsertDurableAssumption(state *DurableState, item DurableAssumptionState) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	item.ID = id
	item.Status = strings.TrimSpace(item.Status)
	item.Text = strings.TrimSpace(item.Text)
	item.Note = strings.TrimSpace(item.Note)
	for i := range state.Assumptions {
		if state.Assumptions[i].ID == id {
			state.Assumptions[i] = item
			return
		}
	}
	state.Assumptions = append(state.Assumptions, item)
}

func updateDurableAssumptionStatus(state *DurableState, assumptionID, status, note string) {
	if state == nil || assumptionID == "" {
		return
	}
	for i := range state.Assumptions {
		if state.Assumptions[i].ID != assumptionID {
			continue
		}
		state.Assumptions[i].Status = status
		if strings.TrimSpace(note) != "" {
			state.Assumptions[i].Note = strings.TrimSpace(note)
		}
		return
	}
}

func upsertDurableDecision(state *DurableState, item DurableDecisionState) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	item.ID = id
	item.Status = strings.TrimSpace(item.Status)
	item.Text = strings.TrimSpace(item.Text)
	item.Basis = strings.TrimSpace(item.Basis)
	item.Reason = strings.TrimSpace(item.Reason)
	for i := range state.Decisions {
		if state.Decisions[i].ID == id {
			state.Decisions[i] = item
			return
		}
	}
	state.Decisions = append(state.Decisions, item)
}

func removeDurableDecision(state *DurableState, decisionID string) {
	if state == nil || decisionID == "" {
		return
	}
	out := state.Decisions[:0]
	for _, item := range state.Decisions {
		if item.ID != decisionID {
			out = append(out, item)
		}
	}
	state.Decisions = out
}

func upsertOpenThread(state *DurableState, item DurableOpenThreadState) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	item.ID = id
	item.Text = strings.TrimSpace(item.Text)
	for i := range state.OpenThreads {
		if state.OpenThreads[i].ID == id {
			state.OpenThreads[i] = item
			return
		}
	}
	state.OpenThreads = append(state.OpenThreads, item)
}

func removeOpenThread(state *DurableState, id string) {
	if state == nil || id == "" {
		return
	}
	out := state.OpenThreads[:0]
	for _, item := range state.OpenThreads {
		if item.ID != id {
			out = append(out, item)
		}
	}
	state.OpenThreads = out
}

func renderCompressedTurnBundle(bundle TurnBundle) string {
	return RenderCompressedTurnBundle(bundle)
}

func RenderCompressedTurnBundle(bundle TurnBundle) string {
	return RenderCompressedTurnBundleWithContext(bundle, LocalContext{TurnBundles: []TurnBundle{bundle}})
}

func RenderCompressedTurnBundleWithContext(bundle TurnBundle, lc LocalContext) string {
	sections := make([]string, 0, 4)
	if block := renderPatchDeltasBlock(storedOrDerivedTurnPatchDeltas(bundle)); block != "" {
		sections = append(sections, block)
	}
	sections = append(sections, storedTurnHistoryStatusUpdates(bundle, lc)...)
	if len(sections) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Compressed History %d", bundle.Turn)
	b.WriteString("\n\n")
	b.WriteString(strings.Join(sections, "\n\n"))
	return strings.TrimSpace(b.String())
}

func Assemble(overview *session.Overview, sid session.ID, req promptstate.Request, replyProtocol llmreply.Protocol) ([]session.LLMMessage, error) {
	if !replyProtocol.IsValid() {
		return nil, fmt.Errorf("llmprompt: invalid reply protocol %q", replyProtocol)
	}
	role := session.RoleWorker
	if overview != nil && overview.Graph != nil {
		if current, ok := overview.Graph.Get(sid); ok && current != nil {
			role = current.Role
		}
	}
	sys := BuildSystemPrompt(overview, sid, req.LocalContext, &req.Permissions)
	devPolicy := BuildDeveloperPolicyPrompt(role, &req.Permissions, replyProtocol)
	devContext := BuildDeveloperContextPrompt(overview, sid, &req.Permissions)
	currentState := BuildDeveloperCurrentStatePrompt(overview, sid, req.LocalContext, req.ToolAvailability, replyProtocol)
	devReturn, err := BuildDeveloperReturnFormatPrompt(replyProtocol, HasPendingUserMessages(req.LocalContext))
	if err != nil {
		return nil, err
	}
	history := BuildConversationHistoryMessages(overview, sid, req.LocalContext, replyProtocol, &req.Permissions)

	msgs := make([]session.LLMMessage, 0, 6+len(history))
	if strings.TrimSpace(sys) != "" {
		msgs = append(msgs, content.NewTextMessage("system", sys))
	}
	if strings.TrimSpace(devPolicy) != "" {
		msgs = append(msgs, content.NewTextMessage("developer", devPolicy))
	}
	if strings.TrimSpace(devContext) != "" {
		msgs = append(msgs, content.NewTextMessage("developer", devContext))
	}
	msgs = append(msgs, history...)
	if strings.TrimSpace(currentState) != "" {
		msgs = append(msgs, content.NewTextMessage("developer", currentState))
	}
	if strings.TrimSpace(devReturn) != "" {
		msgs = append(msgs, content.NewTextMessage("developer", devReturn))
	}
	return msgs, nil
}
