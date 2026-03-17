package agent

import (
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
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
	entry = inheritPriorFilesystemReadRangeHistory(lc, entry)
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

func appendTurnUserMessage(lc *LocalContext, turn uint64, msg string) {
	if lc == nil || turn == 0 {
		return
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	idx := ensureTurnBundleIndex(lc, turn)
	if idx < 0 {
		return
	}
	lc.TurnBundles[idx].UserMessages = append(lc.TurnBundles[idx].UserMessages, msg)
}

func storeAssistantReplyInTurnBundle(lc *LocalContext, turn uint64, acceptedReply, speech string) {
	if lc == nil || turn == 0 {
		return
	}
	idx := ensureTurnBundleIndex(lc, turn)
	if idx < 0 {
		return
	}
	lc.TurnBundles[idx].AssistantReply = strings.TrimSpace(acceptedReply)
	lc.TurnBundles[idx].AssistantSpeech = strings.TrimSpace(speech)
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

func inheritPriorFilesystemReadRangeHistory(lc *LocalContext, entry ActionEventEntry) ActionEventEntry {
	if lc == nil || !isFilesystemReadRangeResultEvent(entry) {
		return entry
	}
	mergedOutput := cloneAnyMap(entry.Output)
	for _, existing := range allActionEvents(*lc) {
		if !isFilesystemReadRangeResultEvent(existing) {
			continue
		}
		if next, ok := tool.FilesystemReadRangeMergeOutputs(existing.Output, mergedOutput); ok {
			mergedOutput = next
		}
	}
	if len(mergedOutput) > 0 {
		entry.Output = mergedOutput
	}
	return entry
}

func markSupersededActionEvents(lc *LocalContext, incoming ActionEventEntry) {
	if lc == nil {
		return
	}
	for bi := range lc.TurnBundles {
		out := make([]ActionEventEntry, 0, len(lc.TurnBundles[bi].ActionEvents))
		for _, existing := range lc.TurnBundles[bi].ActionEvents {
			existing = markSupersededFilesystemReadRangeEventStale(existing, incoming)
			existing = markSupersededTerminalResultEventStale(existing, incoming)
			out = append(out, existing)
		}
		lc.TurnBundles[bi].ActionEvents = out
	}
}

func markSupersededFilesystemReadRangeEventStale(existing, incoming ActionEventEntry) ActionEventEntry {
	if !isFilesystemReadRangeResultEvent(existing) || !isFilesystemReadRangeResultEvent(incoming) {
		return existing
	}
	if staleOutput, ok := tool.FilesystemReadRangeMarkOutputStale(existing.Output); ok {
		if _, same := tool.FilesystemReadRangeMergeOutputs(existing.Output, incoming.Output); same {
			existing.Stale = true
			existing.Output = staleOutput
			existing.Display = "(stale)"
		}
	}
	return existing
}

func isFilesystemReadRangeResultEvent(item ActionEventEntry) bool {
	if item.EventKind != ActionEventKindResult {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(item.Kind), string(action.KindFilesystem)) {
		return false
	}
	if len(item.Output) == 0 {
		return false
	}
	method, _ := item.Output["method"].(string)
	return strings.EqualFold(strings.TrimSpace(method), "read_range")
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
	case string(tool.StatusCompleted):
		entry.EventKind = ActionEventKindResult
	case string(tool.StatusErrored), string(tool.StatusTimedOut), string(tool.StatusCancelled):
		entry.EventKind = ActionEventKindError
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
		EventKind:  ActionEventKindError,
		Status:     string(tool.StatusTimedOut),
		Summary:    strings.TrimSpace(formatActionTimeoutSummary(p)),
	}, true
}

func actionEventFromSnapshotState(snap ActionSnapshot) (ActionEventEntry, bool) {
	status := strings.TrimSpace(snap.Status)
	if snap.ActionID == 0 || status == "" {
		return ActionEventEntry{}, false
	}
	entry := ActionEventEntry{
		ActionID:   snap.ActionID,
		Kind:       strings.TrimSpace(snap.Kind),
		Name:       strings.TrimSpace(snap.Name),
		Visibility: strings.TrimSpace(snap.Visibility),
		Status:     status,
		Summary:    strings.TrimSpace(snap.Summary),
		Display:    strings.TrimSpace(snap.Display),
		Output:     cloneAnyMap(snap.Output),
		RenderKey:  strings.TrimSpace(snap.RenderKey),
	}
	switch tool.Status(status) {
	case tool.StatusCompleted:
		entry.EventKind = ActionEventKindResult
	case tool.StatusErrored, tool.StatusTimedOut, tool.StatusCancelled:
		entry.EventKind = ActionEventKindError
	default:
		return ActionEventEntry{}, false
	}
	if entry.Visibility == "" && strings.TrimSpace(entry.Kind) != "" {
		if action.ActionKind(entry.Kind) == action.KindFilesystem || action.ActionKind(entry.Kind) == action.KindTerminal {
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
