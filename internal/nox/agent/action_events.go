package agent

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

func upsertActionEvent(lc *LocalContext, entry ActionEventEntry) {
	if lc == nil || entry.ActionID == 0 || entry.EventKind == "" {
		return
	}
	entry.Kind = strings.TrimSpace(entry.Kind)
	entry.Name = strings.TrimSpace(entry.Name)
	entry.Visibility = strings.TrimSpace(entry.Visibility)
	entry.Status = strings.TrimSpace(entry.Status)
	entry.Summary = strings.TrimSpace(entry.Summary)
	entry.Display = strings.TrimSpace(entry.Display)
	entry.Output = cloneAnyMap(entry.Output)
	entry.RenderKey = strings.TrimSpace(entry.RenderKey)
	if entry.Turn == 0 {
		entry.Turn = lc.CurrentTurn
	}
	lc.NextHistorySeq++
	entry.Seq = lc.NextHistorySeq
	markSupersededActionEvents(lc, entry)

	idx := ensureTurnBundleIndex(lc, entry.Turn)
	bundle := &lc.TurnBundles[idx]
	out := make([]ActionEventEntry, 0, len(bundle.ActionEvents)+1)
	for _, existing := range bundle.ActionEvents {
		if existing.ActionID == entry.ActionID {
			continue
		}
		out = append(out, existing)
	}
	out = append(out, entry)
	bundle.ActionEvents = out
	upsertScriptOutput(bundle, entry)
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
	sort.Slice(lc.TurnBundles, func(i, j int) bool { return lc.TurnBundles[i].Turn < lc.TurnBundles[j].Turn })
	for i := range lc.TurnBundles {
		if lc.TurnBundles[i].Turn == turn {
			return i
		}
	}
	return -1
}

func appendTurnUserMessage(lc *LocalContext, turn uint64, messageID string, parts []content.Part) {
	if lc == nil || turn == 0 {
		return
	}
	if !content.HasUsableParts(parts) {
		return
	}
	idx := ensureTurnBundleIndex(lc, turn)
	if idx < 0 {
		return
	}
	lc.TurnBundles[idx].UserMessages = append(lc.TurnBundles[idx].UserMessages, TurnUserMessage{
		MessageID: strings.TrimSpace(messageID),
		Parts:     content.CloneParts(parts),
		Delivered: false,
	})
}

func storeAssistantReplyInTurnBundle(lc *LocalContext, turn uint64, reply *llmreply.LLMReply) {
	if lc == nil || turn == 0 {
		return
	}
	idx := ensureTurnBundleIndex(lc, turn)
	if idx < 0 {
		return
	}
	lc.TurnBundles[idx].Reply = promptstate.CloneLLMReply(reply)
}

func clearAssistantReplyInTurnBundle(lc *LocalContext, turn uint64) {
	if lc == nil || turn == 0 {
		return
	}
	idx := ensureTurnBundleIndex(lc, turn)
	if idx < 0 {
		return
	}
	lc.TurnBundles[idx].Reply = nil
	lc.TurnBundles[idx].ScriptOutputs = nil
	lc.TurnBundles[idx].PatchDeltas = nil
	lc.TurnBundles[idx].SessionDeltas = nil
	lc.TurnBundles[idx].PlanDeltas = nil
}

func upsertScriptOutput(bundle *TurnBundle, entry ActionEventEntry) {
	if bundle == nil {
		return
	}
	script, ok := scriptOutputFromActionEvent(entry)
	if !ok {
		return
	}
	out := make([]ScriptOutputEntry, 0, len(bundle.ScriptOutputs)+1)
	for _, existing := range bundle.ScriptOutputs {
		if existing.ActionID == script.ActionID {
			continue
		}
		out = append(out, existing)
	}
	out = append(out, script)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Seq == out[j].Seq {
			return out[i].ActionID < out[j].ActionID
		}
		return out[i].Seq < out[j].Seq
	})
	bundle.ScriptOutputs = out
}

func scriptOutputFromActionEvent(entry ActionEventEntry) (ScriptOutputEntry, bool) {
	if entry.EventKind != ActionEventKindResult {
		return ScriptOutputEntry{}, false
	}
	if !strings.EqualFold(strings.TrimSpace(entry.Kind), string(action.KindScript)) {
		return ScriptOutputEntry{}, false
	}
	return ScriptOutputEntry{
		Turn:     entry.Turn,
		Seq:      entry.Seq,
		ActionID: entry.ActionID,
		Status:   strings.TrimSpace(entry.Status),
		Summary:  strings.TrimSpace(entry.Summary),
		Display:  strings.TrimSpace(entry.Display),
		Logs:     scriptOutputLogsFromActionOutput(entry.Output),
		Parts:    scriptOutputPartsFromActionOutput(entry.Output),
	}, true
}

