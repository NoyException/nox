package tool

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const filesystemRootInputKey = "__project_root"
const filesystemListMaxEntries = 30
const filesystemReadRangeMaxLines = 300
const filesystemSearchDefaultMaxResults = 30
const filesystemSearchMaxFileSizeBytes int64 = 1 << 20

// Echo is a tiny builtin tool used by demos/tests.
// Input: {"method":"echo","message": string}
// Output: {"message": string}
type Echo struct{}

func (Echo) Spec() Spec {
	return Spec{
		Name:        "echo",
		Description: "echo back a message for smoke tests and prompt debugging",
		Methods: []MethodSpec{{
			Name:        "echo",
			Description: "Return the provided message unchanged.",
			InputSchema: `{"method":"echo","message":"string"}`,
			Notes:       "Use for simple connectivity or prompt-shape checks.",
		}},
	}
}

func (Echo) Run(ctx context.Context, req Request, logf func(delta string)) (Result, error) {
	_ = ctx
	msg, _ := req.Input["message"].(string)
	if logf != nil {
		logf("echo: " + msg)
	}
	return Result{ID: req.ID, Name: req.Name, OK: true, Summary: "echo: " + msg, Output: map[string]any{"message": msg}}, nil
}

// Sleep is a tiny builtin tool used by demos/tests.
// Input: {"method":"sleep","ms": number}
type Sleep struct{}

func (Sleep) Spec() Spec {
	return Spec{
		Name:        "sleep",
		Description: "sleep for a requested duration in milliseconds",
		Methods: []MethodSpec{{
			Name:        "sleep",
			Description: "Block until the requested millisecond duration elapses or the context is cancelled.",
			InputSchema: `{"method":"sleep","ms":10}`,
			Notes:       "If ms <= 0, defaults to a short delay.",
		}},
	}
}

func (Sleep) Run(ctx context.Context, req Request, logf func(delta string)) (Result, error) {
	msAny := req.Input["ms"]
	ms, _ := msAny.(float64) // json numbers decode as float64 in map[string]any
	if ms <= 0 {
		ms = 10
	}
	// If caller supplied a timeout, prefer a shorter duration.
	if req.TimeoutMS > 0 && ms > float64(req.TimeoutMS) {
		ms = float64(req.TimeoutMS)
	}

	d := time.Duration(ms) * time.Millisecond
	if logf != nil {
		logf(fmt.Sprintf("sleeping %s", d))
	}
	select {
	case <-time.After(d):
		return Result{ID: req.ID, Name: req.Name, OK: true, Summary: fmt.Sprintf("sleep %s", d)}, nil
	case <-ctx.Done():
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: ctx.Err().Error()}, ctx.Err()
	}
}

// Filesystem is a read-only workspace tool.
// Supported methods:
// - list: {"method":"list","path":"relative/or/absolute"}
// - read_range: {"method":"read_range","path":"...","start_line":0,"end_line":10}
// - search: {"method":"search","path":".","filename_regex":".*\\.go$","content":"needle","max_results":30}
type Filesystem struct{}

func (Filesystem) Spec() Spec {
	return Spec{
		Name:        "filesystem",
		Description: "read-only filesystem access for listing directories, reading a bounded line range from a file, and searching files beneath a path",
		Methods: []MethodSpec{
			{
				Name:        "list",
				Description: "List direct children of a directory. Returns names with a trailing slash for subdirectories.",
				InputSchema: `{"method":"list","path":"."}`,
				Notes:       "Read-only. Path may be relative to the current workspace root or absolute.",
			},
			{
				Name:        "read_range",
				Description: "Read inclusive line range [start_line, end_line] from a text file.",
				InputSchema: `{"method":"read_range","path":"go.mod","start_line":0,"end_line":20}`,
				Notes:       "Read-only. Returns 1-based display line numbers in the payload. Keep the requested range within 300 lines; if start_line..end_line spans more than 300 lines, the result will be truncated. It is recommended to perform multiple read_range actions simultaneously to achieve rapid reading.",
			},
			{
				Name:        "search",
				Description: "Recursively search files beneath a directory by filename regex and/or content substring.",
				InputSchema: `{"method":"search","path":".","filename_regex":".*\\.go$","content":"needle","max_results":30}`,
				Notes:       "Read-only. filename_regex uses Go regexp syntax against the base filename. content uses exact substring matching. If both are provided, a file must satisfy both. Large files are skipped for content matching. Results are sorted and truncated to min(30, max_results).",
			},
		},
	}
}

