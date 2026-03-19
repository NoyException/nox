package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
)

const (
	historyCompressionTriggerTokenBudget = 100000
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
		Turn:                  bundle.Turn,
		DurableDeltas:         cloneDurableDeltas(bundle.DurableDeltas),
		Compressed:            true,
		CompressedSystemFacts: compressSystemFacts(bundle.ActionEvents),
	}
}

func compressSystemFacts(items []ActionEventEntry) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item.Kind), string(action.KindDurable)) {
			continue
		}
		summary := compactActionEventSummary(item.Summary)
		if summary == "" {
			summary = strings.TrimSpace(item.Kind)
		}
		if summary == "" {
			continue
		}
		if item.Stale {
			summary += " (stale)"
		}
		out = append(out, summary)
	}
	return out
}

func estimatePromptTokenUsage(fixedMessages []LLMMessage, bundles []TurnBundle) int {
	totalChars := 0
	totalMsgs := 0
	for _, msg := range fixedMessages {
		totalChars += len(msg.Role) + len(msg.Content)
		totalMsgs++
	}
	for _, msg := range buildHistoryMessagesFromBundles(LocalContext{TurnBundles: bundles}) {
		totalChars += len(msg.Role) + len(msg.Content)
		totalMsgs++
	}
	estimated := totalChars / 4
	estimated += totalMsgs * historyCompressionMessageOverhead
	return estimated
}

func buildHistoryMessagesFromBundles(lc LocalContext) []LLMMessage {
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
		for _, content := range bundle.UserMessages {
			if strings.TrimSpace(content) != "" {
				msgs = append(msgs, LLMMessage{Role: "user", Content: strings.TrimSpace(content)})
			}
		}
		if transcript, role := renderTurnTranscript(bundle); transcript != "" {
			msgs = append(msgs, LLMMessage{Role: role, Content: transcript})
		}
		historyLC := lc
		historyLC.TurnBundles = sorted
		if updates := renderTurnHistoryUpdates(bundle, historyLC); updates != "" {
			msgs = append(msgs, LLMMessage{Role: "developer", Content: updates})
		}
		if receipt := renderTurnSpeechReceipt(bundle); receipt != "" {
			msgs = append(msgs, LLMMessage{Role: "developer", Content: receipt})
		}
		if note := renderTurnUserIdleNote(bundle); note != "" {
			msgs = append(msgs, LLMMessage{Role: "developer", Content: note})
		}
	}
	return msgs
}

func renderCompressedTurnBundle(bundle TurnBundle) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Compressed History %d\n", bundle.Turn)
	if rendered := renderDurableDeltasBlock(bundle.DurableDeltas); rendered != "" {
		b.WriteString("\n")
		b.WriteString(rendered)
	}
	if len(bundle.CompressedSystemFacts) > 0 {
		b.WriteString("\n\nSystem facts:")
		for _, fact := range bundle.CompressedSystemFacts {
			if strings.TrimSpace(fact) == "" {
				continue
			}
			b.WriteString("\n- ")
			b.WriteString(oneLine(fact))
		}
	}
	return strings.TrimSpace(b.String())
}
