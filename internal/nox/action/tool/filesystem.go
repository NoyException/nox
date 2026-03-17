package tool

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nox/internal/nox/action"
)

const filesystemRootInputKey = "__project_root"
const filesystemSeedRenderOutputInputKey = "__seed_render_output"
const filesystemListMaxEntries = 30
const filesystemPinMaxLines = 500
const filesystemSearchMaxMatchedLines = 1000
const filesystemSearchMaxMatchesPerFile = 50
const filesystemSearchMaxDisplayChars = 240
const filesystemSearchMaxFileSizeBytes int64 = 1 << 20

const filesystemPinMethod = "pin"

type Filesystem struct{}

func isFilesystemPinMethod(method string) bool {
	method = strings.TrimSpace(strings.ToLower(method))
	return method == filesystemPinMethod
}

var errFilesystemSearchTruncated = errors.New("filesystem search truncated")

var filesystemIgnoredSearchDirs = map[string]struct{}{
	".git":         {},
	".hg":          {},
	".svn":         {},
	"node_modules": {},
	"vendor":       {},
	"dist":         {},
	"build":        {},
	"target":       {},
	".next":        {},
	".cache":       {},
}

type filesystemRenderedLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
	Hash string `json:"hash,omitempty"`
}

type filesystemSearchMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type filesystemRenderedOutput struct {
	Method            string                   `json:"method"`
	Path              string                   `json:"path"`
	Paths             []string                 `json:"paths,omitempty"`
	ResolvedPath      string                   `json:"resolved_path"`
	ResolvedPaths     []string                 `json:"resolved_paths,omitempty"`
	ProjectRoot       string                   `json:"project_root"`
	Stale             bool                     `json:"stale"`
	StartLine         int                      `json:"start_line"`
	EndLine           int                      `json:"end_line"`
	LineCount         int                      `json:"line_count"`
	TotalLines        int                      `json:"total_lines"`
	RequestedCount    int                      `json:"requested_count"`
	Truncated         bool                     `json:"truncated"`
	Lines             []filesystemRenderedLine `json:"lines"`
	Entries           []string                 `json:"entries"`
	Matches           []filesystemSearchMatch  `json:"matches"`
	LimitedFiles      []string                 `json:"limited_files,omitempty"`
	Recurse           bool                     `json:"recurse"`
	FilenameRegex     string                   `json:"filename_regex,omitempty"`
	ContentTerms      []string                 `json:"content_terms,omitempty"`
	ContentRegexTerms []string                 `json:"content_regex_terms,omitempty"`
	Excludes          []string                 `json:"excludes,omitempty"`
	Meta              map[string]any           `json:"meta"`
	Content           string                   `json:"content"`
	Display           string                   `json:"display"`
}