func scriptOutputLogsFromActionOutput(output map[string]any) []ScriptOutputLogEntry {
	if len(output) == 0 {
		return nil
	}
	rawEntries, ok := scriptOutputRawLogEntries(output["logs"])
	if !ok {
		return nil
	}
	out := make([]ScriptOutputLogEntry, 0, len(rawEntries))
	for _, item := range rawEntries {
		text, _ := item["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		profile, _ := item["profile"].(string)
		if strings.TrimSpace(profile) == "" {
			profile, _ = item["importance"].(string)
		}
		headChars, ok := scriptOutputIntValue(item["head_chars"])
		if !ok {
			headChars = normalizedScriptOutputHeadChars(profile)
		}
		tailChars, ok := scriptOutputIntValue(item["tail_chars"])
		if !ok {
			tailChars = normalizedScriptOutputTailChars(profile)
		}
		delayDrop, _ := scriptOutputBoolValue(item["delay_drop"])
		out = append(out, ScriptOutputLogEntry{
			Text:      text,
			Profile:   strings.TrimSpace(profile),
			HeadChars: headChars,
			TailChars: tailChars,
			DelayDrop: delayDrop,
		})
	}
	return out
}

func normalizedScriptOutputHeadChars(profile string) int {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "low", "short":
		return 48
	case "high", "long":
		return 640
	case "error":
		return 320
	default:
		return 160
	}
}

func normalizedScriptOutputTailChars(profile string) int {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "low", "short":
		return 48
	case "high", "long":
		return 640
	case "error":
		return 320
	default:
		return 160
	}
}

func scriptOutputRawLogEntries(raw any) ([]map[string]any, bool) {
	switch items := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(items))
		for _, item := range items {
			m, ok := item.(map[string]any)
			if ok {
				out = append(out, m)
			}
		}
		return out, len(out) > 0
	case []map[string]any:
		return items, len(items) > 0
	default:
		return nil, false
	}
}

func scriptOutputIntValue(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func scriptOutputBoolValue(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	default:
		return false, false
	}
}

