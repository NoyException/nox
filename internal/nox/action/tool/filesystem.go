package tool

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
)

const filesystemRootInputKey = "__project_root"
const filesystemSeedRenderOutputInputKey = "__seed_render_output"
const filesystemListMaxEntries = 30
const filesystemReadRangeMaxLines = 300
const filesystemSearchDefaultMaxResults = 30
const filesystemSearchMaxFileSizeBytes int64 = 1 << 20

type Filesystem struct{}

type filesystemRenderedLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
	Hash string `json:"hash,omitempty"`
}

type filesystemRenderedOutput struct {
	Method         string                   `json:"method"`
	Path           string                   `json:"path"`
	ResolvedPath   string                   `json:"resolved_path"`
	ProjectRoot    string                   `json:"project_root"`
	Stale          bool                     `json:"stale"`
	StartLine      int                      `json:"start_line"`
	EndLine        int                      `json:"end_line"`
	LineCount      int                      `json:"line_count"`
	RequestedCount int                      `json:"requested_count"`
	Truncated      bool                     `json:"truncated"`
	Lines          []filesystemRenderedLine `json:"lines"`
	Entries        []string                 `json:"entries"`
	Files          []string                 `json:"files"`
	Meta           map[string]any           `json:"meta"`
	Content        string                   `json:"content"`
	Display        string                   `json:"display"`
}

func (Filesystem) Spec() Spec {
	return Spec{
		Name:        "filesystem",
		Description: "detached read-only filesystem capability",
		Operations: []OperationSpec{
			{
				Name:        "list",
				Description: "List a directory and persist the latest directory snapshot.",
				InputSchema: `{"method":"list","path":"."}`,
			},
			{
				Name:        "read_range",
				Description: "Read a bounded file range into a detached file artifact.",
				InputSchema: `{"method":"read_range","path":"go.mod","start_line":1,"line_count":20}`,
			},
			{
				Name:        "search",
				Description: "Search files and persist the latest result snapshot.",
				InputSchema: `{"method":"search","path":".","filename_regex":".*\\.go$","content":"needle"}`,
			},
		},
		Methods: []OperationSpec{
			{
				Name:        "list",
				Description: "List a directory and persist the latest directory snapshot.",
				InputSchema: `{"method":"list","path":"."}`,
			},
			{
				Name:        "read_range",
				Description: "Read a bounded file range into a detached file artifact.",
				InputSchema: `{"method":"read_range","path":"go.mod","start_line":1,"line_count":20}`,
			},
			{
				Name:        "search",
				Description: "Search files and persist the latest result snapshot.",
				InputSchema: `{"method":"search","path":".","filename_regex":".*\\.go$","content":"needle"}`,
			},
		},
	}
}

func (Filesystem) Start(ctx context.Context, req StartRequest) (State, error) {
	state := State{
		ActionID: req.ActionID,
		Name:     req.Name,
		Status:   StatusCompleted,
		Snapshot: map[string]any{"input": CloneMap(req.Input)},
	}
	return (Filesystem{}).Update(ctx, state, ControlRequest{ActionID: req.ActionID})
}

func FilesystemRenderKeyForInput(projectRoot string, input map[string]any) (string, error) {
	if input == nil {
		return "", fmt.Errorf("filesystem input is nil")
	}
	method, _ := input["method"].(string)
	method = strings.TrimSpace(strings.ToLower(method))
	pathValue, _ := input["path"].(string)
	pathValue = strings.TrimSpace(pathValue)
	if method == "" || pathValue == "" {
		return "", fmt.Errorf("filesystem method/path are required")
	}
	resolvedPath, _, err := resolveFilesystemPath(projectRoot, pathValue)
	if err != nil {
		return "", err
	}
	return filesystemRenderKey(method, resolvedPath), nil
}

func (Filesystem) Cancel(_ context.Context, state State, _ ControlRequest) (State, error) {
	state.Status = StatusCancelled
	state.Summary = "filesystem action cancelled"
	return state, nil
}

