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
			"method":               "list",
			"path":                 ".",
			filesystemRootInputKey: dir,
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

func TestFilesystemReadRangeReturnsRequestedLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("line1\nline2\nline3\nline4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "2",
		Name: "filesystem",
		Input: map[string]any{
			"method":               "read_range",
			"path":                 "sample.txt",
			"start_line":           float64(2),
			"line_count":           float64(2),
			filesystemRootInputKey: dir,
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
	wantSummary := "filesystem.read_range sample.txt\n2|line2\n3|line3"
	if res.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", res.Summary, wantSummary)
	}
	if got, _ := res.Output["display"].(string); got != "path: sample.txt\ncontent:\n```\n2|line2\n3|line3\n```" {
		t.Fatalf("display = %q", got)
	}
}

func TestFilesystemReadRangeTruncatesRequestsOver300Lines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	var content strings.Builder
	for i := 1; i <= 305; i++ {
		content.WriteString(fmt.Sprintf("line%d\n", i))
	}
	if err := os.WriteFile(file, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "truncate",
		Name: "filesystem",
		Input: map[string]any{
			"method":               "read_range",
			"path":                 "sample.txt",
			"start_line":           float64(1),
			"line_count":           float64(305),
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	lines := lineSliceFromAny(res.Output["lines"])
	if len(lines) != filesystemReadRangeMaxLines {
		t.Fatalf("expected %d lines, got %d", filesystemReadRangeMaxLines, len(lines))
	}
	if gotEnd, _ := numberToInt(res.Output["end_line"]); gotEnd != filesystemReadRangeMaxLines {
		t.Fatalf("end_line = %v, want %d", res.Output["end_line"], filesystemReadRangeMaxLines)
	}
	if !strings.Contains(res.Summary, "[truncated]") {
		t.Fatalf("expected truncation notice in summary, got %q", res.Summary)
	}
	if !strings.Contains(res.Summary, "\n1|line1") || !strings.Contains(res.Summary, fmt.Sprintf("\n%d|line%d", filesystemReadRangeMaxLines, filesystemReadRangeMaxLines)) {
		t.Fatalf("summary missing expected numbered lines: %q", res.Summary)
	}
	if strings.Contains(res.Summary, fmt.Sprintf("\n%d|line%d", filesystemReadRangeMaxLines+1, filesystemReadRangeMaxLines+1)) {
		t.Fatalf("summary should not contain truncated-away line: %q", res.Summary)
	}
	if got, _ := res.Output["display"].(string); !strings.Contains(got, "path: sample.txt\ncontent:\n```") || !strings.Contains(got, "\n1|line1") || !strings.Contains(got, fmt.Sprintf("\n%d|line%d", filesystemReadRangeMaxLines, filesystemReadRangeMaxLines)) {
		t.Fatalf("display should contain path header and numbered content, got %q", got)
	}
}

func TestFilesystemRejectsEscapingProjectRoot(t *testing.T) {
	dir := t.TempDir()
	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "escape",
		Name: "filesystem",
		Input: map[string]any{
			"method":               "list",
			"path":                 "..",
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatal("expected failure for escaping project root")
	}
}

func TestFilesystemReadRangeRenderMarksStale(t *testing.T) {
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
			"method":               "read_range",
			"path":                 "sample.txt",
			"start_line":           1,
			"line_count":           2,
			filesystemRootInputKey: dir,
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
	if got, _ := rendered.Output["display"].(string); got != "path: sample.txt\ncontent:\n```\n1|inserted\n2|line1\n```" {
		t.Fatalf("display = %q", got)
	}
	if stale, _ := rendered.Output["stale"].(bool); !stale {
		t.Fatalf("stale = %#v, want true", rendered.Output["stale"])
	}
}

func TestFilesystemReadRangeUpdateMergesLineUnionIntoSnapshot(t *testing.T) {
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
			"method":               "read_range",
			"path":                 "sample.txt",
			"start_line":           1,
			"line_count":           20,
			filesystemRootInputKey: dir,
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
	if !strings.Contains(display, "\n...\n") {
		t.Fatalf("display = %q, want gap marker", display)
	}
}

func TestMergeFilesystemRenderedOutput_ReadRangeUsesUnionAndGapMarker(t *testing.T) {
	current := map[string]any{
		"method":          "read_range",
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
		"method":          "read_range",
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
	if !strings.Contains(display, "\n...\n") {
		t.Fatalf("display should contain gap marker, got %q", display)
	}
}

func TestFilesystemReadRangeUpdateRefreshesLineHashesAndPrunesMismatchedLines(t *testing.T) {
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
			"method":               "read_range",
			"path":                 "sample.txt",
			"start_line":           1,
			"line_count":           2,
			filesystemRootInputKey: dir,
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

func TestFilesystemSearchMatchesFilenameAndContentIntersection(t *testing.T) {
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
		ID:   "search-1",
		Name: "filesystem",
		Input: map[string]any{
			"method":               "search",
			"path":                 ".",
			"filename_regex":       `^alpha\.go$`,
			"content":              "needle",
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got, ok := res.Output["files"].([]string)
	if !ok {
		t.Fatalf("files type = %T, want []string", res.Output["files"])
	}
	want := []string{"nested/alpha.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
	if !strings.Contains(res.Summary, "filesystem.search . -> 1 matches") || !strings.Contains(res.Summary, "nested/alpha.go") {
		t.Fatalf("unexpected filesystem search summary: %q", res.Summary)
	}
}

func TestFilesystemSearchTruncatesResults(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < filesystemSearchDefaultMaxResults+5; i++ {
		name := filepath.Join(dir, fmt.Sprintf("match-%02d.txt", i))
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := (Filesystem{}).Run(context.Background(), Request{
		ID:   "search-2",
		Name: "filesystem",
		Input: map[string]any{
			"method":               "search",
			"path":                 ".",
			"filename_regex":       `^match-\d+\.txt$`,
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got, ok := res.Output["files"].([]string)
	if !ok {
		t.Fatalf("files type = %T, want []string", res.Output["files"])
	}
	if len(got) != filesystemSearchDefaultMaxResults {
		t.Fatalf("expected %d files, got %d", filesystemSearchDefaultMaxResults, len(got))
	}
	if truncated, _ := res.Output["truncated"].(bool); !truncated {
		t.Fatalf("expected truncated=true, got %#v", res.Output["truncated"])
	}
	if total, _ := res.Output["total_matches"].(int); total != filesystemSearchDefaultMaxResults+5 {
		t.Fatalf("total_matches = %#v, want %d", res.Output["total_matches"], filesystemSearchDefaultMaxResults+5)
	}
	if !strings.Contains(res.Summary, "truncated to 30") {
		t.Fatalf("expected truncation summary, got %q", res.Summary)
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
		ID:   "search-3",
		Name: "filesystem",
		Input: map[string]any{
			"method":               "search",
			"path":                 ".",
			"content":              "needle",
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	got, ok := res.Output["files"].([]string)
	if !ok {
		t.Fatalf("files type = %T, want []string", res.Output["files"])
	}
	want := []string{"small.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %#v, want %#v", got, want)
	}
	if skipped, _ := res.Output["skipped_large_files"].(int); skipped != 1 {
		t.Fatalf("skipped_large_files = %#v, want 1", res.Output["skipped_large_files"])
	}
	if !strings.Contains(res.Summary, "skipped 1 large files") {
		t.Fatalf("expected skipped-large-files summary, got %q", res.Summary)
	}
}
