package tool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFilesystemListReturnsSortedEntries(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "z-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "1",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "list",
			"path":                          ".",
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got, ok := res.Output["entries"].([]string)
	if !ok {
		t.Fatalf("entries type = %T, want []string", res.Output["entries"])
	}
	want := []string{"a.txt", "b.txt", "z-dir/"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %#v, want %#v", got, want)
	}
	if !strings.Contains(res.Summary, `filesystem.list "." -> 3 entries`) {
		t.Fatalf("unexpected filesystem list summary: %q", res.Summary)
	}
}

func TestFilesystemListSupportsMultiplePathsAndExclude(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dir1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dir1", "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dir1", "skip.txt"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "top.txt"), []byte("top"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build", "gen.txt"), []byte("gen"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "1b",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "list",
			"path":                          []string{"dir1", "top.txt", "build"},
			"exclude":                       []string{"dir1/skip.txt", "./build"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := stringSliceFromAny(res.Output["entries"])
	want := []string{"dir1/keep.txt", "top.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %#v, want %#v", got, want)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "paths: dir1, top.txt, build") {
		t.Fatalf("display = %q", display)
	}
}

func TestFilesystemPinReturnsRequestedLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("line1\nline2\nline3\nline4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "2",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "sample.txt",
			"start_line":                    float64(2),
			"line_count":                    float64(2),
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	lines := lineSliceFromAny(res.Output["lines"])
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	if lineNo, _ := numberToInt(lines[0]["line"]); lineNo != 2 || lines[0]["text"] != "line2" {
		t.Fatalf("unexpected first line: %#v", lines[0])
	}
	if lineNo, _ := numberToInt(lines[1]["line"]); lineNo != 3 || lines[1]["text"] != "line3" {
		t.Fatalf("unexpected second line: %#v", lines[1])
	}
	wantSummary := "filesystem.pin sample.txt lines 2-3"
	if res.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", res.Summary, wantSummary)
	}
	if got, _ := res.Output["display"].(string); got != "method: pin\npath: sample.txt\ntotal_lines: 4\ncontent:\n```\n2|line2\n3|line3\n```" {
		t.Fatalf("display = %q", got)
	}
}

func TestFilesystemPinTruncatesRequestsOver500Lines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	var content strings.Builder
	for i := 1; i <= 505; i++ {
		content.WriteString(fmt.Sprintf("line%d\n", i))
	}
	if err := os.WriteFile(file, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "truncate",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "sample.txt",
			"start_line":                    float64(1),
			"line_count":                    float64(505),
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	lines := lineSliceFromAny(res.Output["lines"])
	if len(lines) != filesystemPinMaxLines {
		t.Fatalf("expected %d lines, got %d", filesystemPinMaxLines, len(lines))
	}
	if gotEnd, _ := numberToInt(res.Output["end_line"]); gotEnd != filesystemPinMaxLines {
		t.Fatalf("end_line = %v, want %d", res.Output["end_line"], filesystemPinMaxLines)
	}
	if !strings.Contains(res.Summary, "truncated from requested 1-505") {
		t.Fatalf("expected truncation notice in summary, got %q", res.Summary)
	}
	if res.Summary != "filesystem.pin sample.txt lines 1-500 (truncated from requested 1-505)" {
		t.Fatalf("unexpected summary: %q", res.Summary)
	}
	if got, _ := res.Output["display"].(string); !strings.Contains(got, "method: pin\npath: sample.txt\ntotal_lines: 505\ncontent:\n```") || !strings.Contains(got, "\n1|line1") || !strings.Contains(got, fmt.Sprintf("\n%d|line%d", filesystemPinMaxLines, filesystemPinMaxLines)) {
		t.Fatalf("display should contain path header and numbered content, got %q", got)
	}
}

func TestFilesystemRejectsEscapingWorkspaceRoot(t *testing.T) {
	dir := t.TempDir()
	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "escape",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "list",
			"path":                          "..",
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatal("expected failure for escaping workspace root")
	}
}