func (Filesystem) Run(ctx context.Context, req Request, logf func(delta string)) (Result, error) {
	_ = ctx
	method, _ := req.Input["method"].(string)
	method = strings.TrimSpace(strings.ToLower(method))
	if method == "" {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: `filesystem.input.method is required ("list" or "read_range")`}, nil
	}

	pathValue, _ := req.Input["path"].(string)
	pathValue = strings.TrimSpace(pathValue)
	if pathValue == "" {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "filesystem.input.path is required"}, nil
	}

	projectRoot, _ := req.Input[filesystemRootInputKey].(string)
	resolvedPath, rootForOutput, err := resolveFilesystemPath(projectRoot, pathValue)
	if err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	switch method {
	case "list":
		return runFilesystemList(req, resolvedPath, pathValue, rootForOutput, logf)
	case "read_range":
		return runFilesystemReadRange(req, resolvedPath, pathValue, rootForOutput, logf)
	case "search":
		return runFilesystemSearch(req, resolvedPath, pathValue, rootForOutput, logf)
	default:
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: fmt.Sprintf("unsupported filesystem method %q", method)}, nil
	}
}

func runFilesystemList(req Request, resolvedPath, displayPath, projectRoot string, logf func(delta string)) (Result, error) {
	entries, err := os.ReadDir(resolvedPath)
	if err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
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
	if logf != nil {
		logf(fmt.Sprintf("filesystem.list \"%s\" (%d entries)", resolvedPath, len(items)))
	}
	summary := summarizeFilesystemList(displayPath, items)
	return Result{ID: req.ID, Name: req.Name, OK: true, Summary: summary, Output: map[string]any{"method": "list", "path": displayPath, "resolved_path": resolvedPath, "project_root": projectRoot, "entries": items}}, nil
}

func runFilesystemReadRange(req Request, resolvedPath, displayPath, projectRoot string, logf func(delta string)) (Result, error) {
	start, ok := numberToInt(req.Input["start_line"])
	if !ok || start < 0 {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "filesystem.read_range.start_line must be a non-negative integer"}, nil
	}
	end, ok := numberToInt(req.Input["end_line"])
	if !ok || end < start {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "filesystem.read_range.end_line must be an integer >= start_line"}, nil
	}

	requestedEnd := end
	truncated := false
	if end-start+1 > filesystemReadRangeMaxLines {
		end = start + filesystemReadRangeMaxLines - 1
		truncated = true
	}

	f, err := os.Open(resolvedPath)
	if err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	lines := make([]map[string]any, 0, end-start+1)
	lineNo := 0
	for scanner.Scan() {
		if lineNo > end {
			break
		}
		if lineNo >= start {
			lines = append(lines, map[string]any{"line": lineNo + 1, "text": scanner.Text()})
		}
		lineNo++
	}
	if err := scanner.Err(); err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	if logf != nil {
		if truncated {
			logf(fmt.Sprintf("filesystem.read_range %s [%d,%d] truncated to [%d,%d]", resolvedPath, start, requestedEnd, start, end))
		} else {
			logf(fmt.Sprintf("filesystem.read_range %s [%d,%d]", resolvedPath, start, end))
		}
	}
	return Result{ID: req.ID, Name: req.Name, OK: true, Summary: summarizeFilesystemReadRange(displayPath, lines, truncated, start, requestedEnd, end), Output: map[string]any{
		"method":        "read_range",
		"path":          displayPath,
		"resolved_path": resolvedPath,
		"project_root":  projectRoot,
		"start_line":    start,
		"end_line":      end,
		"lines":         lines,
	}}, nil
}

