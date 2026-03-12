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
	entry.Status = strings.TrimSpace(entry.Status)
	entry.Summary = strings.TrimSpace(entry.Summary)
	entry.Display = strings.TrimSpace(entry.Display)
	entry.Output = cloneAnyMap(entry.Output)
	entry.RenderKey = strings.TrimSpace(entry.RenderKey)
	entry.Turn = lc.CurrentTurn
	lc.NextActionEventSeq++
	entry.Seq = lc.NextActionEventSeq
	entry = inheritPriorFilesystemReadRangeHistory(lc, entry)

	out := make([]ActionEventEntry, 0, len(lc.ActionEvents)+1)
	for _, existing := range lc.ActionEvents {
		if existing.ActionID == entry.ActionID && existing.Turn == entry.Turn {
			continue
		}
		existing = markSupersededActionEventStale(existing, entry)
		out = append(out, existing)
	}
	out = append(out, entry)
	lc.ActionEvents = out
}

func inheritPriorFilesystemReadRangeHistory(lc *LocalContext, entry ActionEventEntry) ActionEventEntry {
	if lc == nil || !isFilesystemReadRangeResultEvent(entry) {
		return entry
	}
	mergedOutput := cloneAnyMap(entry.Output)
	for _, existing := range lc.ActionEvents {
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

func markSupersededActionEventStale(existing, incoming ActionEventEntry) ActionEventEntry {
	existing = markSupersededFilesystemReadRangeEventStale(existing, incoming)
	existing = markSupersededTerminalResultEventStale(existing, incoming)
	return existing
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
	if len(item.Output) == 0 {
		return 0, false
	}
	switch n := item.Output["pid"].(type) {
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

func actionEventsByTurn(items []ActionEventEntry, turn uint64) []ActionEventEntry {
	if len(items) == 0 || turn == 0 {
		return nil
	}
	out := make([]ActionEventEntry, 0, len(items))
	for _, item := range items {
		if item.Turn != turn {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Seq == out[j].Seq {
			return out[i].ActionID < out[j].ActionID
		}
		return out[i].Seq < out[j].Seq
	})
	return out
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
	out := make([]ActionEventEntry, 0, len(lc.ActionEvents))
	for _, existing := range lc.ActionEvents {
		if existing.ActionID == p.ActionID {
			out = append(out, existing)
			continue
		}
		if isTerminalResultEvent(existing) {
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
	lc.ActionEvents = out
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