func (Filesystem) Update(_ context.Context, state State, req ControlRequest) (State, error) {
	input, _ := state.Snapshot["input"].(map[string]any)
	input = CloneMap(input)
	if len(req.Input) > 0 {
		for k, v := range req.Input {
			input[k] = v
		}
	}
	state.Snapshot["input"] = CloneMap(input)

	method, _ := input["method"].(string)
	method = strings.TrimSpace(strings.ToLower(method))
	pathValue, _ := input["path"].(string)
	pathValue = strings.TrimSpace(pathValue)
	if method == "" || pathValue == "" {
		state.Status = StatusErrored
		state.Error = "filesystem.input.method and filesystem.input.path are required"
		state.Summary = state.Error
		return state, nil
	}

	projectRoot, _ := input[filesystemRootInputKey].(string)
	resolvedPath, rootForOutput, err := resolveFilesystemPath(projectRoot, pathValue)
	if err != nil {
		state.Status = StatusErrored
		state.Error = err.Error()
		state.Summary = err.Error()
		return state, nil
	}

	state.RenderKey = filesystemRenderKey(method, resolvedPath)
	base := map[string]any{
		"input":         CloneMap(input),
		"method":        method,
		"path":          pathValue,
		"resolved_path": resolvedPath,
		"project_root":  rootForOutput,
		"stale":         false,
	}

	var next map[string]any
	switch method {
	case "list":
		next, err = updateFilesystemListSnapshot(resolvedPath, base)
	case "read_range":
		next, err = updateFilesystemReadSnapshot(resolvedPath, input, base, state.Snapshot)
	case "search":
		next, err = updateFilesystemSearchSnapshot(resolvedPath, input, base)
	default:
		err = fmt.Errorf("unsupported filesystem method %q", method)
	}
	if err != nil {
		state.Status = StatusErrored
		state.Error = err.Error()
		state.Summary = err.Error()
		return state, nil
	}

	state.Status = StatusCompleted
	state.Error = ""
	state.Snapshot = next
	state.Summary = summarizeFilesystemSnapshot(next)
	state.Result = map[string]any{"render_key": state.RenderKey}
	return state, nil
}

func (Filesystem) Status(ctx context.Context, state State, req ControlRequest) (State, error) {
	return (Filesystem{}).Update(ctx, state, req)
}

func (Filesystem) Render(state State) (action.Rendered, error) {
	output := CloneMap(state.Snapshot)
	summary := summarizeFilesystemSnapshot(state.Snapshot)
	output["meta"] = filesystemRenderMeta(state.Snapshot)
	output["content"] = filesystemRenderContent(state.Snapshot)
	display := filesystemRenderDisplay(state.Snapshot)
	output["display"] = display
	method, _ := state.Snapshot["method"].(string)
	if stale, _ := state.Snapshot["stale"].(bool); stale && strings.TrimSpace(method) != "read_range" {
		summary = fmt.Sprintf("%v is stale", state.Snapshot["resolved_path"])
	}
	return action.Rendered{
		ActionID:  state.ActionID,
		RenderKey: state.RenderKey,
		Summary:   summary,
		Display:   display,
		Output:    output,
	}, nil
}

func (f Filesystem) Run(ctx context.Context, req Request, _ func(delta string)) (Result, error) {
	return RunDetached(f, ctx, req)
}

func filesystemRenderMeta(snapshot map[string]any) map[string]any {
	method, _ := snapshot["method"].(string)
	meta := map[string]any{
		"method":        method,
		"path":          snapshot["path"],
		"resolved_path": snapshot["resolved_path"],
		"stale":         snapshot["stale"],
	}
	switch method {
	case "list":
		meta["resource_type"] = "directory"
		meta["entry_count"] = len(stringSliceFromAny(snapshot["entries"]))
	case "read_range":
		meta["resource_type"] = "file"
		meta["file_type"] = "file"
		meta["start_line"] = snapshot["start_line"]
		meta["end_line"] = snapshot["end_line"]
		meta["line_count"] = snapshot["line_count"]
		meta["requested_count"] = snapshot["requested_count"]
		meta["truncated"] = snapshot["truncated"]
		if rawMeta, ok := snapshot["meta"].(map[string]any); ok {
			meta["size"] = rawMeta["size"]
			meta["mtime_unix_milli"] = rawMeta["mtime_unix_milli"]
		}
	case "search":
		meta["resource_type"] = "search"
		meta["filename_regex"] = snapshot["filename_regex"]
		meta["content_query"] = snapshot["content"]
		meta["returned_count"] = snapshot["returned_count"]
		meta["total_matches"] = snapshot["total_matches"]
		meta["truncated"] = snapshot["truncated"]
		meta["skipped_large_files"] = snapshot["skipped_large_files"]
	}
	return filesystemPruneEmptyMeta(meta)
}