func scriptOutputPartsFromActionOutput(output map[string]any) []content.Part {
	if len(output) == 0 {
		return nil
	}
	raw, ok := output["parts"]
	if !ok || raw == nil {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var parts []content.Part
	if err := json.Unmarshal(data, &parts); err != nil {
		return nil
	}
	if !content.HasUsableParts(parts) {
		return nil
	}
	return content.CloneParts(parts)
}

func allActionEvents(lc LocalContext) []ActionEventEntry {
	total := 0
	for _, bundle := range lc.TurnBundles {
		total += len(bundle.ActionEvents)
	}
	if total == 0 {
		return nil
	}
	out := make([]ActionEventEntry, 0, total)
	for _, bundle := range lc.TurnBundles {
		out = append(out, bundle.ActionEvents...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Turn == out[j].Turn {
			if out[i].Seq == out[j].Seq {
				return out[i].ActionID < out[j].ActionID
			}
			return out[i].Seq < out[j].Seq
		}
		return out[i].Turn < out[j].Turn
	})
	return out
}

func markSupersededActionEvents(lc *LocalContext, incoming ActionEventEntry) {
	if lc == nil {
		return
	}
	for bi := range lc.TurnBundles {
		out := make([]ActionEventEntry, 0, len(lc.TurnBundles[bi].ActionEvents))
		for _, existing := range lc.TurnBundles[bi].ActionEvents {
			existing = markSupersededTerminalResultEventStale(existing, incoming)
			out = append(out, existing)
		}
		lc.TurnBundles[bi].ActionEvents = out
	}
}

func markSupersededTerminalResultEventStale(existing, incoming ActionEventEntry) ActionEventEntry {
	if !isTerminalResultEvent(existing) || !isTerminalResultEvent(incoming) {
		return existing
	}
	if !sameTerminalResultTarget(existing, incoming) {
		return existing
	}
	existing.Stale = true
	existing.Display = "(stale)"
	if existing.Output == nil {
		existing.Output = map[string]any{}
	} else {
		existing.Output = cloneAnyMap(existing.Output)
	}
	existing.Output["stale"] = true
	return existing
}

func isTerminalResultEvent(item ActionEventEntry) bool {
	if item.EventKind != ActionEventKindResult {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(item.Kind), string(action.KindTerminal))
}

func sameTerminalResultTarget(existing, incoming ActionEventEntry) bool {
	existingPID, existingOK := terminalResultPID(existing)
	incomingPID, incomingOK := terminalResultPID(incoming)
	if existingOK || incomingOK {
		return existingOK && incomingOK && existingPID == incomingPID
	}
	return strings.TrimSpace(existing.RenderKey) != "" &&
		strings.TrimSpace(existing.RenderKey) == strings.TrimSpace(incoming.RenderKey)
}

func terminalResultPID(item ActionEventEntry) (int, bool) {
	return terminalPIDFromOutput(item.Output)
}

func actionEventFromProgress(p event.ActionProgressPayload) (ActionEventEntry, bool) {
	if p.ActionID == 0 {
		return ActionEventEntry{}, false
	}
	status := strings.TrimSpace(p.Status)
	entry := ActionEventEntry{
		ActionID:   p.ActionID,
		Kind:       strings.TrimSpace(p.Kind),
		Name:       strings.TrimSpace(p.Name),
		Visibility: strings.TrimSpace(p.Visibility),
		Status:     status,
		Summary:    strings.TrimSpace(formatActionProgressSummary(p)),
		Display:    strings.TrimSpace(p.Display),
		Output:     cloneAnyMap(p.Output),
		RenderKey:  strings.TrimSpace(p.RenderKey),
	}
	switch status {
	case string(tool.StatusRunning):
		return ActionEventEntry{}, false
	case string(tool.StatusCompleted), string(tool.StatusErrored), string(tool.StatusTimedOut), string(tool.StatusCancelled):
		entry.EventKind = ActionEventKindResult
	default:
		return ActionEventEntry{}, false
	}
	return entry, true
}

func actionEventFromTimeout(p event.ActionTimeoutPayload, policy ActionPolicySnapshot) (ActionEventEntry, bool) {
	if p.ActionID == 0 {
		return ActionEventEntry{}, false
	}
	return ActionEventEntry{
		ActionID:   p.ActionID,
		Kind:       strings.TrimSpace(p.Kind),
		Name:       strings.TrimSpace(p.Name),
		Visibility: strings.TrimSpace(policy.Visibility),
		EventKind:  ActionEventKindResult,
		Status:     string(tool.StatusTimedOut),
		Summary:    strings.TrimSpace(formatActionTimeoutSummary(p)),
	}, true
}

func actionEventFromDetachedState(actionID uint64, state session.DetachedActionState, rendered session.DetachedActionRender, policy ActionPolicySnapshot) (ActionEventEntry, bool) {
	status := strings.TrimSpace(state.Status)
	if actionID == 0 || status == "" {
		return ActionEventEntry{}, false
	}
	kind := strings.TrimSpace(state.Name)
	renderKey := strings.TrimSpace(rendered.RenderKey)
	if renderKey == "" {
		renderKey = strings.TrimSpace(state.RenderKey)
	}
	summary := strings.TrimSpace(rendered.Summary)
	if summary == "" {
		summary = strings.TrimSpace(state.Summary)
	}
	if summary == "" {
		summary = strings.TrimSpace(state.Error)
	}
	output := cloneAnyMap(rendered.Output)
	if len(output) == 0 {
		output = cloneAnyMap(state.Result)
	}
	if len(output) == 0 {
		output = cloneAnyMap(state.Snapshot)
	}
	entry := ActionEventEntry{
		ActionID:   actionID,
		Kind:       kind,
		Name:       kind,
		Visibility: strings.TrimSpace(policy.Visibility),
		Status:     status,
		Summary:    summary,
		Display:    strings.TrimSpace(rendered.Display),
		Output:     output,
		RenderKey:  renderKey,
	}
	switch tool.Status(status) {
	case tool.StatusCompleted, tool.StatusErrored, tool.StatusTimedOut, tool.StatusCancelled:
		entry.EventKind = ActionEventKindResult
	default:
		return ActionEventEntry{}, false
	}
	if entry.Visibility == "" && strings.TrimSpace(entry.Kind) != "" {
		if action.ActionKind(entry.Kind) == action.KindFilesystem || action.ActionKind(entry.Kind) == action.KindWeb || action.ActionKind(entry.Kind) == action.KindTerminal {
			entry.Visibility = string(action.VisibilityAttached)
		}
	}
	return entry, true
}

func actionEventsByTurn(lc LocalContext, turn uint64) []ActionEventEntry {
	if turn == 0 {
		return nil
	}
	for _, bundle := range lc.TurnBundles {
		if bundle.Turn != turn {
			continue
		}
		out := cloneActionEvents(bundle.ActionEvents)
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Seq == out[j].Seq {
				return out[i].ActionID < out[j].ActionID
			}
			return out[i].Seq < out[j].Seq
		})
		return out
	}
	return nil
}

func markSupersededActionEventsByProgress(lc *LocalContext, p event.ActionProgressPayload) {
	if lc == nil {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindTerminal)) {
		return
	}
	pid, ok := terminalPIDFromOutput(p.Output)
	if !ok {
		return
	}
	for bi := range lc.TurnBundles {
		out := make([]ActionEventEntry, 0, len(lc.TurnBundles[bi].ActionEvents))
		for _, existing := range lc.TurnBundles[bi].ActionEvents {
			if existing.ActionID != p.ActionID && isTerminalResultEvent(existing) {
				if existingPID, ok := terminalResultPID(existing); ok && existingPID == pid {
					existing.Stale = true
					existing.Display = "(stale)"
					if existing.Output == nil {
						existing.Output = map[string]any{}
					} else {
						existing.Output = cloneAnyMap(existing.Output)
					}
					existing.Output["stale"] = true
				}
			}
			out = append(out, existing)
		}
		lc.TurnBundles[bi].ActionEvents = out
	}
}

func terminalPIDFromOutput(output map[string]any) (int, bool) {
	if len(output) == 0 {
		return 0, false
	}
	switch n := output["pid"].(type) {
	case int:
		return n, n > 0
	case int64:
		return int(n), n > 0
	case uint64:
		return int(n), n > 0
	case float64:
		return int(n), n > 0
	default:
		return 0, false
	}
}
