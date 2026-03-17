package agent

import (
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
)

func applyPinnedSnapshotPatch(lc *LocalContext, payload event.PinnedSnapshotPatchedPayload) bool {
	if lc == nil {
		return false
	}
	key := pinnedSnapshotRenderKey(payload.ResolvedPath, payload.Path)
	if key == "" {
		return false
	}
	current := ActionSnapshot{
		ActionID:      payload.ActionID,
		StartTurn:     lc.CurrentTurn,
		Kind:          string(action.KindFilesystem),
		Name:          "pin",
		Status:        string(tool.StatusRunning),
		RenderKey:     key,
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionInline),
		ClosePolicy:   string(action.ClosePolicyManual),
	}
	if existing, ok := lc.ActionSnapshots[key]; ok {
		current = existing
	}
	if current.ActionID == 0 {
		return false
	}

	var (
		output map[string]any
		ok     bool
		err    error
	)
	switch strings.TrimSpace(payload.Operation) {
	case "pin":
		output, ok, err = tool.FilesystemPinSnapshotUpsert(
			current.Output,
			firstPinnedSnapshotPath(payload.Path, current.Output),
			firstPinnedSnapshotResolvedPath(payload.ResolvedPath, current.Output),
			payload.StartLine,
			payload.LineCount,
		)
	default:
		return false
	}
	if err != nil {
		return false
	}
	if lc.ActionSnapshots == nil {
		lc.ActionSnapshots = map[string]ActionSnapshot{}
	}
	if !ok || len(output) == 0 {
		delete(lc.ActionSnapshots, key)
		if len(lc.ActionSnapshots) == 0 {
			lc.ActionSnapshots = nil
		}
		delete(lc.ActionStartedTurns, current.ActionID)
		return true
	}
	current.Status = string(tool.StatusRunning)
	current.Summary = pinnedSnapshotSummary(output)
	current.Display = pinnedSnapshotDisplay(output)
	current.Output = output
	lc.ActionSnapshots[key] = current
	return true
}

func applyPinnedSnapshotProgress(lc *LocalContext, payload event.ActionProgressPayload) bool {
	if lc == nil || !isFilesystemPinProgress(payload) {
		return false
	}
	output := cloneAnyMap(payload.Output)
	key := pinnedSnapshotRenderKey(outputString(output, "resolved_path"), outputString(output, "path"))
	if key == "" {
		return false
	}
	current := ActionSnapshot{
		ActionID:      payload.ActionID,
		StartTurn:     lc.CurrentTurn,
		Kind:          string(action.KindFilesystem),
		Name:          "pin",
		Status:        string(tool.StatusRunning),
		RenderKey:     key,
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionInline),
		ClosePolicy:   string(action.ClosePolicyManual),
	}
	if existing, ok := lc.ActionSnapshots[key]; ok {
		current = existing
	}
	if current.ActionID == 0 {
		current.ActionID = payload.ActionID
	}
	current.Status = string(tool.StatusRunning)
	current.Summary = pinnedSnapshotSummary(output)
	if strings.TrimSpace(current.Summary) == "" {
		current.Summary = strings.TrimSpace(payload.Summary)
	}
	current.Display = pinnedSnapshotDisplay(output)
	if strings.TrimSpace(current.Display) == "" {
		current.Display = strings.TrimSpace(payload.Display)
	}
	current.Output = output
	if lc.ActionSnapshots == nil {
		lc.ActionSnapshots = map[string]ActionSnapshot{}
	}
	lc.ActionSnapshots[key] = current
	return true
}

func refreshPinnedFileSnapshots(lc *LocalContext) {
	if lc == nil || len(lc.ActionSnapshots) == 0 {
		return
	}
	next := cloneActionSnapshots(lc.ActionSnapshots)
	if next == nil {
		next = map[string]ActionSnapshot{}
	}
	for key, snap := range lc.ActionSnapshots {
		if !isPinnedActionSnapshot(snap) {
			continue
		}
		output, ok, err := tool.FilesystemPinSnapshotRefresh(snap.Output)
		if err != nil || !ok || len(output) == 0 {
			delete(next, key)
			delete(lc.ActionStartedTurns, snap.ActionID)
			continue
		}
		snap.Status = string(tool.StatusRunning)
		snap.Summary = pinnedSnapshotSummary(output)
		snap.Display = pinnedSnapshotDisplay(output)
		snap.Output = output
		next[key] = snap
	}
	lc.ActionSnapshots = next
	if len(lc.ActionSnapshots) == 0 {
		lc.ActionSnapshots = nil
	}
}

func pinnedSnapshotPathKey(resolvedPath, path string) string {
	if key := strings.TrimSpace(resolvedPath); key != "" {
		return key
	}
	return strings.TrimSpace(path)
}

func pinnedSnapshotRenderKey(resolvedPath, path string) string {
	key := pinnedSnapshotPathKey(resolvedPath, path)
	if key == "" {
		return ""
	}
	return "pinned:" + key
}

func isPinnedActionSnapshot(snap ActionSnapshot) bool {
	if !strings.HasPrefix(strings.TrimSpace(snap.RenderKey), "pinned:") {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(snap.Kind), string(action.KindFilesystem)) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(snap.Name), "pin")
}

func isFilesystemPinProgress(payload event.ActionProgressPayload) bool {
	if !strings.EqualFold(strings.TrimSpace(payload.Kind), string(action.KindFilesystem)) {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(payload.Status), string(tool.StatusCompleted)) {
		return false
	}
	method, _ := payload.Output["method"].(string)
	return strings.EqualFold(strings.TrimSpace(method), "pin")
}

func pinnedSnapshotRefsByActionID(items map[string]ActionSnapshot) map[uint64]string {
	if len(items) == 0 {
		return nil
	}
	out := map[uint64]string{}
	for key, snap := range items {
		if !isPinnedActionSnapshot(snap) || snap.ActionID == 0 {
			continue
		}
		out[snap.ActionID] = key
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func removePinnedSnapshotsByKey(lc *LocalContext, keys map[string]struct{}) {
	if lc == nil || len(keys) == 0 || len(lc.ActionSnapshots) == 0 {
		return
	}
	for key := range keys {
		snap, ok := lc.ActionSnapshots[key]
		delete(lc.ActionSnapshots, key)
		if ok && snap.ActionID != 0 {
			delete(lc.ActionStartedTurns, snap.ActionID)
		}
	}
	if len(lc.ActionSnapshots) == 0 {
		lc.ActionSnapshots = nil
	}
}

func pinnedSnapshotSummary(output map[string]any) string {
	path := strings.TrimSpace(outputString(output, "path"))
	if path == "" {
		path = strings.TrimSpace(outputString(output, "resolved_path"))
	}
	if path == "" {
		path = "unknown file"
	}
	summary := "pinned snapshot: " + path
	if ranges := pinnedLineRanges(output); ranges != "" {
		summary += "; lines=`" + ranges + "`"
	}
	return summary
}

func pinnedSnapshotDisplay(output map[string]any) string {
	if rendered, ok := tool.FilesystemPinPromptDisplay(output); ok {
		return rendered
	}
	return ""
}

func firstPinnedSnapshotPath(path string, output map[string]any) string {
	path = strings.TrimSpace(path)
	if path != "" {
		return path
	}
	return outputString(output, "path")
}

func firstPinnedSnapshotResolvedPath(path string, output map[string]any) string {
	path = strings.TrimSpace(path)
	if path != "" {
		return path
	}
	return outputString(output, "resolved_path")
}

func outputString(output map[string]any, key string) string {
	if len(output) == 0 {
		return ""
	}
	value, _ := output[key].(string)
	return value
}