func filesystemRenderContent(snapshot map[string]any) string {
	method, _ := snapshot["method"].(string)
	path, _ := snapshot["path"].(string)
	if stale, _ := snapshot["stale"].(bool); stale && strings.TrimSpace(method) != "read_range" {
		return fmt.Sprintf("(stale placeholder for %s)", strings.TrimSpace(path))
	}
	switch method {
	case "list":
		return filesystemListContent(stringSliceFromAny(snapshot["entries"]))
	case "read_range":
		return filesystemReadContent(lineSliceFromAny(snapshot["lines"]))
	case "search":
		return strings.Join(stringSliceFromAny(snapshot["files"]), "\n")
	default:
		return ""
	}
}

func filesystemListContent(entries []string) string {
	if len(entries) == 0 {
		return "(empty directory)"
	}
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSuffix(entry, "/")
		entryType := "file"
		if strings.HasSuffix(entry, "/") {
			entryType = "dir"
		}
		lines = append(lines, fmt.Sprintf("%s [%s]", name, entryType))
	}
	return strings.Join(lines, "\n")
}

func filesystemReadContent(lines []map[string]any) string {
	if len(lines) == 0 {
		return "(empty file range)"
	}
	rendered := make([]string, 0, len(lines))
	prevLineNo := 0
	for _, line := range lines {
		lineNo, _ := numberToInt(line["line"])
		text, _ := line["text"].(string)
		if prevLineNo > 0 && lineNo-prevLineNo > 1 {
			rendered = append(rendered, "...")
		}
		rendered = append(rendered, fmt.Sprintf("%d|%s", lineNo, text))
		prevLineNo = lineNo
	}
	return strings.Join(rendered, "\n")
}

func mergeFilesystemRenderedOutput(current, incoming map[string]any) map[string]any {
	currentOutput, ok := decodeFilesystemRenderedOutput(current)
	if !ok {
		return CloneMap(incoming)
	}
	incomingOutput, ok := decodeFilesystemRenderedOutput(incoming)
	if !ok {
		return CloneMap(incoming)
	}
	if strings.TrimSpace(incomingOutput.Method) != "read_range" {
		return CloneMap(incoming)
	}
	if strings.TrimSpace(currentOutput.Method) != "read_range" {
		return CloneMap(incoming)
	}
	if !sameFilesystemReadTarget(currentOutput, incomingOutput) {
		return CloneMap(incoming)
	}

	merged, _ := mergeFilesystemReadOutputs(currentOutput, incomingOutput)
	snapshot := encodeFilesystemRenderedOutput(merged)
	snapshot["content"] = filesystemRenderContent(snapshot)
	snapshot["display"] = filesystemRenderDisplay(snapshot)
	snapshot["meta"] = filesystemRenderMeta(snapshot)
	return snapshot
}

func decodeFilesystemRenderedOutput(raw map[string]any) (filesystemRenderedOutput, bool) {
	if len(raw) == 0 {
		return filesystemRenderedOutput{}, false
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return filesystemRenderedOutput{}, false
	}
	var out filesystemRenderedOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return filesystemRenderedOutput{}, false
	}
	if strings.TrimSpace(out.Method) == "" || strings.TrimSpace(out.Path) == "" {
		return filesystemRenderedOutput{}, false
	}
	return out, true
}

func encodeFilesystemRenderedOutput(out filesystemRenderedOutput) map[string]any {
	data, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	var snapshot map[string]any
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil
	}
	return snapshot
}