func (Filesystem) Spec() Spec {
	return Spec{
		Name:        "filesystem",
		Description: "detached read-only filesystem capability",
		Operations: []OperationSpec{
			{
				Name:        "list",
				Description: "List a directory and persist the latest directory snapshot.",
				InputSchema: `{"method":"list","path":".","recurse":true,"filename_regex":".*\\.go$"}`,
			},
			{
				Name:        filesystemPinMethod,
				Description: "Read and persist a pinned file-line snapshot.",
				InputSchema: `{"method":"pin","path":"go.mod","start_line":1,"line_count":20}`,
			},
			{
				Name:        "search",
				Description: "Search files and persist the latest result snapshot.",
				InputSchema: `{"method":"search","path":".","recurse":true,"content":["needle","fallback"]}`,
			},
		},
		Methods: []OperationSpec{
			{
				Name:        "list",
				Description: "List a directory and persist the latest directory snapshot.",
				InputSchema: `{"method":"list","path":".","recurse":true,"filename_regex":".*\\.go$"}`,
			},
			{
				Name:        filesystemPinMethod,
				Description: "Read and persist a pinned file-line snapshot.",
				InputSchema: `{"method":"pin","path":"go.mod","start_line":1,"line_count":20}`,
			},
			{
				Name:        "search",
				Description: "Search files and persist the latest result snapshot.",
				InputSchema: `{"method":"search","path":".","recurse":true,"content":["needle","fallback"]}`,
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
	requestedPaths := filesystemPathInputs(input["path"])
	if method == "" || len(requestedPaths) == 0 {
		return "", fmt.Errorf("filesystem method/path are required")
	}
	if isFilesystemPinMethod(method) && len(requestedPaths) != 1 {
		return "", fmt.Errorf("filesystem.pin requires exactly one path")
	}
	resolvedPaths, _, err := resolveFilesystemPaths(projectRoot, requestedPaths)
	if err != nil {
		return "", err
	}
	return filesystemRenderKey(method, resolvedPaths), nil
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
	requestedPaths := filesystemPathInputs(input["path"])
	if method == "" || len(requestedPaths) == 0 {
		state.Status = StatusErrored
		state.Error = "filesystem.input.method and filesystem.input.path are required"
		state.Summary = state.Error
		return state, nil
	}
	if isFilesystemPinMethod(method) && len(requestedPaths) != 1 {
		state.Status = StatusErrored
		state.Error = "filesystem.pin requires exactly one path"
		state.Summary = state.Error
		return state, nil
	}

	projectRoot, _ := input[filesystemRootInputKey].(string)
	resolvedPaths, rootForOutput, err := resolveFilesystemPaths(projectRoot, requestedPaths)
	if err != nil {
		state.Status = StatusErrored
		state.Error = err.Error()
		state.Summary = err.Error()
		return state, nil
	}
	resolvedPath := resolvedPaths[0]
	pathValue := requestedPaths[0]

	state.RenderKey = filesystemRenderKey(method, resolvedPaths)
	base := map[string]any{
		"input":          CloneMap(input),
		"method":         method,
		"path":           pathValue,
		"paths":          append([]string(nil), requestedPaths...),
		"resolved_path":  resolvedPath,
		"resolved_paths": append([]string(nil), resolvedPaths...),
		"project_root":   rootForOutput,
		"stale":          false,
	}

	var next map[string]any
	switch method {
	case "list":
		next, err = updateFilesystemListSnapshot(resolvedPath, input, base)
	case filesystemPinMethod:
		next, err = updateFilesystemPinSnapshot(resolvedPath, input, base, state.Snapshot)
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
	if stale, _ := state.Snapshot["stale"].(bool); stale && !isFilesystemPinMethod(method) {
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
		"method":         method,
		"path":           snapshot["path"],
		"paths":          stringSliceFromAny(snapshot["paths"]),
		"resolved_path":  snapshot["resolved_path"],
		"resolved_paths": stringSliceFromAny(snapshot["resolved_paths"]),
		"stale":          snapshot["stale"],
	}
	switch method {
	case "list":
		meta["resource_type"] = "directory"
		meta["entry_count"] = len(stringSliceFromAny(snapshot["entries"]))
		meta["recurse"] = snapshot["recurse"]
		meta["filename_regex"] = snapshot["filename_regex"]
		meta["excludes"] = stringSliceFromAny(snapshot["excludes"])
	case filesystemPinMethod:
		meta["resource_type"] = "file"
		meta["file_type"] = "file"
		meta["start_line"] = snapshot["start_line"]
		meta["end_line"] = snapshot["end_line"]
		meta["line_count"] = snapshot["line_count"]
		meta["total_lines"] = snapshot["total_lines"]
		meta["requested_count"] = snapshot["requested_count"]
		meta["truncated"] = snapshot["truncated"]
		if rawMeta, ok := snapshot["meta"].(map[string]any); ok {
			meta["size"] = rawMeta["size"]
			meta["mtime_unix_milli"] = rawMeta["mtime_unix_milli"]
		}
	case "search":
		meta["resource_type"] = "search"
		meta["recurse"] = snapshot["recurse"]
		meta["content_terms"] = snapshot["content_terms"]
		meta["content_regex_terms"] = snapshot["content_regex_terms"]
		meta["excludes"] = stringSliceFromAny(snapshot["excludes"])
		meta["returned_count"] = len(searchMatchSliceFromAny(snapshot["matches"]))
		meta["limited_files"] = stringSliceFromAny(snapshot["limited_files"])
		meta["total_matches"] = snapshot["total_matches"]
		meta["truncated"] = snapshot["truncated"]
		meta["skipped_large_files"] = snapshot["skipped_large_files"]
	}
	return filesystemPruneEmptyMeta(meta)
}

func filesystemRenderContent(snapshot map[string]any) string {
	method, _ := snapshot["method"].(string)
	path, _ := snapshot["path"].(string)
	if stale, _ := snapshot["stale"].(bool); stale && !isFilesystemPinMethod(method) {
		return fmt.Sprintf("(stale placeholder for %s)", strings.TrimSpace(path))
	}
	switch method {
	case "list":
		return filesystemListContent(stringSliceFromAny(snapshot["entries"]))
	case filesystemPinMethod:
		return filesystemReadContent(lineSliceFromAny(snapshot["lines"]))
	case "search":
		return filesystemSearchContent(
			searchMatchSliceFromAny(snapshot["matches"]),
			stringSliceFromAny(snapshot["limited_files"]),
			boolValue(snapshot["truncated"]),
		)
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
			rendered = append(rendered, "⋮")
		}
		rendered = append(rendered, fmt.Sprintf("%d|%s", lineNo, text))
		prevLineNo = lineNo
	}
	return strings.Join(rendered, "\n")
}

func filesystemSearchContent(matches []filesystemSearchMatch, limitedFiles []string, truncated bool) string {
	if len(matches) == 0 {
		return "(no matches)"
	}
	lines := make([]string, 0, len(matches)+len(limitedFiles)+1)
	for _, match := range matches {
		lines = append(lines, fmt.Sprintf("%s:%d|%s", filepath.ToSlash(match.Path), match.Line, match.Text))
	}
	for _, path := range limitedFiles {
		lines = append(lines, fmt.Sprintf("... (%s reached the per-file match limit of %d)", filepath.ToSlash(path), filesystemSearchMaxMatchesPerFile))
	}
	if truncated {
		lines = append(lines, "... (more matches omitted)")
	}
	return strings.Join(lines, "\n")
}

func filesystemSearchDisplayText(text string, needles []string, regexes []*regexp.Regexp) string {
	runes := []rune(text)
	if len(runes) <= filesystemSearchMaxDisplayChars {
		return text
	}
	matchStart, matchEnd := filesystemSearchFirstMatchWindow(text, needles, regexes)
	if matchStart < 0 {
		if len(runes) <= filesystemSearchMaxDisplayChars {
			return text
		}
		return string(runes[:filesystemSearchMaxDisplayChars-3]) + "..."
	}
	leftContext := maxInt((filesystemSearchMaxDisplayChars-(matchEnd-matchStart))/2, 0)
	start := matchStart - leftContext
	if start < 0 {
		start = 0
	}
	end := start + filesystemSearchMaxDisplayChars
	if end > len(runes) {
		end = len(runes)
		start = maxInt(end-filesystemSearchMaxDisplayChars, 0)
	}
	clipped := string(runes[start:end])
	if start > 0 {
		clipped = "..." + clipped
	}
	if end < len(runes) {
		clipped += "..."
	}
	return clipped
}

func filesystemSearchFirstMatchWindow(text string, needles []string, regexes []*regexp.Regexp) (start int, end int) {
	bestStart := -1
	bestEnd := -1
	for _, needle := range needles {
		if strings.TrimSpace(needle) == "" {
			continue
		}
		idx := strings.Index(text, needle)
		if idx < 0 {
			continue
		}
		runeStart := utf8.RuneCountInString(text[:idx])
		runeEnd := runeStart + utf8.RuneCountInString(needle)
		if bestStart < 0 || runeStart < bestStart {
			bestStart = runeStart
			bestEnd = runeEnd
		}
	}
	for _, compiled := range regexes {
		if compiled == nil {
			continue
		}
		loc := compiled.FindStringIndex(text)
		if len(loc) != 2 || loc[0] < 0 || loc[1] < loc[0] {
			continue
		}
		runeStart := utf8.RuneCountInString(text[:loc[0]])
		runeEnd := runeStart + utf8.RuneCountInString(text[loc[0]:loc[1]])
		if bestStart < 0 || runeStart < bestStart {
			bestStart = runeStart
			bestEnd = runeEnd
		}
	}
	return bestStart, bestEnd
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
	if !isFilesystemPinMethod(incomingOutput.Method) {
		return CloneMap(incoming)
	}
	if !isFilesystemPinMethod(currentOutput.Method) {
		return CloneMap(incoming)
	}
	if !sameFilesystemReadTarget(currentOutput, incomingOutput) {
		return CloneMap(incoming)
	}

	merged, _ := mergeFilesystemPinOutputs(currentOutput, incomingOutput)
	snapshot := encodeFilesystemRenderedOutput(merged)
	snapshot["content"] = filesystemRenderContent(snapshot)
	snapshot["display"] = filesystemRenderDisplay(snapshot)
	snapshot["meta"] = filesystemRenderMeta(snapshot)
	return snapshot
}

func FilesystemPinMergeOutputs(current, incoming map[string]any) (map[string]any, bool) {
	currentOutput, ok := decodeFilesystemRenderedOutput(current)
	if !ok || !isFilesystemPinMethod(currentOutput.Method) {
		return nil, false
	}
	incomingOutput, ok := decodeFilesystemRenderedOutput(incoming)
	if !ok || !isFilesystemPinMethod(incomingOutput.Method) {
		return nil, false
	}
	if !sameFilesystemReadTarget(currentOutput, incomingOutput) {
		return nil, false
	}
	merged, ok := mergeFilesystemPinOutputs(currentOutput, incomingOutput)
	if !ok {
		return nil, false
	}
	snapshot := encodeFilesystemRenderedOutput(merged)
	if snapshot == nil {
		return nil, false
	}
	snapshot["content"] = filesystemRenderContent(snapshot)
	snapshot["display"] = filesystemRenderDisplay(snapshot)
	snapshot["meta"] = filesystemRenderMeta(snapshot)
	return snapshot, true
}

func FilesystemPinMarkOutputStale(output map[string]any) (map[string]any, bool) {
	renderedOutput, ok := decodeFilesystemRenderedOutput(output)
	if !ok || !isFilesystemPinMethod(renderedOutput.Method) {
		return nil, false
	}
	renderedOutput.Stale = true
	renderedOutput.Lines = nil
	renderedOutput.LineCount = 0
	snapshot := encodeFilesystemRenderedOutput(renderedOutput)
	if snapshot == nil {
		return nil, false
	}
	snapshot["content"] = filesystemRenderContent(snapshot)
	snapshot["display"] = filesystemRenderDisplay(snapshot)
	snapshot["meta"] = filesystemRenderMeta(snapshot)
	return snapshot, true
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

func mergeFilesystemPinOutputs(current, incoming filesystemRenderedOutput) (filesystemRenderedOutput, bool) {
	if !isFilesystemPinMethod(current.Method) || !isFilesystemPinMethod(incoming.Method) {
		return incoming, false
	}
	if !sameFilesystemReadTarget(current, incoming) {
		return incoming, false
	}

	merged := incoming
	merged.Method = filesystemPinMethod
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

func stringSliceInput(v any) []string {
	switch vv := v.(type) {
	case []string:
		out := make([]string, 0, len(vv))
		for _, item := range vv {
			item = strings.TrimSpace(item)
			if item != "" {
				out = append(out, item)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(vv))
		for _, item := range vv {
			if s, ok := item.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	case string:
		vv = strings.TrimSpace(vv)
		if vv == "" {
			return nil
		}
		return []string{vv}
	default:
		return nil
	}
}

func encodeFilesystemSearchMatches(matches []filesystemSearchMatch) []map[string]any {
	if len(matches) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(matches))
	for _, match := range matches {
		out = append(out, map[string]any{
			"path": match.Path,
			"line": match.Line,
			"text": match.Text,
		})
	}
	return out
}

func searchMatchSliceFromAny(v any) []filesystemSearchMatch {
	switch vv := v.(type) {
	case []filesystemSearchMatch:
		return append([]filesystemSearchMatch(nil), vv...)
	case []map[string]any:
		out := make([]filesystemSearchMatch, 0, len(vv))
		for _, item := range vv {
			line, _ := numberToInt(item["line"])
			text, _ := item["text"].(string)
			path, _ := item["path"].(string)
			if line <= 0 || strings.TrimSpace(path) == "" {
				continue
			}
			out = append(out, filesystemSearchMatch{Path: path, Line: line, Text: text})
		}
		return out
	case []any:
		out := make([]filesystemSearchMatch, 0, len(vv))
		for _, raw := range vv {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			line, _ := numberToInt(item["line"])
			text, _ := item["text"].(string)
			path, _ := item["path"].(string)
			if line <= 0 || strings.TrimSpace(path) == "" {
				continue
			}
			out = append(out, filesystemSearchMatch{Path: path, Line: line, Text: text})
		}
		return out
	default:
		return nil
	}
}

func stringContainsAny(text string, needles []string) bool {
	for _, needle := range needles {
		if needle != "" && strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func stringMatchesAnyRegex(text string, regexes []*regexp.Regexp) bool {
	for _, compiled := range regexes {
		if compiled != nil && compiled.MatchString(text) {
			return true
		}
	}
	return false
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
	var b strings.Builder
	b.WriteString("method: ")
	b.WriteString(strings.TrimSpace(method))
	b.WriteString("\n")
	switch strings.TrimSpace(method) {
	case "list":
		b.WriteString(filesystemRenderPathHeader(snapshot))
		b.WriteString("\n")
		b.WriteString("content:\n```\n")
		b.WriteString(strings.TrimRight(filesystemListContent(stringSliceFromAny(snapshot["entries"])), "\n"))
		b.WriteString("\n```")
	case filesystemPinMethod:
		b.WriteString(filesystemRenderPathHeader(snapshot))
		b.WriteString("\n")
		if totalLines, ok := numberToInt(snapshot["total_lines"]); ok && totalLines > 0 {
			b.WriteString(fmt.Sprintf("total_lines: %d\n", totalLines))
		}
		if stale, _ := snapshot["stale"].(bool); stale && len(lineSliceFromAny(snapshot["lines"])) == 0 {
			b.WriteString("content: (stale)")
			return b.String()
		}
		b.WriteString("content:\n```\n")
		b.WriteString(strings.TrimRight(filesystemReadContent(lineSliceFromAny(snapshot["lines"])), "\n"))
		b.WriteString("\n```")
	case "search":
		b.WriteString(filesystemRenderPathHeader(snapshot))
		b.WriteString("\n")
		if terms := stringSliceFromAny(snapshot["content_terms"]); len(terms) > 0 {
			b.WriteString("search_content: ")
			b.WriteString(strings.Join(terms, " | "))
			b.WriteString("\n")
		}
		if regexTerms := stringSliceFromAny(snapshot["content_regex_terms"]); len(regexTerms) > 0 {
			b.WriteString("search_content_regex: ")
			b.WriteString(strings.Join(regexTerms, " | "))
			b.WriteString("\n")
		}
		b.WriteString("content:\n```\n")
		b.WriteString(strings.TrimRight(filesystemSearchContent(
			searchMatchSliceFromAny(snapshot["matches"]),
			stringSliceFromAny(snapshot["limited_files"]),
			boolValue(snapshot["truncated"]),
		), "\n"))
		b.WriteString("\n```")
	default:
		return ""
	}
	return b.String()
}

// FilesystemPinPromptDisplay renders a pin result for prompts after
// filtering out lines that no longer match the current file content. If all
// stored lines are stale, it returns "(stale)".
func FilesystemPinPromptDisplay(output map[string]any) (string, bool) {
	renderedOutput, ok := decodeFilesystemRenderedOutput(output)
	if !ok || !isFilesystemPinMethod(renderedOutput.Method) {
		return "", false
	}
	filtered, err := filesystemPromptFilteredPin(renderedOutput)
	if err != nil {
		return "(stale)", true
	}
	if len(filtered.Lines) == 0 {
		return "(stale)", true
	}
	snapshot := encodeFilesystemRenderedOutput(filtered)
	if snapshot == nil {
		return "(stale)", true
	}
	return filesystemRenderDisplay(snapshot), true
}

func filesystemRenderPathHeader(snapshot map[string]any) string {
	paths := stringSliceFromAny(snapshot["paths"])
	if len(paths) <= 1 {
		path, _ := snapshot["path"].(string)
		return "path: " + strings.TrimSpace(path)
	}
	return "paths: " + strings.Join(paths, ", ")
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

func filesystemPromptFilteredPin(out filesystemRenderedOutput) (filesystemRenderedOutput, error) {
	resolvedPath := strings.TrimSpace(out.ResolvedPath)
	if resolvedPath == "" {
		return out, fmt.Errorf("missing resolved path")
	}
	originalCount := len(out.Lines)
	data, err := os.ReadFile(resolvedPath)
	if err != nil {
		return out, err
	}
	decoded, err := decodeTextFile(data)
	if err != nil {
		return out, err
	}
	fileLines, _ := splitPatchLines(decoded.Text)
	currentByLine := make(map[int]string, len(out.Lines))
	for _, line := range out.Lines {
		if line.Line <= 0 || line.Line > len(fileLines) {
			continue
		}
		currentByLine[line.Line] = fileLines[line.Line-1]
	}
	filteredLines := make([]filesystemRenderedLine, 0, len(out.Lines))
	for _, line := range out.Lines {
		currentText, ok := currentByLine[line.Line]
		if !ok {
			continue
		}
		if line.Hash != "" {
			if filesystemLineHash(currentText) != line.Hash {
				continue
			}
		} else if currentText != line.Text {
			continue
		}
		filteredLines = append(filteredLines, line)
	}
	out.Lines = filteredLines
	out.LineCount = len(filteredLines)
	out.Stale = len(filteredLines) != originalCount
	info, err := os.Stat(resolvedPath)
	if err == nil {
		out.TotalLines = len(fileLines)
		out.Meta = CloneMap(out.Meta)
		if out.Meta == nil {
			out.Meta = map[string]any{}
		}
		out.Meta["size"] = info.Size()
		out.Meta["mtime_unix_milli"] = info.ModTime().UnixMilli()
	}
	return out, nil
}

func FilesystemPinSnapshotUpsert(current map[string]any, path, resolvedPath string, startLine, lineCount int) (map[string]any, bool, error) {
	if startLine <= 0 || lineCount <= 0 {
		return nil, false, fmt.Errorf("filesystem.pin requires positive start_line and line_count")
	}
	currentOutput, _ := decodeFilesystemRenderedOutput(current)
	if !isFilesystemPinMethod(currentOutput.Method) {
		currentOutput = filesystemRenderedOutput{}
	}
	fileLines, info, err := filesystemPinReadFileLines(resolvedPath)
	if err != nil {
		return nil, false, err
	}
	lineMap := filesystemPinValidatedLineMap(currentOutput, fileLines, false)
	endLine := startLine + lineCount - 1
	for lineNo := startLine; lineNo <= endLine; lineNo++ {
		if lineNo <= 0 || lineNo > len(fileLines) {
			continue
		}
		lineMap[lineNo] = filesystemRenderedLine{
			Line: lineNo,
			Text: fileLines[lineNo-1],
			Hash: "",
		}
	}
	return filesystemPinSnapshotOutput(path, resolvedPath, fileLines, info, lineMap)
}

func FilesystemPinSnapshotRefresh(current map[string]any) (map[string]any, bool, error) {
	currentOutput, ok := decodeFilesystemRenderedOutput(current)
	if !ok || !isFilesystemPinMethod(currentOutput.Method) {
		return nil, false, nil
	}
	fileLines, info, err := filesystemPinReadFileLines(strings.TrimSpace(currentOutput.ResolvedPath))
	if err != nil {
		return nil, false, err
	}
	lineMap := filesystemPinValidatedLineMap(currentOutput, fileLines, true)
	return filesystemPinSnapshotOutput(currentOutput.Path, currentOutput.ResolvedPath, fileLines, info, lineMap)
}

func filesystemPinReadFileLines(resolvedPath string) ([]string, os.FileInfo, error) {
	info, err := os.Stat(resolvedPath)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(resolvedPath)
	if err != nil {
		return nil, nil, err
	}
	decoded, err := decodeTextFile(data)
	if err != nil {
		return nil, nil, err
	}
	fileLines, _ := splitPatchLines(decoded.Text)
	return fileLines, info, nil
}

func filesystemPinValidatedLineMap(current filesystemRenderedOutput, fileLines []string, fillEmptyHashes bool) map[int]filesystemRenderedLine {
	lineMap := make(map[int]filesystemRenderedLine, len(current.Lines))
	for _, line := range current.Lines {
		if line.Line <= 0 || line.Line > len(fileLines) {
			continue
		}
		currentText := fileLines[line.Line-1]
		if line.Hash != "" {
			if filesystemLineHash(currentText) != line.Hash {
				continue
			}
			line.Text = currentText
			lineMap[line.Line] = line
			continue
		}
		line.Text = currentText
		if fillEmptyHashes {
			line.Hash = filesystemLineHash(currentText)
		}
		lineMap[line.Line] = line
	}
	return lineMap
}

func filesystemPinSnapshotOutput(path, resolvedPath string, fileLines []string, info os.FileInfo, lineMap map[int]filesystemRenderedLine) (map[string]any, bool, error) {
	if len(lineMap) == 0 {
		return nil, false, nil
	}
	lineNos := make([]int, 0, len(lineMap))
	for lineNo := range lineMap {
		lineNos = append(lineNos, lineNo)
	}
	sort.Ints(lineNos)
	lines := make([]filesystemRenderedLine, 0, len(lineNos))
	for _, lineNo := range lineNos {
		lines = append(lines, lineMap[lineNo])
	}
	meta := map[string]any{}
	if info != nil {
		meta["size"] = info.Size()
		meta["mtime_unix_milli"] = info.ModTime().UnixMilli()
	}
	output := filesystemRenderedOutput{
		Method:         filesystemPinMethod,
		Path:           strings.TrimSpace(path),
		ResolvedPath:   strings.TrimSpace(resolvedPath),
		StartLine:      lineNos[0],
		EndLine:        lineNos[len(lineNos)-1],
		LineCount:      len(lines),
		TotalLines:     len(fileLines),
		RequestedCount: len(lines),
		Lines:          lines,
		Meta:           meta,
	}
	snapshot := encodeFilesystemRenderedOutput(output)
	if snapshot == nil {
		return nil, false, fmt.Errorf("failed to encode filesystem pin snapshot")
	}
	snapshot["content"] = filesystemRenderContent(snapshot)
	snapshot["display"] = filesystemRenderDisplay(snapshot)
	snapshot["meta"] = filesystemRenderMeta(snapshot)
	return snapshot, true, nil
}

func updateFilesystemListSnapshot(resolvedPath string, input, base map[string]any) (map[string]any, error) {
	recurse := boolValue(input["recurse"])
	filenameRegex, _ := input["filename_regex"].(string)
	filenameRegex = strings.TrimSpace(filenameRegex)
	var compiled *regexp.Regexp
	var err error
	if filenameRegex != "" {
		compiled, err = regexp.Compile(filenameRegex)
		if err != nil {
			return nil, fmt.Errorf("filesystem.list.filename_regex is invalid: %v", err)
		}
	}
	projectRoot, _ := base["project_root"].(string)
	excludes := filesystemNormalizeExcludePaths(stringSliceInput(input["exclude"]))
	resolvedPaths := stringSliceFromAny(base["resolved_paths"])
	if len(resolvedPaths) == 0 && strings.TrimSpace(resolvedPath) != "" {
		resolvedPaths = []string{resolvedPath}
	}
	items := make([]string, 0)
	for _, root := range resolvedPaths {
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			if recurse {
				err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
					if err != nil || info == nil {
						return nil
					}
					if path == root {
						return nil
					}
					if filesystemPathExcluded(path, projectRoot, excludes) {
						if info.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if compiled != nil && !compiled.MatchString(info.Name()) {
						return nil
					}
					entry := filesystemListEntryPath(path, root, projectRoot, len(resolvedPaths) > 1)
					if info.IsDir() {
						entry += "/"
					}
					items = append(items, entry)
					return nil
				})
				if err != nil {
					return nil, err
				}
				continue
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				entryPath := filepath.Join(root, entry.Name())
				if filesystemPathExcluded(entryPath, projectRoot, excludes) {
					continue
				}
				if compiled != nil && !compiled.MatchString(entry.Name()) {
					continue
				}
				name := filesystemListEntryPath(entryPath, root, projectRoot, len(resolvedPaths) > 1)
				if entry.IsDir() {
					name += "/"
				}
				items = append(items, filepath.ToSlash(name))
			}
			continue
		}
		if filesystemPathExcluded(root, projectRoot, excludes) {
			continue
		}
		if compiled != nil && !compiled.MatchString(info.Name()) {
			continue
		}
		items = append(items, filesystemListEntryPath(root, root, projectRoot, true))
	}
	sort.Strings(items)
	next := CloneMap(base)
	next["entries"] = items
	next["recurse"] = recurse
	next["filename_regex"] = filenameRegex
	next["excludes"] = append([]string(nil), excludes...)
	return next, nil
}

func filesystemListEntryPath(path, root, projectRoot string, forceProjectRelative bool) string {
	if forceProjectRelative && strings.TrimSpace(projectRoot) != "" {
		if rel, err := filepath.Rel(projectRoot, path); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	if rel, err := filepath.Rel(root, path); err == nil && strings.TrimSpace(rel) != "" && rel != "." {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(filepath.Base(path))
}

func updateFilesystemPinSnapshot(resolvedPath string, input, base, prev map[string]any) (map[string]any, error) {
	start, ok := numberToInt(input["start_line"])
	if !ok || start <= 0 {
		return nil, fmt.Errorf("filesystem.pin.start_line must be a positive integer starting from 1")
	}
	lineCount, ok := numberToInt(input["line_count"])
	if !ok || lineCount <= 0 {
		return nil, fmt.Errorf("filesystem.pin.line_count must be a positive integer")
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
	if lineCount > filesystemPinMaxLines {
		lineCount = filesystemPinMaxLines
		end = start + filesystemPinMaxLines - 1
		truncated = true
	}

	maxLineNeeded := end
	var validatedPrev filesystemRenderedOutput
	hasValidatedPrev := false
	if hasPrevOutput && isFilesystemPinMethod(prevOutput.Method) && sameFilesystemReadTarget(prevOutput, filesystemRenderedOutput{
		Method:       filesystemPinMethod,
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

	data, err := os.ReadFile(resolvedPath)
	if err != nil {
		return nil, err
	}
	decoded, err := decodeTextFile(data)
	if err != nil {
		return nil, err
	}
	fileLines, _ := splitPatchLines(decoded.Text)
	currentByLine := map[int]string{}
	for idx, text := range fileLines {
		lineNo := idx + 1
		if lineNo <= maxLineNeeded {
			currentByLine[lineNo] = text
		}
	}
	totalLines := len(fileLines)

	if hasPrevOutput && isFilesystemPinMethod(prevOutput.Method) && sameFilesystemReadTarget(prevOutput, filesystemRenderedOutput{
		Method:       filesystemPinMethod,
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
		Method:         filesystemPinMethod,
		Path:           stringValue(base["path"]),
		ResolvedPath:   resolvedPath,
		ProjectRoot:    stringValue(base["project_root"]),
		Stale:          false,
		StartLine:      start,
		EndLine:        end,
		LineCount:      len(lines),
		TotalLines:     totalLines,
		RequestedCount: requestedEnd - start + 1,
		Truncated:      truncated,
		Lines:          lines,
		Meta:           CloneMap(meta),
	}
	if hasValidatedPrev {
		if merged, ok := mergeFilesystemPinOutputs(validatedPrev, nextOutput); ok {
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
	projectRoot, _ := base["project_root"].(string)
	contentTerms := stringSliceInput(input["content"])
	contentRegexTerms := stringSliceInput(input["content_regex"])
	if len(contentTerms) == 0 && len(contentRegexTerms) == 0 {
		return nil, fmt.Errorf("filesystem.search requires at least one content or content_regex field")
	}
	compiledRegexes := make([]*regexp.Regexp, 0, len(contentRegexTerms))
	for _, pattern := range contentRegexTerms {
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("filesystem.search.content_regex is invalid: %v", err)
		}
		compiledRegexes = append(compiledRegexes, compiled)
	}
	excludes := filesystemNormalizeExcludePaths(stringSliceInput(input["exclude"]))
	recurse := filesystemSearchShouldRecurse(info, input)
	resolvedPaths := stringSliceFromAny(base["resolved_paths"])
	if len(resolvedPaths) == 0 && strings.TrimSpace(resolvedPath) != "" {
		resolvedPaths = []string{resolvedPath}
	}
	matches := make([]filesystemSearchMatch, 0, minInt(filesystemSearchMaxMatchedLines, 32))
	limitedFiles := make([]string, 0, 4)
	limitedSet := map[string]struct{}{}
	skippedLargeFiles := 0
	truncated := false
	appendFileMatches := func(path string, info os.FileInfo) error {
		if filesystemPathExcluded(path, projectRoot, excludes) {
			return nil
		}
		if path != resolvedPath && filesystemSearchShouldSkipFile(path) {
			return nil
		}
		if info.Size() > filesystemSearchMaxFileSizeBytes {
			skippedLargeFiles++
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		decoded, err := decodeTextFile(data)
		if err != nil {
			return nil
		}
		fileLines, _ := splitPatchLines(decoded.Text)
		fileMatchCount := 0
		for idx, text := range fileLines {
			lineNo := idx + 1
			if stringContainsAny(text, contentTerms) || stringMatchesAnyRegex(text, compiledRegexes) {
				if fileMatchCount >= filesystemSearchMaxMatchesPerFile {
					display := path
					if strings.TrimSpace(projectRoot) != "" {
						if rel, relErr := filepath.Rel(projectRoot, path); relErr == nil {
							display = rel
						}
					}
					display = filepath.ToSlash(display)
					if _, ok := limitedSet[display]; !ok {
						limitedSet[display] = struct{}{}
						limitedFiles = append(limitedFiles, display)
					}
					break
				}
				display := path
				if strings.TrimSpace(projectRoot) != "" {
					if rel, relErr := filepath.Rel(projectRoot, path); relErr == nil {
						display = rel
					}
				}
				matches = append(matches, filesystemSearchMatch{
					Path: filepath.ToSlash(display),
					Line: lineNo,
					Text: filesystemSearchDisplayText(text, contentTerms, compiledRegexes),
				})
				fileMatchCount++
				if len(matches) >= filesystemSearchMaxMatchedLines {
					truncated = true
					return errFilesystemSearchTruncated
				}
			}
		}
		return nil
	}
	for _, root := range resolvedPaths {
		rootInfo, statErr := os.Stat(root)
		if statErr != nil {
			return nil, statErr
		}
		switch {
		case rootInfo.IsDir() && recurse:
			err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
				if err != nil || info == nil {
					return nil
				}
				if info.IsDir() {
					if path != root && filesystemPathExcluded(path, projectRoot, excludes) {
						return filepath.SkipDir
					}
					if path != root && filesystemSearchShouldSkipDir(path) {
						return filepath.SkipDir
					}
					return nil
				}
				if appendErr := appendFileMatches(path, info); appendErr != nil {
					return appendErr
				}
				return nil
			})
			if err != nil && err != errFilesystemSearchTruncated {
				return nil, err
			}
		case rootInfo.IsDir():
			entries, err := os.ReadDir(root)
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				entryPath := filepath.Join(root, entry.Name())
				if entry.IsDir() || filesystemSearchShouldSkipFile(entryPath) || filesystemPathExcluded(entryPath, projectRoot, excludes) {
					continue
				}
				entryInfo, infoErr := entry.Info()
				if infoErr != nil {
					continue
				}
				if appendErr := appendFileMatches(entryPath, entryInfo); appendErr != nil {
					if appendErr == errFilesystemSearchTruncated {
						break
					}
					return nil, appendErr
				}
			}
		default:
			if err := appendFileMatches(root, rootInfo); err != nil && err != errFilesystemSearchTruncated {
				return nil, err
			}
		}
		if truncated {
			break
		}
	}

	next := CloneMap(base)
	next["recurse"] = recurse
	next["content_terms"] = append([]string(nil), contentTerms...)
	next["content_regex_terms"] = append([]string(nil), contentRegexTerms...)
	next["excludes"] = append([]string(nil), excludes...)
	next["matches"] = encodeFilesystemSearchMatches(matches)
	next["limited_files"] = append([]string(nil), limitedFiles...)
	next["total_matches"] = len(matches)
	next["truncated"] = truncated
	next["skipped_large_files"] = skippedLargeFiles
	return next, nil
}

func filesystemSearchShouldRecurse(info os.FileInfo, input map[string]any) bool {
	if info == nil || !info.IsDir() {
		return false
	}
	if raw, ok := input["recurse"]; ok {
		return boolValue(raw)
	}
	return true
}

func filesystemNormalizeExcludePaths(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, raw := range values {
		normalized := filepath.ToSlash(filepath.Clean(strings.TrimSpace(raw)))
		normalized = strings.TrimPrefix(normalized, "./")
		if normalized == "." || normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	sort.Strings(out)
	return out
}

func filesystemPathExcluded(path, projectRoot string, excludes []string) bool {
	if len(excludes) == 0 {
		return false
	}
	normalized := filepath.ToSlash(filepath.Clean(path))
	if strings.TrimSpace(projectRoot) != "" {
		if rel, err := filepath.Rel(projectRoot, path); err == nil {
			normalized = filepath.ToSlash(filepath.Clean(rel))
		}
	}
	normalized = strings.TrimPrefix(normalized, "./")
	for _, exclude := range excludes {
		if normalized == exclude || strings.HasPrefix(normalized, exclude+"/") {
			return true
		}
	}
	return false
}

func filesystemSearchShouldSkipDir(path string) bool {
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	_, ignored := filesystemIgnoredSearchDirs[name]
	return ignored
}

func filesystemSearchShouldSkipFile(path string) bool {
	name := filepath.Base(path)
	return strings.HasPrefix(name, ".")
}

func filesystemIsLikelyBinary(file *os.File) bool {
	const sniffBytes = 8192
	buf := make([]byte, sniffBytes)
	n, err := file.Read(buf)
	if n == 0 {
		return false
	}
	if err != nil && !errors.Is(err, os.ErrClosed) {
		// Continue with the bytes that were read.
	}
	sample := buf[:n]
	if bytesContainsZero(sample) {
		return true
	}
	badControl := 0
	for _, b := range sample {
		if b == '\n' || b == '\r' || b == '\t' {
			continue
		}
		if b < 0x20 || b == 0x7f {
			badControl++
		}
	}
	if len(sample) == 0 {
		return false
	}
	if utf8.Valid(sample) {
		return false
	}
	return badControl*10 > len(sample)
}

func bytesContainsZero(buf []byte) bool {
	for _, b := range buf {
		if b == 0 {
			return true
		}
	}
	return false
}

func filesystemRenderKey(method string, resolvedPaths []string) string {
	cleaned := make([]string, 0, len(resolvedPaths))
	for _, path := range resolvedPaths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		cleaned = append(cleaned, filepath.Clean(path))
	}
	if len(cleaned) == 1 {
		switch method {
		case filesystemPinMethod:
			return "file:" + cleaned[0]
		case "list":
			return "dir:" + cleaned[0]
		default:
			return method + ":" + cleaned[0]
		}
	}
	return method + ":" + strings.Join(cleaned, "|")
}

func summarizeFilesystemSnapshot(snapshot map[string]any) string {
	method, _ := snapshot["method"].(string)
	pathLabel := filesystemSummaryPathLabel(snapshot)
	switch method {
	case "list":
		return summarizeFilesystemList(pathLabel, stringSliceFromAny(snapshot["entries"]))
	case filesystemPinMethod:
		lines := lineSliceFromAny(snapshot["lines"])
		truncated, _ := snapshot["truncated"].(bool)
		start, _ := numberToInt(snapshot["start_line"])
		requestedCount, _ := numberToInt(snapshot["requested_count"])
		end, _ := numberToInt(snapshot["end_line"])
		return summarizeFilesystemPin(pathLabel, lines, truncated, start, requestedCount, end)
	case "search":
		matches := searchMatchSliceFromAny(snapshot["matches"])
		totalMatches, _ := numberToInt(snapshot["total_matches"])
		truncated := boolValue(snapshot["truncated"])
		skipped, _ := numberToInt(snapshot["skipped_large_files"])
		return summarizeFilesystemSearch(pathLabel, matches, totalMatches, truncated, skipped)
	default:
		return fmt.Sprintf("filesystem %s %s", method, pathLabel)
	}
}

func filesystemSummaryPathLabel(snapshot map[string]any) string {
	paths := stringSliceFromAny(snapshot["paths"])
	if len(paths) > 1 {
		return strings.Join(paths, ",")
	}
	path, _ := snapshot["path"].(string)
	return path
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

func summarizeFilesystemPin(path string, lines []map[string]any, truncated bool, requestedStart, requestedCount, actualEnd int) string {
	actualStart := requestedStart
	actualRangeEnd := actualEnd
	if len(lines) > 0 {
		if lineNo, _ := numberToInt(lines[0]["line"]); lineNo > 0 {
			actualStart = lineNo
		}
		if lineNo, _ := numberToInt(lines[len(lines)-1]["line"]); lineNo > 0 {
			actualRangeEnd = lineNo
		}
	}
	if actualRangeEnd < actualStart {
		actualRangeEnd = actualStart
	}

	summary := fmt.Sprintf("filesystem.pin %s lines %d-%d", strings.TrimSpace(path), actualStart, actualRangeEnd)
	if truncated {
		requestedEnd := requestedStart + requestedCount - 1
		summary += fmt.Sprintf(" (truncated from requested %d-%d)", requestedStart, requestedEnd)
	}
	return summary
}

func filesystemLineHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("%x", sum[:8])
}

func summarizeFilesystemSearch(path string, matches []filesystemSearchMatch, totalMatches int, truncated bool, skippedLargeFiles int) string {
	summary := fmt.Sprintf("filesystem.search %s -> %d matches", strings.TrimSpace(path), totalMatches)
	if truncated {
		summary += fmt.Sprintf(" (stopped after %d)", filesystemSearchMaxMatchedLines)
	}
	if skippedLargeFiles > 0 {
		summary += fmt.Sprintf("; skipped %d large files", skippedLargeFiles)
	}
	if len(matches) > 0 {
		preview := make([]string, 0, minInt(len(matches), 3))
		for _, match := range matches[:minInt(len(matches), 3)] {
			preview = append(preview, fmt.Sprintf("%s:%d", match.Path, match.Line))
		}
		summary += ": " + strings.Join(preview, ", ")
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

func resolveFilesystemPaths(projectRoot string, requestedPaths []string) (resolved []string, normalizedRoot string, err error) {
	if len(requestedPaths) == 0 {
		return nil, "", fmt.Errorf("filesystem.input.path is required")
	}
	out := make([]string, 0, len(requestedPaths))
	seen := map[string]struct{}{}
	var root string
	for _, requestedPath := range requestedPaths {
		path, resolvedRoot, err := resolveFilesystemPath(projectRoot, requestedPath)
		if err != nil {
			return nil, "", err
		}
		if root == "" {
			root = resolvedRoot
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}
	if len(out) == 0 {
		return nil, "", fmt.Errorf("filesystem.input.path is required")
	}
	return out, root, nil
}

func filesystemPathInputs(v any) []string {
	switch vv := v.(type) {
	case string:
		value := strings.TrimSpace(vv)
		if value == "" {
			return nil
		}
		return []string{value}
	case []string:
		return filesystemNormalizeInputPaths(vv)
	case []any:
		values := make([]string, 0, len(vv))
		for _, raw := range vv {
			s, ok := raw.(string)
			if !ok {
				continue
			}
			values = append(values, s)
		}
		return filesystemNormalizeInputPaths(values)
	default:
		return nil
	}
}

func filesystemNormalizeInputPaths(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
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
