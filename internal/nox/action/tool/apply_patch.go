package tool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type PatchOpKind string

const (
	PatchOpAdd    PatchOpKind = "add"
	PatchOpDelete PatchOpKind = "delete"
	PatchOpUpdate PatchOpKind = "update"
)

type PatchDocument struct {
	Ops []PatchOp
}

type PatchOp struct {
	Kind   PatchOpKind
	Path   string
	MoveTo string
	Add    []string
	Hunks  []PatchHunk
}

type PatchHunk struct {
	Lines []PatchLine
}

type PatchLine struct {
	Kind byte
	Text string
}

type ApplyPatchPin struct {
	Path      string
	StartLine int
	LineCount int
}

type ApplyPatchReport struct {
	Files   []string
	Pins    []ApplyPatchPin
	Results []ApplyPatchResult
}

type ApplyPatchResult struct {
	Path       string
	PathExists bool
	Err        string
}

type ApplyPatchFailureInfo struct {
	LastMatchPath string
	LastMatchLine int
}

func normalizeIndentForAnchorMatch(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	i := 0
	for i < len(s) {
		switch s[i] {
		case '\t':
			b.WriteString("    ")
			i++
		case ' ':
			j := i
			for j < len(s) && s[j] == ' ' {
				j++
			}
			count := j - i
			for count >= 4 {
				b.WriteString("    ")
				count -= 4
			}
			for count > 0 {
				b.WriteByte(' ')
				count--
			}
			i = j
		default:
			b.WriteString(s[i:])
			return b.String()
		}
	}
	return b.String()
}

func equalPatchLine(a, b string) bool {
	if a == b {
		return true
	}
	return normalizeIndentForAnchorMatch(a) == normalizeIndentForAnchorMatch(b)
}

type applyPatchFailureInfoCarrier interface {
	ApplyPatchFailureInfo() ApplyPatchFailureInfo
}

type applyPatchStructuredError struct {
	message string
	info    ApplyPatchFailureInfo
}

func (e *applyPatchStructuredError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func (e *applyPatchStructuredError) ApplyPatchFailureInfo() ApplyPatchFailureInfo {
	if e == nil {
		return ApplyPatchFailureInfo{}
	}
	return e.info
}

func ApplyPatchFailureInfoFromError(err error) (ApplyPatchFailureInfo, bool) {
	if err == nil {
		return ApplyPatchFailureInfo{}, false
	}
	var target applyPatchFailureInfoCarrier
	if !errors.As(err, &target) {
		return ApplyPatchFailureInfo{}, false
	}
	info := target.ApplyPatchFailureInfo()
	if strings.TrimSpace(info.LastMatchPath) == "" && info.LastMatchLine <= 0 {
		return ApplyPatchFailureInfo{}, false
	}
	return info, true
}

func ApplyPatchFailureOutput(err error) map[string]any {
	info, ok := ApplyPatchFailureInfoFromError(err)
	if !ok {
		return nil
	}
	out := map[string]any{}
	if path := strings.TrimSpace(info.LastMatchPath); path != "" {
		out["last_match_path"] = path
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func ApplyPatchResultsOutput(results []ApplyPatchResult) []map[string]any {
	if len(results) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(results))
	for _, result := range results {
		item := map[string]any{
			"path":        strings.TrimSpace(result.Path),
			"path_exists": result.PathExists,
			"err":         strings.TrimSpace(result.Err),
		}
		out = append(out, item)
	}
	return out
}

func newApplyPatchStructuredError(message, path string, lastMatchLine int) error {
	return &applyPatchStructuredError{
		message: message,
		info: ApplyPatchFailureInfo{
			LastMatchPath: strings.TrimSpace(path),
			LastMatchLine: lastMatchLine,
		},
	}
}

func ParseApplyPatchDocument(content string) (PatchDocument, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.TrimSpace(content)
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "*** Begin Patch" {
		return PatchDocument{}, fmt.Errorf("apply_patch: missing *** Begin Patch")
	}

	var doc PatchDocument
	for i := 1; i < len(lines); {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			i++
			continue
		}
		if line == "*** End Patch" {
			return doc, nil
		}
		switch {
		case strings.HasPrefix(line, "*** Add File: "):
			op, next, err := parsePatchAdd(lines, i)
			if err != nil {
				return PatchDocument{}, withPatchLine(err, i)
			}
			doc.Ops = append(doc.Ops, op)
			i = next
		case strings.HasPrefix(line, "*** Delete File: "):
			op := PatchOp{Kind: PatchOpDelete, Path: strings.TrimSpace(strings.TrimPrefix(line, "*** Delete File: "))}
			if strings.TrimSpace(op.Path) == "" {
				return PatchDocument{}, fmt.Errorf("apply_patch: delete file path is empty")
			}
			doc.Ops = append(doc.Ops, op)
			i++
		case strings.HasPrefix(line, "*** Update File: "):
			op, next, err := parsePatchUpdate(lines, i)
			if err != nil {
				return PatchDocument{}, withPatchLine(err, i)
			}
			doc.Ops = append(doc.Ops, op)
			i = next
		default:
			return PatchDocument{}, fmt.Errorf("apply_patch: unexpected line %q", line)
		}
	}
	return PatchDocument{}, fmt.Errorf("apply_patch: missing *** End Patch")
}

func parsePatchAdd(lines []string, start int) (PatchOp, int, error) {
	op := PatchOp{Kind: PatchOpAdd, Path: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[start]), "*** Add File: "))}
	if op.Path == "" {
		return PatchOp{}, 0, fmt.Errorf("apply_patch: add file path is empty")
	}
	i := start + 1
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "*** ") {
			break
		}
		if !strings.HasPrefix(line, "+") {
			return PatchOp{}, 0, fmt.Errorf("apply_patch: add file %q line %d must start with '+'; got %q", op.Path, i+1, trimmed)
		}
		op.Add = append(op.Add, line[1:])
		i++
	}
	if len(op.Add) == 0 {
		return PatchOp{}, 0, fmt.Errorf("apply_patch: add file %q is empty", op.Path)
	}
	return op, i, nil
}