func mergeFilesystemRenderedLines(current, incoming []filesystemRenderedLine) []filesystemRenderedLine {
	merged := map[int]filesystemRenderedLine{}
	for _, lines := range [][]filesystemRenderedLine{current, incoming} {
		for _, line := range lines {
			if line.Line <= 0 {
				continue
			}
			merged[line.Line] = line
		}
	}
	if len(merged) == 0 {
		return nil
	}
	lineNos := make([]int, 0, len(merged))
	for lineNo := range merged {
		lineNos = append(lineNos, lineNo)
	}
	sort.Ints(lineNos)
	out := make([]filesystemRenderedLine, 0, len(lineNos))
	for _, lineNo := range lineNos {
		out = append(out, merged[lineNo])
	}
	return out
}

func sameFilesystemReadTarget(current, incoming filesystemRenderedOutput) bool {
	currentResolved := strings.TrimSpace(current.ResolvedPath)
	incomingResolved := strings.TrimSpace(incoming.ResolvedPath)
	if currentResolved != "" || incomingResolved != "" {
		return currentResolved == incomingResolved
	}
	return strings.TrimSpace(current.Path) == strings.TrimSpace(incoming.Path)
}

func mergeFilesystemReadOutputs(current, incoming filesystemRenderedOutput) (filesystemRenderedOutput, bool) {
	if strings.TrimSpace(current.Method) != "read_range" || strings.TrimSpace(incoming.Method) != "read_range" {
		return incoming, false
	}
	if !sameFilesystemReadTarget(current, incoming) {
		return incoming, false
	}

	merged := incoming
	merged.Lines = mergeFilesystemRenderedLines(current.Lines, incoming.Lines)
	merged.StartLine = minInt(current.StartLine, incoming.StartLine)
	merged.EndLine = maxInt(current.EndLine, incoming.EndLine)
	merged.LineCount = len(merged.Lines)
	merged.RequestedCount = maxInt(current.RequestedCount, incoming.RequestedCount)
	merged.Truncated = current.Truncated || incoming.Truncated
	merged.Stale = current.Stale || incoming.Stale
	if strings.TrimSpace(merged.ResolvedPath) == "" {
		merged.ResolvedPath = current.ResolvedPath
	}
	if strings.TrimSpace(merged.Path) == "" {
		merged.Path = current.Path
	}
	if strings.TrimSpace(merged.ProjectRoot) == "" {
		merged.ProjectRoot = current.ProjectRoot
	}
	if len(merged.Meta) == 0 && len(current.Meta) > 0 {
		merged.Meta = CloneMap(current.Meta)
	}
	return merged, true
}

func intValue(v any) int {
	n, _ := numberToInt(v)
	return n
}

func boolValue(v any) bool {
	b, _ := v.(bool)
	return b
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func filesystemRenderDisplay(snapshot map[string]any) string {
	method, _ := snapshot["method"].(string)
	path, _ := snapshot["path"].(string)
	var b strings.Builder
	switch strings.TrimSpace(method) {
	case "list":
		b.WriteString("path: ")
		b.WriteString(strings.TrimSpace(path))
		b.WriteString("\n")
		b.WriteString("content:\n```\n")
		b.WriteString(strings.TrimRight(filesystemListContent(stringSliceFromAny(snapshot["entries"])), "\n"))
		b.WriteString("\n```")
	case "read_range":
		b.WriteString("path: ")
		b.WriteString(strings.TrimSpace(path))
		b.WriteString("\n")
		if stale, _ := snapshot["stale"].(bool); stale && len(lineSliceFromAny(snapshot["lines"])) == 0 {
			b.WriteString("content: (stale)")
			return b.String()
		}
		b.WriteString("content:\n```\n")
		b.WriteString(strings.TrimRight(filesystemReadContent(lineSliceFromAny(snapshot["lines"])), "\n"))
		b.WriteString("\n```")
	case "search":
		b.WriteString("path: ")
		b.WriteString(strings.TrimSpace(path))
		b.WriteString("\n")
		b.WriteString("content:\n```\n")
		b.WriteString(strings.TrimRight(strings.Join(stringSliceFromAny(snapshot["files"]), "\n"), "\n"))
		if len(stringSliceFromAny(snapshot["files"])) == 0 {
			b.WriteString("(no matches)")
		}
		b.WriteString("\n```")
	default:
		return ""
	}
	return b.String()
}

func filesystemPruneEmptyMeta(in map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range in {
		switch v := value.(type) {
		case nil:
			continue
		case string:
			if strings.TrimSpace(v) == "" {
				continue
			}
		}
		out[key] = value
	}
	return out
}

func updateFilesystemListSnapshot(resolvedPath string, base map[string]any) (map[string]any, error) {
	entries, err := os.ReadDir(resolvedPath)
	if err != nil {
		return nil, err
	}
	items := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		items = append(items, name)
	}
	sort.Strings(items)
	next := CloneMap(base)
	next["entries"] = items
	return next, nil
}

