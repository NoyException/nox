package tool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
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
			"start_line":           float64(1),
			"end_line":             float64(2),
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	lines, ok := res.Output["lines"].([]map[string]any)
	if !ok {
		t.Fatalf("lines type = %T, want []map[string]any", res.Output["lines"])
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	if lines[0]["line"] != 2 || lines[0]["text"] != "line2" {
		t.Fatalf("unexpected first line: %#v", lines[0])
	}
	if lines[1]["line"] != 3 || lines[1]["text"] != "line3" {
		t.Fatalf("unexpected second line: %#v", lines[1])
	}
	wantSummary := "filesystem.read_range sample.txt\n2|line2\n3|line3"
	if res.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", res.Summary, wantSummary)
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
			"start_line":           float64(0),
			"end_line":             float64(304),
			filesystemRootInputKey: dir,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK result, got error: %s", res.Error)
	}
	lines, ok := res.Output["lines"].([]map[string]any)
	if !ok {
		t.Fatalf("lines type = %T, want []map[string]any", res.Output["lines"])
	}
	if len(lines) != filesystemReadRangeMaxLines {
		t.Fatalf("expected %d lines, got %d", filesystemReadRangeMaxLines, len(lines))
	}
	if gotEnd, _ := res.Output["end_line"].(int); gotEnd != filesystemReadRangeMaxLines-1 {
		t.Fatalf("end_line = %v, want %d", res.Output["end_line"], filesystemReadRangeMaxLines-1)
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
}

func TestEchoProvidesSummary(t *testing.T) {
	res, err := (Echo{}).Run(context.Background(), Request{ID: "echo", Name: "echo", Input: map[string]any{"message": "hi"}}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Summary != "echo: hi" {
		t.Fatalf("summary = %q, want %q", res.Summary, "echo: hi")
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

func TestTerminalCreatesSessionReturnsPIDWithoutCreationDelta(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)
	var deltas []string
	res, err := term.Run(context.Background(), Request{ID: "term-1", Name: "terminal", Input: map[string]any{}}, func(delta string) {
		deltas = append(deltas, delta)
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok result, got %s", res.Error)
	}
	pid, ok := res.Output["pid"].(int)
	if !ok || pid <= 0 {
		t.Fatalf("pid = %#v, want positive int", res.Output["pid"])
	}
	if strings.Contains(strings.Join(deltas, "\n"), "terminal pid=") {
		t.Fatalf("did not expect creation pid delta, got %#v", deltas)
	}
	if !strings.Contains(res.Summary, fmt.Sprintf("pid=%d", pid)) {
		t.Fatalf("summary = %q, want pid", res.Summary)
	}
	terminalTypes, ok := res.Output["terminal_types"].([]string)
	if !ok || len(terminalTypes) == 0 {
		t.Fatalf("terminal_types = %#v, want non-empty []string", res.Output["terminal_types"])
	}
	if runtime.GOOS == "windows" && !reflect.DeepEqual(terminalTypes, []string{"cmd.exe", "powershell.exe"}) {
		t.Fatalf("terminal_types = %#v, want Windows terminal list", terminalTypes)
	}
}

func TestTerminalInputWritesIntoExistingSession(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)
	input := NewTerminalInputForRuntime(mgr)
	_, err := term.Run(context.Background(), Request{ID: "term-2", Name: "terminal", Input: map[string]any{}}, nil)
	if err != nil {
		t.Fatalf("create terminal: %v", err)
	}
	pid := mgr.(*terminalManager).firstPID()
	if pid <= 0 {
		t.Fatalf("expected active terminal pid, got %d", pid)
	}
	res, err := input.Run(context.Background(), Request{ID: "send-1", Name: "terminal_input", Input: map[string]any{"pid": float64(pid), "text": "Write-Output ready", "append_newline": true}}, nil)
	if err != nil {
		t.Fatalf("terminal_input: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok result, got %s", res.Error)
	}
	if got, _ := res.Output["pid"].(int); got != pid {
		t.Fatalf("pid = %#v, want %d", res.Output["pid"], pid)
	}
	if !mgr.(*terminalManager).hasSession(pid) {
		t.Fatalf("terminal session pid=%d should still be alive", pid)
	}
	time.Sleep(50 * time.Millisecond)
}