func parsePatchUpdate(lines []string, start int) (PatchOp, int, error) {
	op := PatchOp{Kind: PatchOpUpdate, Path: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[start]), "*** Update File: "))}
	if op.Path == "" {
		return PatchOp{}, 0, fmt.Errorf("apply_patch: update file path is empty")
	}
	i := start + 1
	if i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "*** Move to: ") {
		op.MoveTo = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "*** Move to: "))
		if op.MoveTo == "" {
			return PatchOp{}, 0, fmt.Errorf("apply_patch: move target is empty")
		}
		i++
	}
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "*** End of File":
			i++
		case strings.HasPrefix(trimmed, "*** "):
			return op, i, nil
		case strings.HasPrefix(trimmed, "@@"):
			hunk, next, err := parsePatchHunk(lines, i)
			if err != nil {
				return PatchOp{}, 0, err
			}
			op.Hunks = append(op.Hunks, hunk)
			i = next
		default:
			return PatchOp{}, 0, fmt.Errorf("apply_patch: expected @@ hunk in update for %q at patch line %d, got %q", op.Path, i+1, trimmed)
		}
	}
	if len(op.Hunks) == 0 && op.MoveTo == "" {
		return PatchOp{}, 0, fmt.Errorf("apply_patch: update file %q has no hunks", op.Path)
	}
	return op, i, nil
}

func parsePatchHunk(lines []string, start int) (PatchHunk, int, error) {
	i := start + 1
	var hunk PatchHunk
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "@@") || strings.HasPrefix(trimmed, "*** ") {
			break
		}
		if trimmed == "*** End of File" {
			i++
			continue
		}
		if line == "" {
			return PatchHunk{}, 0, fmt.Errorf("apply_patch: invalid empty hunk line at patch line %d\nnearby patch lines:\n%s",
				i+1, formatPatchNearbyPatchLines(lines, start, i))
		}
		prefix := line[0]
		if prefix != ' ' && prefix != '+' && prefix != '-' {
			return PatchHunk{}, 0, fmt.Errorf("apply_patch: invalid hunk line at patch line %d\nnearby patch lines:\n%s",
				i+1, formatPatchNearbyPatchLines(lines, start, i))
		}
		hunk.Lines = append(hunk.Lines, PatchLine{Kind: prefix, Text: line[1:]})
		i++
	}
	if len(hunk.Lines) == 0 {
		return PatchHunk{}, 0, fmt.Errorf("apply_patch: empty hunk")
	}
	return hunk, i, nil
}

func (d PatchDocument) TargetPaths() []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(d.Ops))
	for _, op := range d.Ops {
		for _, raw := range []string{op.Path, op.MoveTo} {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if _, ok := seen[raw]; ok {
				continue
			}
			seen[raw] = struct{}{}
			out = append(out, raw)
		}
	}
	return out
}