func updateFilesystemReadSnapshot(resolvedPath string, input, base, prev map[string]any) (map[string]any, error) {
	start, ok := numberToInt(input["start_line"])
	if !ok || start <= 0 {
		return nil, fmt.Errorf("filesystem.read_range.start_line must be a positive integer starting from 1")
	}
	lineCount, ok := numberToInt(input["line_count"])
	if !ok || lineCount <= 0 {
		return nil, fmt.Errorf("filesystem.read_range.line_count must be a positive integer")
	}

	info, err := os.Stat(resolvedPath)
	if err != nil {
		return nil, err
	}
	meta := map[string]any{"size": info.Size(), "mtime_unix_milli": info.ModTime().UnixMilli()}
	prevOutput, hasPrevOutput := decodeFilesystemRenderedOutput(prev)
	if !hasPrevOutput {
		if seeded, ok := input[filesystemSeedRenderOutputInputKey].(map[string]any); ok {
			prevOutput, hasPrevOutput = decodeFilesystemRenderedOutput(seeded)
		}
	}
	requestedEnd := start + lineCount - 1
	end := requestedEnd
	truncated := false
	if lineCount > filesystemReadRangeMaxLines {
		lineCount = filesystemReadRangeMaxLines
		end = start + filesystemReadRangeMaxLines - 1
		truncated = true
	}

	maxLineNeeded := end
	var validatedPrev filesystemRenderedOutput
	hasValidatedPrev := false
	if hasPrevOutput && strings.TrimSpace(prevOutput.Method) == "read_range" && sameFilesystemReadTarget(prevOutput, filesystemRenderedOutput{
		Method:       "read_range",
		Path:         stringValue(base["path"]),
		ResolvedPath: resolvedPath,
	}) {
		validatedPrev = prevOutput
		validatedPrev.Lines = validatedPrev.Lines[:0]
		for _, line := range prevOutput.Lines {
			if line.Line > maxLineNeeded {
				maxLineNeeded = line.Line
			}
		}
	}

	f, err := os.Open(resolvedPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	currentByLine := map[int]string{}
	lineNo := 1
	for scanner.Scan() {
		if lineNo > maxLineNeeded {
			break
		}
		currentByLine[lineNo] = scanner.Text()
		lineNo++
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if hasPrevOutput && strings.TrimSpace(prevOutput.Method) == "read_range" && sameFilesystemReadTarget(prevOutput, filesystemRenderedOutput{
		Method:       "read_range",
		Path:         stringValue(base["path"]),
		ResolvedPath: resolvedPath,
	}) {
		for _, line := range prevOutput.Lines {
			currentText, ok := currentByLine[line.Line]
			if ok && filesystemLineHash(currentText) == line.Hash {
				validatedPrev.Lines = append(validatedPrev.Lines, line)
			}
		}
		validatedPrev.Stale = len(validatedPrev.Lines) != len(prevOutput.Lines)
		validatedPrev.Meta = CloneMap(meta)
		hasValidatedPrev = true
	}

	lines := make([]filesystemRenderedLine, 0, lineCount)
	for currentLine := start; currentLine <= end; currentLine++ {
		text, ok := currentByLine[currentLine]
		if !ok {
			break
		}
		lines = append(lines, filesystemRenderedLine{
			Line: currentLine,
			Text: text,
			Hash: filesystemLineHash(text),
		})
	}

	nextOutput := filesystemRenderedOutput{
		Method:         stringValue(base["method"]),
		Path:           stringValue(base["path"]),
		ResolvedPath:   resolvedPath,
		ProjectRoot:    stringValue(base["project_root"]),
		Stale:          false,
		StartLine:      start,
		EndLine:        end,
		LineCount:      len(lines),
		RequestedCount: requestedEnd - start + 1,
		Truncated:      truncated,
		Lines:          lines,
		Meta:           CloneMap(meta),
	}
	if hasValidatedPrev {
		if merged, ok := mergeFilesystemReadOutputs(validatedPrev, nextOutput); ok {
			nextOutput = merged
		}
	}

	next := encodeFilesystemRenderedOutput(nextOutput)
	if next == nil {
		return nil, fmt.Errorf("failed to encode filesystem read snapshot")
	}
	next["input"] = CloneMap(input)
	return next, nil
}

func updateFilesystemSearchSnapshot(resolvedPath string, input, base map[string]any) (map[string]any, error) {
	info, err := os.Stat(resolvedPath)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("filesystem.search.path must be a directory")
	}

	filenameRegex, _ := input["filename_regex"].(string)
	filenameRegex = strings.TrimSpace(filenameRegex)
	contentNeedle, _ := input["content"].(string)
	contentNeedle = strings.TrimSpace(contentNeedle)
	projectRoot, _ := base["project_root"].(string)
	if filenameRegex == "" && contentNeedle == "" {
		return nil, fmt.Errorf("filesystem.search requires filename_regex and/or content")
	}

	maxResults := filesystemSearchDefaultMaxResults
	if raw, ok := input["max_results"]; ok {
		parsed, ok := numberToInt(raw)
		if !ok || parsed <= 0 {
			return nil, fmt.Errorf("filesystem.search.max_results must be a positive integer")
		}
		maxResults = parsed
	}

	var compiled *regexp.Regexp
	if filenameRegex != "" {
		compiled, err = regexp.Compile(filenameRegex)
		if err != nil {
			return nil, fmt.Errorf("filesystem.search.filename_regex is invalid: %v", err)
		}
	}

	matches := make([]string, 0, maxResults)
	skippedLargeFiles := 0
	walkErr := filepath.Walk(resolvedPath, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if compiled != nil && !compiled.MatchString(info.Name()) {
			return nil
		}
		if contentNeedle != "" {
			if info.Size() > filesystemSearchMaxFileSizeBytes {
				skippedLargeFiles++
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(data), contentNeedle) {
				return nil
			}
		}
		display := path
		if strings.TrimSpace(projectRoot) != "" {
			if rel, relErr := filepath.Rel(projectRoot, path); relErr == nil {
				display = rel
			}
		}
		matches = append(matches, filepath.ToSlash(display))
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	sort.Strings(matches)
	totalMatches := len(matches)
	truncated := false
	if len(matches) > maxResults {
		matches = matches[:maxResults]
		truncated = true
	}

	next := CloneMap(base)
	next["filename_regex"] = filenameRegex
	next["content"] = contentNeedle
	next["max_results"] = maxResults
	next["files"] = matches
	next["total_matches"] = totalMatches
	next["returned_count"] = len(matches)
	next["truncated"] = truncated
	next["skipped_large_files"] = skippedLargeFiles
	linked := make([]string, 0, len(matches))
	for _, match := range matches {
		linked = append(linked, filesystemRenderKey("read_range", filepath.FromSlash(match)))
	}
	next["linked_render_keys"] = linked
	return next, nil
}

func filesystemRenderKey(method, resolvedPath string) string {
	switch method {
	case "read_range":
		return "file:" + filepath.Clean(resolvedPath)
	case "list":
		return "dir:" + filepath.Clean(resolvedPath)
	default:
		return method + ":" + filepath.Clean(resolvedPath)
	}
}

func summarizeFilesystemSnapshot(snapshot map[string]any) string {
	method, _ := snapshot["method"].(string)
	path, _ := snapshot["path"].(string)
	switch method {
	case "list":
		return summarizeFilesystemList(path, stringSliceFromAny(snapshot["entries"]))
	case "read_range":
		lines := lineSliceFromAny(snapshot["lines"])
		truncated, _ := snapshot["truncated"].(bool)
		start, _ := numberToInt(snapshot["start_line"])
		requestedCount, _ := numberToInt(snapshot["requested_count"])
		end, _ := numberToInt(snapshot["end_line"])
		return summarizeFilesystemReadRange(path, lines, truncated, start, requestedCount, end)
	case "search":
		files := stringSliceFromAny(snapshot["files"])
		totalMatches, _ := numberToInt(snapshot["total_matches"])
		truncated, _ := snapshot["truncated"].(bool)
		skipped, _ := numberToInt(snapshot["skipped_large_files"])
		return summarizeFilesystemSearch(path, files, totalMatches, truncated, skipped)
	default:
		return fmt.Sprintf("filesystem %s %s", method, path)
	}
}

func summarizeFilesystemList(path string, entries []string) string {
	shown := entries
	count := len(entries)
	if count > filesystemListMaxEntries {
		shown = shown[:filesystemListMaxEntries]
	}
	summary := fmt.Sprintf("filesystem.list %q", strings.TrimSpace(path))
	if len(entries) > 0 {
		summary += fmt.Sprintf(" -> %d entries", len(entries))
	}
	if len(shown) > 0 {
		summary += ": \"" + strings.Join(shown, "\", \"") + "\""
	}
	if count > len(shown) {
		summary += fmt.Sprintf(", ... (%d more)", count-len(shown))
	}
	return summary
}

func summarizeFilesystemReadRange(path string, lines []map[string]any, truncated bool, requestedStart, requestedCount, actualEnd int) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("filesystem.read_range %s", strings.TrimSpace(path)))
	requestedEnd := requestedStart + requestedCount - 1
	if truncated {
		b.WriteString(fmt.Sprintf("\n[truncated] requested lines %d-%d exceeded %d lines; returned %d-%d", requestedStart, requestedEnd, filesystemReadRangeMaxLines, requestedStart, actualEnd))
	}
	for _, line := range lines {
		lineNo, _ := numberToInt(line["line"])
		text, _ := line["text"].(string)
		b.WriteString(fmt.Sprintf("\n%d|%s", lineNo, text))
	}
	return b.String()
}

func filesystemLineHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", sum[:8])
}

func summarizeFilesystemSearch(path string, files []string, totalMatches int, truncated bool, skippedLargeFiles int) string {
	summary := fmt.Sprintf("filesystem.search %s -> %d matches", strings.TrimSpace(path), totalMatches)
	if truncated {
		summary += fmt.Sprintf(" (truncated to %d)", len(files))
	}
	if skippedLargeFiles > 0 {
		summary += fmt.Sprintf("; skipped %d large files", skippedLargeFiles)
	}
	if len(files) > 0 {
		summary += ": " + strings.Join(files, ", ")
	}
	return summary
}

func resolveFilesystemPath(projectRoot, requestedPath string) (resolved string, normalizedRoot string, err error) {
	requestedPath = strings.TrimSpace(requestedPath)
	if requestedPath == "" {
		return "", "", fmt.Errorf("filesystem.input.path is required")
	}
	if strings.TrimSpace(projectRoot) == "" {
		projectRoot, err = os.Getwd()
		if err != nil {
			return "", "", err
		}
	}
	normalizedRoot, err = filepath.Abs(projectRoot)
	if err != nil {
		return "", "", err
	}
	normalizedRoot = filepath.Clean(normalizedRoot)

	if filepath.IsAbs(requestedPath) {
		resolved = filepath.Clean(requestedPath)
	} else {
		resolved = filepath.Join(normalizedRoot, requestedPath)
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return "", "", err
		}
		resolved = filepath.Clean(resolved)
	}
	if !pathWithinRoot(normalizedRoot, resolved) {
		return "", normalizedRoot, fmt.Errorf("filesystem: path %q escapes project root %q", requestedPath, normalizedRoot)
	}
	return resolved, normalizedRoot, nil
}

func pathWithinRoot(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if root == target {
		return true
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