func TestFilesystemPinRenderMarksStale(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fs := Filesystem{}
	state, err := fs.Start(context.Background(), StartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "sample.txt",
			"start_line":                    1,
			"line_count":                    2,
			filesystemWorkspaceRootInputKey: dir,
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := os.WriteFile(file, []byte("inserted\nline1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err = fs.Update(context.Background(), state, ControlRequest{ActionID: 1})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	rendered, err := fs.Render(state)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got, _ := rendered.Output["display"].(string); got != "method: pin\npath: sample.txt\ntotal_lines: 3\ncontent:\n```\n1|inserted\n2|line1\n```" {
		t.Fatalf("display = %q", got)
	}
	if stale, _ := rendered.Output["stale"].(bool); !stale {
		t.Fatalf("stale = %#v, want true", rendered.Output["stale"])
	}
}

func TestFilesystemPinUpdateMergesLineUnionIntoSnapshot(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	var content strings.Builder
	for i := 1; i <= 61; i++ {
		content.WriteString(fmt.Sprintf("line%d\n", i))
	}
	if err := os.WriteFile(file, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	fs := Filesystem{}
	state, err := fs.Start(context.Background(), StartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "sample.txt",
			"start_line":                    1,
			"line_count":                    20,
			filesystemWorkspaceRootInputKey: dir,
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	state, err = fs.Update(context.Background(), state, ControlRequest{
		ActionID: 1,
		Input: map[string]any{
			"start_line": 30,
			"line_count": 21,
		},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	rendered, err := fs.Render(state)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	display, _ := rendered.Output["display"].(string)
	if !strings.Contains(display, "1|line1") || !strings.Contains(display, "20|line20") {
		t.Fatalf("display = %q, want first range", display)
	}
	if !strings.Contains(display, "30|line30") || !strings.Contains(display, "50|line50") {
		t.Fatalf("display = %q, want second range", display)
	}
	if !strings.Contains(display, "\n⋮\n") {
		t.Fatalf("display = %q, want gap marker", display)
	}
}

func TestFilesystemPinUpdateRefreshesTotalLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fs := Filesystem{}
	state, err := fs.Start(context.Background(), StartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "sample.txt",
			"start_line":                    1,
			"line_count":                    1,
			filesystemWorkspaceRootInputKey: dir,
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if totalLines, _ := numberToInt(state.Snapshot["total_lines"]); totalLines != 2 {
		t.Fatalf("initial total_lines=%v want=2", state.Snapshot["total_lines"])
	}

	if err := os.WriteFile(file, []byte("line1\nline2\nline3\nline4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	state, err = fs.Update(context.Background(), state, ControlRequest{ActionID: 1})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if totalLines, _ := numberToInt(state.Snapshot["total_lines"]); totalLines != 4 {
		t.Fatalf("updated total_lines=%v want=4", state.Snapshot["total_lines"])
	}
	rendered, err := fs.Render(state)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	display, _ := rendered.Output["display"].(string)
	if !strings.Contains(display, "total_lines: 4\n") {
		t.Fatalf("display = %q", display)
	}
}

func TestMergeFilesystemRenderedOutput_PinUsesUnionAndGapMarker(t *testing.T) {
	current := map[string]any{
		"method":          "pin",
		"path":            "sample.txt",
		"resolved_path":   "sample.txt",
		"start_line":      1,
		"end_line":        20,
		"line_count":      20,
		"requested_count": 20,
		"truncated":       false,
		"stale":           false,
		"lines": []map[string]any{
			{"line": 1, "text": "line1"},
			{"line": 20, "text": "line20"},
		},
	}
	incoming := map[string]any{
		"method":          "pin",
		"path":            "sample.txt",
		"resolved_path":   "sample.txt",
		"start_line":      30,
		"end_line":        50,
		"line_count":      21,
		"requested_count": 21,
		"truncated":       false,
		"stale":           false,
		"lines": []map[string]any{
			{"line": 30, "text": "line30"},
			{"line": 50, "text": "line50"},
		},
	}

	merged := mergeFilesystemRenderedOutput(current, incoming)
	if got, _ := merged["start_line"].(float64); int(got) != 1 {
		t.Fatalf("start_line = %#v, want 1", merged["start_line"])
	}
	lines := lineSliceFromAny(merged["lines"])
	if len(lines) != 4 {
		t.Fatalf("merged lines = %#v", lines)
	}
	display, _ := merged["display"].(string)
	if !strings.Contains(display, "1|line1") || !strings.Contains(display, "20|line20") || !strings.Contains(display, "30|line30") || !strings.Contains(display, "50|line50") {
		t.Fatalf("display = %q", display)
	}
	if !strings.Contains(display, "\n⋮\n") {
		t.Fatalf("display should contain gap marker, got %q", display)
	}
}

func TestFilesystemPinUpdateRefreshesLineHashesAndPrunesMismatchedLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("line1\nline2\nline3\nline4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fs := Filesystem{}
	state, err := fs.Start(context.Background(), StartRequest{
		ActionID: 1,
		Name:     "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "sample.txt",
			"start_line":                    1,
			"line_count":                    2,
			filesystemWorkspaceRootInputKey: dir,
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	initialLines := lineSliceFromAny(state.Snapshot["lines"])
	if len(initialLines) != 2 {
		t.Fatalf("initial lines = %#v", initialLines)
	}
	initialHash, _ := initialLines[1]["hash"].(string)
	if initialHash == "" {
		t.Fatalf("initial hash missing: %#v", initialLines[1])
	}

	if err := os.WriteFile(file, []byte("line1\nline2-updated\nline3\nline4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err = fs.Update(context.Background(), state, ControlRequest{
		ActionID: 1,
		Input: map[string]any{
			"start_line": 2,
			"line_count": 2,
		},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	lines := lineSliceFromAny(state.Snapshot["lines"])
	if len(lines) != 3 {
		t.Fatalf("lines = %#v, want 3 merged lines", lines)
	}
	if lineNo, _ := numberToInt(lines[0]["line"]); lineNo != 1 || lines[0]["text"] != "line1" {
		t.Fatalf("line[0] = %#v", lines[0])
	}
	if lineNo, _ := numberToInt(lines[1]["line"]); lineNo != 2 || lines[1]["text"] != "line2-updated" {
		t.Fatalf("line[1] = %#v", lines[1])
	}
	updatedHash, _ := lines[1]["hash"].(string)
	if updatedHash == "" || updatedHash == initialHash {
		t.Fatalf("updated hash = %q, initial hash = %q", updatedHash, initialHash)
	}
	if lineNo, _ := numberToInt(lines[2]["line"]); lineNo != 3 || lines[2]["text"] != "line3" {
		t.Fatalf("line[2] = %#v", lines[2])
	}
}

func TestFilesystemRejectsMissingMethod(t *testing.T) {
	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:    "3",
		Name:  "filesystem",
		Input: map[string]any{"path": "."},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatal("expected failure for missing method")
	}
}

func TestFilesystemListSupportsFilenameRegexAndRecurse(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"nested/alpha.go":      "package main\nconst target = \"needle\"\n",
		"nested/alpha.txt":     "needle\n",
		"nested/beta.go":       "package main\nconst other = \"miss\"\n",
		"nested/gamma_test.go": "needle\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "list-1",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "list",
			"path":                          ".",
			"filename_regex":                `\.go$`,
			"recurse":                       true,
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got, ok := res.Output["entries"].([]string)
	if !ok {
		t.Fatalf("entries type = %T, want []string", res.Output["entries"])
	}
	want := []string{"nested/alpha.go", "nested/beta.go", "nested/gamma_test.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %#v, want %#v", got, want)
	}
	if !strings.Contains(res.Summary, `filesystem.list "." -> 3 entries`) {
		t.Fatalf("unexpected filesystem list summary: %q", res.Summary)
	}
}

func TestFilesystemSearchMatchesContentLinesAcrossTerms(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"nested/alpha.go":  "line1\nneedle here\nline3\n",
		"nested/beta.go":   "fallback hit\nline2\n",
		"nested/gamma.txt": "miss\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-2",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          ".",
			"recurse":                       true,
			"content":                       []string{"needle", "fallback"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 2 {
		t.Fatalf("matches = %#v", got)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "method: search\n") {
		t.Fatalf("display = %q", display)
	}
	if !strings.Contains(display, "search_content: needle | fallback\n") {
		t.Fatalf("display = %q", display)
	}
	if !strings.Contains(display, "nested/alpha.go:2|needle here") || !strings.Contains(display, "nested/beta.go:1|fallback hit") {
		t.Fatalf("display = %q", display)
	}
}

func TestFilesystemSearchMatchesContentRegex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "events.log"), []byte("prefix Action Handler suffix\nplain line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-regex",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          "events.log",
			"content_regex":                 []string{`Action[[:space:]]+Handler`},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 || got[0].Path != "events.log" || got[0].Line != 1 {
		t.Fatalf("matches = %#v", got)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "search_content_regex: Action[[:space:]]+Handler\n") {
		t.Fatalf("display = %q", display)
	}
	if !strings.Contains(display, "events.log:1|prefix Action Handler suffix") {
		t.Fatalf("display = %q", display)
	}
}

func TestFilesystemSearchRejectsInvalidContentRegex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "events.log"), []byte("Action Handler\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-invalid-regex",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          "events.log",
			"content_regex":                 []string{"["},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatalf("expected invalid regex to fail, got %#v", res)
	}
	if !strings.Contains(res.Error, "content_regex is invalid") {
		t.Fatalf("error = %q", res.Error)
	}
}

func TestFilesystemSearchTruncatesResultsAfter1000MatchedLines(t *testing.T) {
	dir := t.TempDir()
	for fileIdx := 0; fileIdx < 25; fileIdx++ {
		var content strings.Builder
		for lineIdx := 1; lineIdx <= filesystemSearchMaxMatchesPerFile+5; lineIdx++ {
			content.WriteString(fmt.Sprintf("needle line %d-%d\n", fileIdx, lineIdx))
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("match-%02d.txt", fileIdx)), []byte(content.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-3",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          ".",
			"content":                       []string{"needle"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != filesystemSearchMaxMatchedLines {
		t.Fatalf("expected %d matches, got %d", filesystemSearchMaxMatchedLines, len(got))
	}
	if truncated, _ := res.Output["truncated"].(bool); !truncated {
		t.Fatalf("expected truncated=true, got %#v", res.Output["truncated"])
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "... (more matches omitted)") {
		t.Fatalf("expected display truncation marker, got %q", display)
	}
}

func TestFilesystemSearchSkipsLargeFilesForContentMatch(t *testing.T) {
	dir := t.TempDir()
	large := strings.Repeat("x", int(filesystemSearchMaxFileSizeBytes)+32) + "needle"
	if err := os.WriteFile(filepath.Join(dir, "large.txt"), []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("needle in small file"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-4",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          ".",
			"content":                       []string{"needle"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 || got[0].Path != "small.txt" || got[0].Line != 1 {
		t.Fatalf("matches = %#v", got)
	}
	if skipped, _ := res.Output["skipped_large_files"].(int); skipped != 1 {
		t.Fatalf("skipped_large_files = %#v, want 1", res.Output["skipped_large_files"])
	}
	if !strings.Contains(res.Summary, "skipped 1 large files") {
		t.Fatalf("expected skipped-large-files summary, got %q", res.Summary)
	}
}

func TestFilesystemSearchDefaultsToRecursiveAndSkipsHiddenIgnoredAndBinaryEntries(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "good.txt"), []byte("needle here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden.txt"), []byte("needle hidden\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("needle git\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "binary.dat"), append([]byte{0x00, 0x01, 0x02}, []byte("needle")...), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-5",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          ".",
			"content":                       []string{"needle"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 || got[0].Path != "nested/good.txt" || got[0].Line != 1 {
		t.Fatalf("matches = %#v", got)
	}
	display, _ := res.Output["display"].(string)
	if strings.Contains(display, ".git/") || strings.Contains(display, ".hidden.txt") || strings.Contains(display, "binary.dat") {
		t.Fatalf("display unexpectedly included skipped entries: %q", display)
	}
}

func TestFilesystemSearchLimitsMatchesPerFileToPreserveDiversity(t *testing.T) {
	dir := t.TempDir()
	var many strings.Builder
	for i := 1; i <= filesystemSearchMaxMatchesPerFile+10; i++ {
		many.WriteString(fmt.Sprintf("needle many %d\n", i))
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(many.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("needle b1\nneedle b2\nneedle b3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-6",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          ".",
			"content":                       []string{"needle"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != filesystemSearchMaxMatchesPerFile+3 {
		t.Fatalf("matches=%d want=%d (%#v)", len(got), filesystemSearchMaxMatchesPerFile+3, got)
	}
	perFile := map[string]int{}
	for _, match := range got {
		perFile[match.Path]++
	}
	if perFile["a.txt"] != filesystemSearchMaxMatchesPerFile {
		t.Fatalf("a.txt matches=%d want=%d", perFile["a.txt"], filesystemSearchMaxMatchesPerFile)
	}
	if perFile["b.txt"] != 3 {
		t.Fatalf("b.txt matches=%d want=3", perFile["b.txt"])
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, fmt.Sprintf("... (a.txt reached the per-file match limit of %d)", filesystemSearchMaxMatchesPerFile)) {
		t.Fatalf("display missing per-file limit marker: %q", display)
	}
}

func TestFilesystemSearchTruncatesVeryLongMatchedLinesAroundFirstMatch(t *testing.T) {
	dir := t.TempDir()
	longLine := strings.Repeat("a", 220) + "needle" + strings.Repeat("z", 220)
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(longLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-7",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          ".",
			"content":                       []string{"needle"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 {
		t.Fatalf("matches = %#v", got)
	}
	if !strings.Contains(got[0].Text, "needle") {
		t.Fatalf("truncated text should still contain match, got %q", got[0].Text)
	}
	if got[0].Text == longLine {
		t.Fatalf("expected truncated display text, got full line")
	}
	if !strings.HasPrefix(got[0].Text, "...") || !strings.HasSuffix(got[0].Text, "...") {
		t.Fatalf("expected both-side truncation markers, got %q", got[0].Text)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "events.jsonl:1|...") {
		t.Fatalf("display = %q", display)
	}
}

func TestFilesystemSearchSupportsMultiplePathsAndExclude(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "one.txt"), []byte("needle one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "two.txt"), []byte("needle two\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-8",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          []string{"one.txt", "two.txt"},
			"exclude":                       []string{"./two.txt"},
			"content":                       []string{"needle"},
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 || got[0].Path != "one.txt" {
		t.Fatalf("matches = %#v", got)
	}
	display, _ := res.Output["display"].(string)
	if strings.Contains(display, "two.txt:") {
		t.Fatalf("display = %q", display)
	}
	if !strings.Contains(display, "paths: one.txt, two.txt") {
		t.Fatalf("display = %q", display)
	}
}

func TestFilesystemSearchFindsMatchesInDirectFilePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("Action is here\nAnother Action line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-direct-file",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          "AGENTS.md",
			"content":                       "Action",
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 2 {
		t.Fatalf("matches = %#v", got)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "AGENTS.md:1|Action is here") || !strings.Contains(display, "AGENTS.md:2|Another Action line") {
		t.Fatalf("display = %q", display)
	}
}

func TestFilesystemSearchDoesNotSkipNonUTF8TextFiles(t *testing.T) {
	dir := t.TempDir()
	content := append([]byte{0xC4, 0xE3, 0xBA, 0xC3, ' '}, []byte("Action in ansi text\n")...)
	if err := os.WriteFile(filepath.Join(dir, "legacy.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-non-utf8",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          "legacy.txt",
			"content":                       "Action",
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 {
		t.Fatalf("matches = %#v", got)
	}
	if !strings.Contains(got[0].Text, "Action") {
		t.Fatalf("match text = %q", got[0].Text)
	}
}

func TestFilesystemPin_DecodesGBKToUTF8Display(t *testing.T) {
	dir := t.TempDir()
	data, err := encodeGBKForTest("你好\r\n第二行\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy.txt"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "read-gbk",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "pin",
			"path":                          "legacy.txt",
			"start_line":                    1,
			"line_count":                    2,
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	lines := lineSliceFromAny(res.Output["lines"])
	if len(lines) != 2 {
		t.Fatalf("lines = %#v", lines)
	}
	if got, _ := lines[0]["text"].(string); got != "\u4f60\u597d" {
		t.Fatalf("line1=%q", got)
	}
	if got, _ := res.Output["display"].(string); !strings.Contains(got, "1|\u4f60\u597d") || !strings.Contains(got, "2|\u7b2c\u4e8c\u884c") {
		t.Fatalf("display=%q", got)
	}
}

func TestFilesystemSearch_DecodesUTF16ToUTF8Display(t *testing.T) {
	dir := t.TempDir()
	content := encodeUTF16ForTest("\u7b2c\u4e00\u884c\r\nAction \u5728\u8fd9\u91cc\r\n", true, true)
	if err := os.WriteFile(filepath.Join(dir, "utf16.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-utf16",
		Name: "filesystem",
		Input: map[string]any{
			"method":                        "search",
			"path":                          "utf16.txt",
			"content":                       "Action",
			filesystemWorkspaceRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got := searchMatchSliceFromAny(res.Output["matches"])
	if len(got) != 1 {
		t.Fatalf("matches = %#v", got)
	}
	if got[0].Text != "Action \u5728\u8fd9\u91cc" {
		t.Fatalf("match text = %q", got[0].Text)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "utf16.txt:2|Action \u5728\u8fd9\u91cc") {
		t.Fatalf("display = %q", display)
	}
}