func ApplyPatch(root string, doc PatchDocument) (ApplyPatchReport, error) {
	if strings.TrimSpace(root) == "" {
		return ApplyPatchReport{}, fmt.Errorf("apply_patch: workspace root is empty")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return ApplyPatchReport{}, err
	}

	touched := make([]string, 0, len(doc.Ops))
	pins := make([]ApplyPatchPin, 0, len(doc.Ops))
	results := make([]ApplyPatchResult, 0, len(doc.Ops))
	var failures []ApplyPatchResult
	for _, op := range doc.Ops {
		result, opTouched, opPins, opErr := applyPatchOp(rootAbs, op)
		results = append(results, result)
		if opErr != nil {
			failures = append(failures, result)
			continue
		}
		touched = append(touched, opTouched...)
		pins = append(pins, opPins...)
	}
	report := ApplyPatchReport{
		Files:   touched,
		Pins:    mergeApplyPatchPins(pins),
		Results: results,
	}
	if len(failures) > 0 {
		return report, newApplyPatchExecutionError(failures)
	}
	return report, nil
}

func applyPatchOp(rootAbs string, op PatchOp) (ApplyPatchResult, []string, []ApplyPatchPin, error) {
	result := ApplyPatchResult{Path: filepath.ToSlash(strings.TrimSpace(op.Path))}
	target, err := resolvePatchPath(rootAbs, op.Path)
	if err != nil {
		result.Err = err.Error()
		return result, nil, nil, err
	}
	if info, statErr := os.Stat(target); statErr == nil {
		result.PathExists = true
		if op.Kind == PatchOpDelete && info.IsDir() {
			result.Err = fmt.Sprintf("apply_patch: delete file target %q is a directory", op.Path)
			return result, nil, nil, fmt.Errorf("%s", result.Err)
		}
	}
	switch op.Kind {
	case PatchOpAdd:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			result.Err = err.Error()
			return result, nil, nil, err
		}
		if result.PathExists {
			err := fmt.Errorf("apply_patch: add file target %q already exists", op.Path)
			result.Err = err.Error()
			return result, nil, nil, err
		}
		if err := os.WriteFile(target, []byte(strings.Join(op.Add, "\n")+"\n"), 0o644); err != nil {
			result.Err = err.Error()
			return result, nil, nil, err
		}
		var pins []ApplyPatchPin
		if len(op.Add) > 0 {
			pins = append(pins, ApplyPatchPin{
				Path:      filepath.ToSlash(op.Path),
				StartLine: 1,
				LineCount: len(op.Add),
			})
		}
		return result, []string{filepath.ToSlash(op.Path)}, pins, nil
	case PatchOpDelete:
		if err := os.Remove(target); err != nil {
			result.Err = err.Error()
			return result, nil, nil, err
		}
		return result, []string{filepath.ToSlash(op.Path)}, nil, nil
	case PatchOpUpdate:
		updated, ranges, err := applyPatchUpdateFile(target, op)
		if err != nil {
			result.Err = err.Error()
			return result, nil, nil, err
		}
		displayPath := filepath.ToSlash(op.Path)
		if strings.TrimSpace(op.MoveTo) != "" {
			moveTo, err := resolvePatchPath(rootAbs, op.MoveTo)
			if err != nil {
				result.Err = err.Error()
				return result, nil, nil, err
			}
			if err := os.MkdirAll(filepath.Dir(moveTo), 0o755); err != nil {
				result.Err = err.Error()
				return result, nil, nil, err
			}
			if err := os.WriteFile(moveTo, updated, 0o644); err != nil {
				result.Err = err.Error()
				return result, nil, nil, err
			}
			if moveTo != target {
				if err := os.Remove(target); err != nil {
					result.Err = err.Error()
					return result, nil, nil, err
				}
			}
			displayPath = filepath.ToSlash(op.MoveTo)
		} else {
			if err := os.WriteFile(target, updated, 0o644); err != nil {
				result.Err = err.Error()
				return result, nil, nil, err
			}
		}
		for i := range ranges {
			ranges[i].Path = displayPath
		}
		return result, []string{displayPath}, ranges, nil
	default:
		err := fmt.Errorf("apply_patch: unsupported op kind %q", op.Kind)
		result.Err = err.Error()
		return result, nil, nil, err
	}
}