func runFilesystemSearch(req Request, resolvedPath, displayPath, projectRoot string, logf func(delta string)) (Result, error) {
	info, err := os.Stat(resolvedPath)
	if err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	if !info.IsDir() {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "filesystem.search.path must be a directory"}, nil
	}

	filenameRegex, _ := req.Input["filename_regex"].(string)
	filenameRegex = strings.TrimSpace(filenameRegex)
	contentNeedle, _ := req.Input["content"].(string)
	if raw, ok := req.Input["content"]; ok {
		contentNeedle, _ = raw.(string)
	}
	if filenameRegex == "" && contentNeedle == "" {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "filesystem.search requires filename_regex and/or content"}, nil
	}

	maxResults := filesystemSearchDefaultMaxResults
	if raw, ok := req.Input["max_results"]; ok {
		parsed, ok := numberToInt(raw)
		if !ok || parsed <= 0 {
			return Result{ID: req.ID, Name: req.Name, OK: false, Error: "filesystem.search.max_results must be a positive integer"}, nil
		}
		maxResults = parsed
	}

	var compiled *regexp.Regexp
	if filenameRegex != "" {
		compiled, err = regexp.Compile(filenameRegex)
		if err != nil {
			return Result{ID: req.ID, Name: req.Name, OK: false, Error: fmt.Sprintf("filesystem.search.filename_regex is invalid: %v", err)}, nil
		}
	}

	matches := make([]string, 0, maxResults)
	skippedLargeFiles := 0
	walkErr := filepath.Walk(resolvedPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}

		nameMatch := true
		if compiled != nil {
			nameMatch = compiled.MatchString(info.Name())
		}
		if !nameMatch {
			return nil
		}

		contentMatch := true
		if contentNeedle != "" {
			if info.Size() > filesystemSearchMaxFileSizeBytes {
				skippedLargeFiles++
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			contentMatch = strings.Contains(string(data), contentNeedle)
		}
		if !contentMatch {
			return nil
		}

		rel, err := filepath.Rel(projectRoot, path)
		if err != nil {
			return nil
		}
		matches = append(matches, filepath.ToSlash(rel))
		return nil
	})
	if walkErr != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: walkErr.Error()}, nil
	}

	sort.Strings(matches)
	totalMatches := len(matches)
	truncated := false
	if len(matches) > maxResults {
		matches = matches[:maxResults]
		truncated = true
	}
	if logf != nil {
		logf(fmt.Sprintf("filesystem.search %s -> %d matches (%d returned)", resolvedPath, totalMatches, len(matches)))
	}
	return Result{ID: req.ID, Name: req.Name, OK: true, Summary: summarizeFilesystemSearch(displayPath, matches, totalMatches, truncated, skippedLargeFiles), Output: map[string]any{
		"method":              "search",
		"path":                displayPath,
		"resolved_path":       resolvedPath,
		"project_root":        projectRoot,
		"filename_regex":      filenameRegex,
		"content":             contentNeedle,
		"max_results":         maxResults,
		"files":               matches,
		"total_matches":       totalMatches,
		"returned_count":      len(matches),
		"truncated":           truncated,
		"skipped_large_files": skippedLargeFiles,
	}}, nil
}

func summarizeFilesystemList(path string, entries []string) string {
	shown := entries
	count := len(entries)
	if count > filesystemListMaxEntries {
		shown = shown[:filesystemListMaxEntries]
	}
	summary := fmt.Sprintf("filesystem.list \"%s\"", strings.TrimSpace(path))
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

func summarizeFilesystemReadRange(path string, lines []map[string]any, truncated bool, requestedStart, requestedEnd, actualEnd int) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("filesystem.read_range %s", strings.TrimSpace(path)))
	if truncated {
		b.WriteString(fmt.Sprintf("\n[truncated] requested lines %d-%d exceeded %d lines; returned %d-%d", requestedStart+1, requestedEnd+1, filesystemReadRangeMaxLines, requestedStart+1, actualEnd+1))
	}
	for _, line := range lines {
		lineNo, _ := line["line"].(int)
		text, _ := line["text"].(string)
		b.WriteString(fmt.Sprintf("\n%d|%s", lineNo, text))
	}
	return b.String()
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

func numberToInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case float32:
		return int(n), float32(int(n)) == n
	case float64:
		return int(n), float64(int(n)) == n
	default:
		return 0, false
	}
}
