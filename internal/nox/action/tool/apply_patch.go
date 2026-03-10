package tool

import (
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

type ApplyPatchReport struct {
	Files []string
}

func ParseApplyPatchDocument(content string) (PatchDocument, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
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
			return PatchHunk{}, 0, fmt.Errorf("apply_patch: invalid empty hunk line at patch line %d", i+1)
		}
		prefix := line[0]
		if prefix != ' ' && prefix != '+' && prefix != '-' {
			return PatchHunk{}, 0, fmt.Errorf("apply_patch: invalid hunk line at patch line %d: %q", i+1, line)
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
		return ApplyPatchReport{}, fmt.Errorf("apply_patch: project root is empty")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return ApplyPatchReport{}, err
	}

	touched := make([]string, 0, len(doc.Ops))
	for _, op := range doc.Ops {
		switch op.Kind {
		case PatchOpAdd:
			target, err := resolvePatchPath(rootAbs, op.Path)
			if err != nil {
				return ApplyPatchReport{}, err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return ApplyPatchReport{}, err
			}
			if _, err := os.Stat(target); err == nil {
				return ApplyPatchReport{}, fmt.Errorf("apply_patch: add file target %q already exists", op.Path)
			}
			if err := os.WriteFile(target, []byte(strings.Join(op.Add, "\n")+"\n"), 0o644); err != nil {
				return ApplyPatchReport{}, err
			}
			touched = append(touched, filepath.ToSlash(op.Path))
		case PatchOpDelete:
			target, err := resolvePatchPath(rootAbs, op.Path)
			if err != nil {
				return ApplyPatchReport{}, err
			}
			if err := os.Remove(target); err != nil {
				return ApplyPatchReport{}, err
			}
			touched = append(touched, filepath.ToSlash(op.Path))
		case PatchOpUpdate:
			target, err := resolvePatchPath(rootAbs, op.Path)
			if err != nil {
				return ApplyPatchReport{}, err
			}
			updated, err := applyPatchUpdateFile(target, op)
			if err != nil {
				return ApplyPatchReport{}, err
			}
			finalPath := target
			displayPath := filepath.ToSlash(op.Path)
			if strings.TrimSpace(op.MoveTo) != "" {
				moveTo, err := resolvePatchPath(rootAbs, op.MoveTo)
				if err != nil {
					return ApplyPatchReport{}, err
				}
				if err := os.MkdirAll(filepath.Dir(moveTo), 0o755); err != nil {
					return ApplyPatchReport{}, err
				}
				if err := os.WriteFile(moveTo, updated, 0o644); err != nil {
					return ApplyPatchReport{}, err
				}
				if moveTo != target {
					if err := os.Remove(target); err != nil {
						return ApplyPatchReport{}, err
					}
				}
				finalPath = moveTo
				displayPath = filepath.ToSlash(op.MoveTo)
			} else {
				if err := os.WriteFile(target, updated, 0o644); err != nil {
					return ApplyPatchReport{}, err
				}
			}
			_ = finalPath
			touched = append(touched, displayPath)
		default:
			return ApplyPatchReport{}, fmt.Errorf("apply_patch: unsupported op kind %q", op.Kind)
		}
	}
	return ApplyPatchReport{Files: touched}, nil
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
		return "", fmt.Errorf("apply_patch: path %q escapes project root", raw)
	}
	return target, nil
}

func applyPatchUpdateFile(path string, op PatchOp) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	original, hadFinalNewline := splitPatchLines(string(data))
	updated, err := applyPatchHunks(filepath.ToSlash(op.Path), original, op.Hunks)
	if err != nil {
		return nil, err
	}
	text := strings.Join(updated, "\n")
	if hadFinalNewline && len(updated) > 0 {
		text += "\n"
	}
	if hadFinalNewline && len(updated) == 0 {
		text = ""
	}
	return []byte(text), nil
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

func applyPatchHunks(path string, original []string, hunks []PatchHunk) ([]string, error) {
	cursor := 0
	result := make([]string, 0, len(original))
	for hunkIndex, hunk := range hunks {
		start, err := locatePatchHunk(path, original, cursor, hunkIndex, hunk)
		if err != nil {
			return nil, err
		}
		result = append(result, original[cursor:start]...)
		pos := start
		for _, line := range hunk.Lines {
			switch line.Kind {
			case ' ':
				if pos >= len(original) || original[pos] != line.Text {
					return nil, fmt.Errorf("apply_patch: %s: hunk %d context mismatch at file line %d: expected %q, got %q\nnearby lines:\n%s",
						path, hunkIndex+1, pos+1, line.Text, actualPatchLine(original, pos), formatPatchNearbyLines(original, pos))
				}
				result = append(result, original[pos])
				pos++
			case '-':
				if pos >= len(original) || original[pos] != line.Text {
					return nil, fmt.Errorf("apply_patch: %s: hunk %d delete mismatch at file line %d: expected %q, got %q\nnearby lines:\n%s",
						path, hunkIndex+1, pos+1, line.Text, actualPatchLine(original, pos), formatPatchNearbyLines(original, pos))
				}
				pos++
			case '+':
				result = append(result, line.Text)
			default:
				return nil, fmt.Errorf("invalid patch line kind %q", string(line.Kind))
			}
		}
		cursor = pos
	}
	result = append(result, original[cursor:]...)
	return result, nil
}

func locatePatchHunk(path string, original []string, cursor int, hunkIndex int, hunk PatchHunk) (int, error) {
	needle := make([]string, 0, len(hunk.Lines))
	for _, line := range hunk.Lines {
		if line.Kind == '+' {
			continue
		}
		needle = append(needle, line.Text)
	}
	if len(needle) == 0 {
		return cursor, nil
	}
	for start := cursor; start+len(needle) <= len(original); start++ {
		match := true
		for offset, want := range needle {
			if original[start+offset] != want {
				match = false
				break
			}
		}
		if match {
			return start, nil
		}
	}
	searchStart := cursor
	if searchStart < 0 {
		searchStart = 0
	}
	return 0, fmt.Errorf("apply_patch: %s: failed to locate hunk %d\nexpected context:\n%s\nsearch started near file line %d\nnearby lines:\n%s",
		path, hunkIndex+1, formatExpectedHunkContext(hunk), searchStart+1, formatPatchNearbyLines(original, searchStart))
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

func formatPatchNearbyLines(lines []string, center int) string {
	if len(lines) == 0 {
		return "(file is empty)"
	}
	start := center - 2
	if start < 0 {
		start = 0
	}
	end := center + 2
	if end >= len(lines) {
		end = len(lines) - 1
	}
	var b strings.Builder
	for i := start; i <= end; i++ {
		marker := " "
		if i == center {
			marker = ">"
		}
		b.WriteString(marker)
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString("|")
		b.WriteString(lines[i])
		if i != end {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func formatExpectedHunkContext(hunk PatchHunk) string {
	var b strings.Builder
	for i, line := range hunk.Lines {
		if line.Kind == '+' {
			continue
		}
		b.WriteByte(line.Kind)
		b.WriteString(line.Text)
		if i != len(hunk.Lines)-1 {
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func SummarizeApplyPatch(report ApplyPatchReport) string {
	if len(report.Files) == 0 {
		return "apply_patch"
	}
	if len(report.Files) == 1 {
		return "apply_patch " + report.Files[0]
	}
	return fmt.Sprintf("apply_patch %d files: %s", len(report.Files), strings.Join(report.Files, ", "))
}