func resolvePatchPath(rootAbs, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("apply_patch: empty file path")
	}
	if filepath.IsAbs(raw) {
		return "", fmt.Errorf("apply_patch: absolute path %q is not allowed", raw)
	}
	target := filepath.Clean(filepath.Join(rootAbs, filepath.FromSlash(raw)))
	rel, err := filepath.Rel(rootAbs, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("apply_patch: path %q escapes workspace root", raw)
	}
	return target, nil
}

func applyPatchUpdateFile(path string, op PatchOp) ([]byte, []ApplyPatchPin, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	decoded, err := decodeTextFile(data)
	if err != nil {
		return nil, nil, err
	}
	original, hadFinalNewline := splitPatchLines(decoded.Text)
	updated, ranges, err := applyPatchHunks(filepath.ToSlash(op.Path), original, op.Hunks)
	if err != nil {
		return nil, nil, err
	}
	lineEnding := decoded.LineEnding
	if lineEnding == "" {
		lineEnding = "\n"
	}
	text := strings.Join(updated, lineEnding)
	if hadFinalNewline && len(updated) > 0 {
		text += lineEnding
	}
	if hadFinalNewline && len(updated) == 0 {
		text = ""
	}
	encoded, err := encodeTextFile(text, decoded.Encoding)
	if err != nil {
		return nil, nil, err
	}
	return encoded, ranges, nil
}

func splitPatchLines(text string) ([]string, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	hadFinalNewline := strings.HasSuffix(text, "\n")
	if hadFinalNewline {
		text = strings.TrimSuffix(text, "\n")
	}
	if text == "" {
		return nil, hadFinalNewline
	}
	return strings.Split(text, "\n"), hadFinalNewline
}

type patchHunkCheck struct {
	Start             int
	Matched           bool
	Failure           string
	LastMatchLine     int
	ExpectedAnchor    string
	RemainingAnchors  int
	NearbyAnchorLine  int
	NearbyFailureLine int
	HasNearbyLines    bool
}

func applyPatchHunks(path string, original []string, hunks []PatchHunk) ([]string, []ApplyPatchPin, error) {
	checks := make([]patchHunkCheck, 0, len(hunks))
	cursor := 0
	failed := false
	for _, hunk := range hunks {
		check := inspectPatchHunk(original, cursor, hunk)
		checks = append(checks, check)
		if !check.Matched {
			failed = true
			continue
		}
		cursor = check.Start + countPatchAnchorLines(hunk)
	}
	if failed {
		return nil, nil, newApplyPatchStructuredError(formatPatchHunkInspectionFailure(path, original, checks), path, 0)
	}

	cursor = 0
	result := make([]string, 0, len(original))
	ranges := make([]ApplyPatchPin, 0, len(hunks))
	for hunkIndex, hunk := range hunks {
		start := checks[hunkIndex].Start
		result = append(result, original[cursor:start]...)
		pos := start
		rangeStart := len(result) + 1
		changed := false
		for _, line := range hunk.Lines {
			switch line.Kind {
			case ' ':
				result = append(result, original[pos])
				pos++
			case '-':
				changed = true
				pos++
			case '+':
				changed = true
				result = append(result, line.Text)
			default:
				return nil, nil, fmt.Errorf("invalid patch line kind %q", string(line.Kind))
			}
		}
		if changed {
			rangeEnd := len(result)
			if rangeEnd >= rangeStart {
				ranges = append(ranges, ApplyPatchPin{
					StartLine: rangeStart,
					LineCount: rangeEnd - rangeStart + 1,
				})
			}
		}
		cursor = pos
	}
	result = append(result, original[cursor:]...)
	return result, ranges, nil
}

func inspectPatchHunk(original []string, cursor int, hunk PatchHunk) patchHunkCheck {
	anchors := patchHunkAnchors(hunk)
	if len(anchors) == 0 {
		return patchHunkCheck{Start: cursor, Matched: true}
	}
	bestMatched := 0
	bestStart := cursor
	bestLastMatch := 0
	searchLimit := len(original) - len(anchors)
	if searchLimit < cursor {
		searchLimit = cursor
	}
	for start := cursor; start <= searchLimit; start++ {
		matched := 0
		for matched < len(anchors) && start+matched < len(original) && equalPatchLine(original[start+matched], anchors[matched]) {
			matched++
		}
		if matched == len(anchors) {
			return patchHunkCheck{
				Start:         start,
				Matched:       true,
				LastMatchLine: start + matched,
			}
		}
		if matched > bestMatched {
			bestMatched = matched
			bestStart = start
			bestLastMatch = start + matched
		}
	}
	check := patchHunkCheck{
		Start:            bestStart,
		ExpectedAnchor:   formatExpectedHunkFailureLine(hunk, bestMatched),
		RemainingAnchors: remainingPatchAnchorLines(hunk, bestMatched),
		LastMatchLine:    bestLastMatch,
	}
	if bestMatched == 0 {
		check.Failure = "no anchor lines matched"
		return check
	}
	check.Failure = "failed to locate complete hunk after partial anchor match"
	check.NearbyAnchorLine = bestLastMatch
	check.NearbyFailureLine = bestLastMatch + 1
	check.HasNearbyLines = true
	return check
}

