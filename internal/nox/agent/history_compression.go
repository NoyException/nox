package agent

import (
	"context"
	"sort"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

type toolRegistryProvider interface {
	ToolRegistry() *tool.Registry
}

type promptToolAvailabilityProvider interface {
	PromptToolAvailability(sid session.ID, base []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus
}

const (
	historyCompressionTriggerTokenBudget = 192000
	historyCompressionTargetTokenBudget  = 20000
	historyCompressionMessageOverhead    = 12
)

type CompressionConfig struct {
	HistoryTriggerTokenBudget int
	HistoryTargetTokenBudget  int
}

type AgentOptions struct {
	Compression CompressionConfig
}

func DefaultHistoryCompressionTriggerTokenBudget() int {
	return historyCompressionTriggerTokenBudget
}

func DefaultHistoryCompressionTargetTokenBudget() int {
	return historyCompressionTargetTokenBudget
}

func compressTurnBundleHistory(lc *LocalContext, fixedMessages ...session.LLMMessage) {
	compressTurnBundleHistoryWithThresholds(
		lc,
		historyCompressionTriggerTokenBudget,
		historyCompressionTargetTokenBudget,
		nil,
		fixedMessages...,
	)
}

func compressTurnBundleHistoryWithThresholds(lc *LocalContext, triggerBudget, targetBudget int, estimator func([]session.LLMMessage) int, fixedMessages ...session.LLMMessage) {
	if lc == nil || triggerBudget <= 0 || targetBudget <= 0 || len(lc.TurnBundles) == 0 {
		return
	}
	if targetBudget > triggerBudget {
		targetBudget = triggerBudget
	}
	bundles := sortedTurnBundles(lc.TurnBundles)
	latestAssistantTurn := latestAssistantBundleTurn(bundles)
	updated := cloneTurnBundles(bundles)
	if estimatePromptTokenUsage(fixedMessages, updated, estimator) <= triggerBudget {
		return
	}

	changed := false
	for i := 0; i < len(updated); i++ {
		bundle := updated[i]
		if !turnBundleEligibleForCompression(bundle, latestAssistantTurn) {
			continue
		}
		updated[i] = compressTurnBundle(bundle)
		changed = true
		if estimatePromptTokenUsage(fixedMessages, updated, estimator) <= targetBudget {
			break
		}
	}
	if changed {
		sort.Slice(updated, func(i, j int) bool { return updated[i].Turn < updated[j].Turn })
		lc.TurnBundles = updated
	}
}

func compressTurnBundleHistoryToTarget(lc *LocalContext, targetBudget int, estimator func([]session.LLMMessage) int, fixedMessages ...session.LLMMessage) {
	if lc == nil || targetBudget <= 0 || len(lc.TurnBundles) == 0 {
		return
	}
	bundles := sortedTurnBundles(lc.TurnBundles)
	latestAssistantTurn := latestAssistantBundleTurn(bundles)
	updated := cloneTurnBundles(bundles)
	changed := false
	for i := 0; i < len(updated); i++ {
		if estimatePromptTokenUsage(fixedMessages, updated, estimator) <= targetBudget {
			break
		}
		bundle := updated[i]
		if !turnBundleEligibleForCompression(bundle, latestAssistantTurn) {
			continue
		}
		updated[i] = compressTurnBundle(bundle)
		changed = true
	}
	if changed {
		sort.Slice(updated, func(i, j int) bool { return updated[i].Turn < updated[j].Turn })
		lc.TurnBundles = updated
	}
}

func turnBundleEligibleForCompression(bundle TurnBundle, latestAssistantTurn uint64) bool {
	if bundle.Compressed || bundle.Turn == 0 {
		return false
	}
	if latestAssistantTurn != 0 && bundle.Turn >= latestAssistantTurn {
		return false
	}
	return len(bundle.UserMessages) > 0 ||
		bundle.Reply != nil ||
		len(bundle.ActionEvents) > 0
}

func compressTurnBundle(bundle TurnBundle) TurnBundle {
	return TurnBundle{
		Turn:          bundle.Turn,
		ScriptOutputs: cloneScriptOutputs(bundle.ScriptOutputs),
		PatchDeltas:   compressedTurnPatchDeltas(bundle),
		SessionDeltas: cloneSessionDeltas(bundle.SessionDeltas),
		PlanDeltas:    clonePlanDeltas(bundle.PlanDeltas),
		DurableDeltas: cloneDurableDeltas(bundle.DurableDeltas),
		Compressed:    true,
	}
}

func estimatePromptTokenUsage(fixedMessages []session.LLMMessage, bundles []TurnBundle, estimator func([]session.LLMMessage) int) int {
	allMessages := make([]session.LLMMessage, 0, len(fixedMessages)+len(bundles)*3)
	allMessages = append(allMessages, fixedMessages...)
	allMessages = append(allMessages, buildHistoryMessagesFromBundles(nil, 0, LocalContext{TurnBundles: bundles}, nil)...)
	if estimator != nil {
		return estimator(allMessages)
	}
	totalTokens := 0
	for _, msg := range allMessages {
		totalTokens += msg.ApproxPromptTokenCost()
	}
	totalMsgs := len(allMessages)
	totalTokens += totalMsgs * historyCompressionMessageOverhead
	return totalTokens
}

func buildHistoryMessagesFromBundles(overview *session.Overview, sid session.ID, lc LocalContext, permissionGroups *PermissionGroups) []session.LLMMessage {
	var promptPerms *promptstate.PermissionSnapshot
	if permissionGroups != nil {
		snapshot := promptPermissionSnapshot(permissionGroups)
		promptPerms = &snapshot
	}
	return llmprompt.BuildHistoryMessagesFromBundles(overview, sid, lc, llmreply.ProtocolXMLReply, promptPerms)
}

func renderCompressedTurnBundle(bundle TurnBundle) string {
	return llmprompt.RenderCompressedTurnBundle(bundle)
}

func compressedTurnPatchDeltas(bundle TurnBundle) []PatchDeltaEntry {
	if len(bundle.PatchDeltas) > 0 {
		return clonePatchDeltas(bundle.PatchDeltas)
	}
	return llmprompt.CollectTurnPatchDeltas(bundle.ActionEvents)
}

func (a *Agent) preparePromptRequest(ctx context.Context, manualTarget int) promptstate.Request {
	a.refreshPermissionGroups()
	a.refreshPendingActions(ctx)
	var estimator func([]session.LLMMessage) int
	if a != nil && a.runtime != nil {
		estimator = func(messages []session.LLMMessage) int {
			return a.runtime.EstimateMaterializedPromptTokens(a.sessionID, messages)
		}
	}
	if manualTarget > 0 {
		compressTurnBundleHistoryToTarget(&a.local, manualTarget, estimator)
	} else {
		compressTurnBundleHistoryWithThresholds(&a.local, a.historyCompressionTriggerBudget(), a.historyCompressionTargetBudget(), estimator)
	}
	var registry *tool.Registry
	if provider, ok := a.runtime.(toolRegistryProvider); ok {
		registry = provider.ToolRegistry()
	}
	availability := promptToolAvailabilitySnapshotFromRegistry(ctx, a.permissionGroups, registry)
	if provider, ok := a.runtime.(promptToolAvailabilityProvider); ok {
		availability = provider.PromptToolAvailability(a.sessionID, availability)
	}
	return promptstate.Request{
		LocalContext:     promptstate.CloneLocalContext(a.local),
		Permissions:      promptPermissionSnapshot(a.permissionGroups),
		ToolAvailability: availability,
	}
}

func (a *Agent) compressHistoryForPrompt(ctx context.Context, manualTarget int) {
	_ = a.preparePromptRequest(ctx, manualTarget)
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
