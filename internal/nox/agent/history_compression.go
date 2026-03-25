package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/session"
)

const (
	historyCompressionTriggerTokenBudget = 192000
	historyCompressionTargetTokenBudget  = 20000
	historyCompressionMessageOverhead    = 12
)

func DefaultHistoryCompressionTriggerTokenBudget() int {
	return historyCompressionTriggerTokenBudget
}

func DefaultHistoryCompressionTargetTokenBudget() int {
	return historyCompressionTargetTokenBudget
}

func compressTurnBundleHistory(lc *LocalContext, fixedMessages ...LLMMessage) {
	compressTurnBundleHistoryWithThresholds(
		lc,
		historyCompressionTriggerTokenBudget,
		historyCompressionTargetTokenBudget,
		fixedMessages...,
	)
}

func compressTurnBundleHistoryWithThresholds(lc *LocalContext, triggerBudget, targetBudget int, fixedMessages ...LLMMessage) {
	if lc == nil || triggerBudget <= 0 || targetBudget <= 0 || len(lc.TurnBundles) == 0 {
		return
	}
	if targetBudget > triggerBudget {
		targetBudget = triggerBudget
	}
	bundles := sortedTurnBundles(lc.TurnBundles)
	latestAssistantTurn := latestAssistantBundleTurn(bundles)
	updated := cloneTurnBundles(bundles)
	if estimatePromptTokenUsage(fixedMessages, updated) <= triggerBudget {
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
		if estimatePromptTokenUsage(fixedMessages, updated) <= targetBudget {
			break
		}
	}
	if changed {
		sort.Slice(updated, func(i, j int) bool { return updated[i].Turn < updated[j].Turn })
		lc.TurnBundles = updated
	}
}

func compressTurnBundleHistoryToTarget(lc *LocalContext, targetBudget int, fixedMessages ...LLMMessage) {
	if lc == nil || targetBudget <= 0 || len(lc.TurnBundles) == 0 {
		return
	}
	bundles := sortedTurnBundles(lc.TurnBundles)
	latestAssistantTurn := latestAssistantBundleTurn(bundles)
	updated := cloneTurnBundles(bundles)
	changed := false
	for i := 0; i < len(updated); i++ {
		if estimatePromptTokenUsage(fixedMessages, updated) <= targetBudget {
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
		strings.TrimSpace(bundle.AssistantReply) != "" ||
		strings.TrimSpace(bundle.AssistantSpeech) != "" ||
		len(bundle.ActionEvents) > 0
}

func compressTurnBundle(bundle TurnBundle) TurnBundle {
	return TurnBundle{
		Turn:           bundle.Turn,
		PatchUpdate:    compressedTurnPatchUpdate(bundle),
		SessionsUpdate: strings.TrimSpace(bundle.SessionsUpdate),
		DurableUpdate:  strings.TrimSpace(bundle.DurableUpdate),
		PlanUpdate:     strings.TrimSpace(bundle.PlanUpdate),
		DurableDeltas:  cloneDurableDeltas(bundle.DurableDeltas),
		Compressed:     true,
	}
}

func estimatePromptTokenUsage(fixedMessages []LLMMessage, bundles []TurnBundle) int {
	totalChars := 0
	totalMsgs := 0
	for _, msg := range fixedMessages {
		totalChars += len(msg.Role) + len(msg.Content)
		totalMsgs++
	}
	for _, msg := range buildHistoryMessagesFromBundles(nil, 0, LocalContext{TurnBundles: bundles}) {
		totalChars += len(msg.Role) + len(msg.Content)
		totalMsgs++
	}
	estimated := totalChars / 4
	estimated += totalMsgs * historyCompressionMessageOverhead
	return estimated
}

func buildHistoryMessagesFromBundles(overview *session.Overview, sid session.ID, lc LocalContext) []LLMMessage {
	if len(lc.TurnBundles) == 0 {
		return nil
	}
	sorted := sortedTurnBundles(lc.TurnBundles)
	msgs := make([]LLMMessage, 0, len(sorted)*3)
	for _, bundle := range sorted {
		if bundle.Compressed {
			if rendered := renderCompressedTurnBundle(bundle); rendered != "" {
				msgs = append(msgs, LLMMessage{Role: "developer", Content: rendered})
			}
			continue
		}
		for _, userMsg := range bundle.UserMessages {
			content := strings.TrimSpace(userMsg.Text)
			if content != "" {
				msgs = append(msgs, LLMMessage{Role: "user", Content: content})
			}
		}
		if transcript, role := renderTurnTranscript(bundle); transcript != "" {
			msgs = append(msgs, LLMMessage{Role: role, Content: transcript})
		}
		historyLC := lc
		historyLC.TurnBundles = sorted
		if updates := renderTurnHistoryUpdates(overview, sid, bundle, historyLC); updates != "" {
			msgs = append(msgs, LLMMessage{Role: "developer", Content: updates})
		}
		if receipt := renderTurnSpeechReceipt(bundle); receipt != "" {
			msgs = append(msgs, LLMMessage{Role: "developer", Content: receipt})
		}
	}
	return msgs
}

func renderCompressedTurnBundle(bundle TurnBundle) string {
	sections := storedTurnHistoryStatusUpdates(bundle)
	if len(sections) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Compressed History %d\n", bundle.Turn)
	b.WriteString("\n\n")
	b.WriteString(strings.Join(sections, "\n\n"))
	return strings.TrimSpace(b.String())
}

func compressedTurnPatchUpdate(bundle TurnBundle) string {
	if existing := strings.TrimSpace(bundle.PatchUpdate); existing != "" {
		return existing
	}
	return renderPatchUpdateBlock(summarizeTurnPatchUpdates(bundle.ActionEvents))
}