func patchHunkAnchors(hunk PatchHunk) []string {
	out := make([]string, 0, len(hunk.Lines))
	for _, line := range hunk.Lines {
		if line.Kind == '+' {
			continue
		}
		out = append(out, line.Text)
	}
	return out
}

func countPatchAnchorLines(hunk PatchHunk) int {
	count := 0
	for _, line := range hunk.Lines {
		if line.Kind != '+' {
			count++
		}
	}
	return count
}

func remainingPatchAnchorLines(hunk PatchHunk, matchedCount int) int {
	total := countPatchAnchorLines(hunk)
	if matchedCount < 0 {
		matchedCount = 0
	}
	if matchedCount > total {
		matchedCount = total
	}
	remaining := total - matchedCount - 1
	if remaining < 0 {
		return 0
	}
	return remaining
}

func formatPatchHunkInspectionFailure(path string, original []string, checks []patchHunkCheck) string {
	var b strings.Builder
	b.WriteString("Patch failed: ")
	b.WriteString(path)
	b.WriteString("\n\nAll hunks were checked against the same original file snapshot.\nBecause one or more hunks failed, no changes were applied to this file.")
	for i, check := range checks {
		b.WriteString("\n\nHunk ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(": ")
		if check.Matched {
			b.WriteString("matched")
			continue
		}
		b.WriteString("failed\nReason: ")
		b.WriteString(check.Failure)
		if check.LastMatchLine > 0 {
			b.WriteString("\nLast matched anchor at file line ")
			b.WriteString(strconv.Itoa(check.LastMatchLine))
			b.WriteString(":\n    ")
			b.WriteString(actualPatchLine(original, check.LastMatchLine-1))
		}
		if strings.TrimSpace(check.ExpectedAnchor) != "" {
			b.WriteString("\n\nNext expected anchor:\n    ")
			b.WriteString(check.ExpectedAnchor)
		}
		if check.HasNearbyLines {
			b.WriteString("\n\nNearby lines:\n")
			b.WriteString(formatPatchLineWindowWithRemaining(original, check.NearbyAnchorLine-1, check.NearbyFailureLine-1, check.RemainingAnchors, "(file is empty)"))
		} else {
			b.WriteString("\n\nThis anchor doesn't exist. The file may have been modified since the patch was generated.")
			b.WriteString("\nYou MUST re-read the exact current text around the failed hunk and verify whether the intended change is still needed before retrying. Do not retry from memory.")
		}
	}
	return b.String()
}

func withPatchLine(err error, index int) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "patch line") {
		return err
	}
	return fmt.Errorf("%s (near patch line %d)", msg, index+1)
}

func actualPatchLine(lines []string, index int) string {
	if index < 0 || index >= len(lines) {
		return "<EOF>"
	}
	return lines[index]
}

func patchNearbyAnchor(start, current int) int {
	anchor := current - 1
	if anchor < start {
		anchor = current
	}
	return anchor
}

func formatPatchNearbyLines(lines []string, anchor int, failed int) string {
	return formatPatchLineWindow(lines, anchor, failed, "(file is empty)")
}

func formatPatchNearbyPatchLines(lines []string, start int, failed int) string {
	return formatPatchLineWindow(lines, patchNearbyAnchor(start, failed), failed, "(patch is empty)")
}

func formatPatchLineWindow(lines []string, anchor int, failed int, emptyLabel string) string {
	if len(lines) == 0 {
		return emptyLabel
	}
	if anchor < 0 {
		anchor = 0
	}
	if anchor >= len(lines) {
		anchor = len(lines) - 1
	}
	start := anchor - 1
	if start < 0 {
		start = 0
	}
	end := anchor + 2
	if end >= len(lines) {
		end = len(lines) - 1
	}
	var b strings.Builder
	for i := start; i <= end; i++ {
		marker := " "
		switch {
		case i == failed:
			marker = "!"
		case i == anchor:
			marker = ">"
		}
		b.WriteString(marker)
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString("|")
		b.WriteString(lines[i])
		if i != end || failed == len(lines) {
			b.WriteString("\n")
		}
	}
	if failed == len(lines) {
		b.WriteString("!")
		b.WriteString(strconv.Itoa(failed + 1))
		b.WriteString("|<EOF>")
	}
	return b.String()
}

func formatPatchLineWindowWithRemaining(lines []string, anchor int, failed int, extraAfter int, emptyLabel string) string {
	if len(lines) == 0 {
		return emptyLabel
	}
	if anchor < 0 {
		anchor = 0
	}
	if anchor >= len(lines) {
		anchor = len(lines) - 1
	}
	start := anchor - 1
	if start < 0 {
		start = 0
	}
	end := anchor + 2 + extraAfter
	if end >= len(lines) {
		end = len(lines) - 1
	}
	var b strings.Builder
	for i := start; i <= end; i++ {
		marker := " "
		switch {
		case i == failed:
			marker = "!"
		case i == anchor:
			marker = ">"
		}
		b.WriteString(marker)
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString("|")
		b.WriteString(lines[i])
		if i != end || failed == len(lines) {
			b.WriteString("\n")
		}
	}
	if failed == len(lines) {
		b.WriteString("!")
		b.WriteString(strconv.Itoa(failed + 1))
		b.WriteString("|<EOF>")
	}
	return b.String()
}

func mergeApplyPatchPins(ranges []ApplyPatchPin) []ApplyPatchPin {
	if len(ranges) == 0 {
		return nil
	}
	merged := make([]ApplyPatchPin, 0, len(ranges))
	for _, rng := range ranges {
		if strings.TrimSpace(rng.Path) == "" || rng.StartLine <= 0 || rng.LineCount <= 0 {
			continue
		}
		if len(merged) == 0 {
			merged = append(merged, rng)
			continue
		}
		last := &merged[len(merged)-1]
		lastEnd := last.StartLine + last.LineCount - 1
		currentEnd := rng.StartLine + rng.LineCount - 1
		if last.Path == rng.Path && rng.StartLine <= lastEnd+1 {
			if currentEnd > lastEnd {
				last.LineCount = currentEnd - last.StartLine + 1
			}
			continue
		}
		merged = append(merged, rng)
	}
	return merged
}

func formatExpectedHunkFailureLine(hunk PatchHunk, matchedCount int) string {
	if matchedCount < 0 {
		matchedCount = 0
	}
	seen := 0
	for _, line := range hunk.Lines {
		if line.Kind == '+' {
			continue
		}
		if seen == matchedCount {
			return line.Text
		}
		seen++
	}
	for _, line := range hunk.Lines {
		if line.Kind == '+' {
			continue
		}
		return line.Text
	}
	return ""
}

func formatExpectedHunkLastMatchedLine(hunk PatchHunk, matchedCount int) string {
	if matchedCount <= 0 {
		return "(none)"
	}
	return formatExpectedHunkFailureLine(hunk, matchedCount-1)
}

func SummarizeApplyPatch(report ApplyPatchReport) string {
	if len(report.Files) == 0 {
		if len(report.Results) > 0 {
			return "apply_patch success: 0 files"
		}
		return "apply_patch success"
	}
	if len(report.Files) == 1 {
		return "apply_patch success: " + report.Files[0]
	}
	return fmt.Sprintf("apply_patch success: %d files: %s", len(report.Files), strings.Join(report.Files, ", "))
}

func newApplyPatchExecutionError(results []ApplyPatchResult) error {
	if len(results) == 0 {
		return fmt.Errorf("apply_patch failed")
	}
	first := strings.TrimSpace(results[0].Err)
	if len(results) == 1 {
		return &applyPatchStructuredError{
			message: fmt.Sprintf("apply_patch partial failure: 1 patch block failed\n\nDetails:\n%s", first),
			info: ApplyPatchFailureInfo{
				LastMatchPath: strings.TrimSpace(results[0].Path),
			},
		}
	}
	lines := make([]string, 0, len(results))
	for _, result := range results {
		path := strings.TrimSpace(result.Path)
		errText := strings.TrimSpace(result.Err)
		if path == "" {
			lines = append(lines, errText)
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s: %s", path, errText))
	}
	return fmt.Errorf("apply_patch partial failure: %d patch blocks failed\n\nDetails:\n%s", len(results), strings.Join(lines, "\n"))
}
