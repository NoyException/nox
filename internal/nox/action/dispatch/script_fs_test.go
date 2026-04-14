package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action/tool"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/runtime"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

func newScriptExecutorForWorkspace(t *testing.T, root string) *scriptExecutor {
	t.Helper()

	cfg := noxconfig.DefaultRuntime()
	cfg.Agent.WorkspaceRoot = root
	cfg.Global.LogPath = filepath.Join(root, "events.jsonl")
	cfg.Global.LLM.Provider = "mock"

	normalized, err := cfg.Normalize()
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}

	rt, err := runtime.NewWithConfig(normalized, runtime.Deps{
		ToolRegistry: tool.NewRegistry(),
		LLMRegistry:  llm.NewRegistry(),
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	t.Cleanup(func() { _, _ = rt.ForceExit(context.Background(), "cleanup") })

	return &scriptExecutor{
		engine: &DefaultEngine{rt: rt},
	}
}

func TestReadPathRangesAllowsTwoThousandLinesAcrossChunks(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	var b strings.Builder
	for i := 1; i <= 2100; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := newScriptExecutorForWorkspace(t, dir)

	chunks, err := exec.readPathRanges("sample.txt", []starlarkFSReadRange{{StartLine: 1, EndLine: 1500}, {StartLine: 1501, EndLine: 2100}})
	if err != nil {
		t.Fatalf("readPathRanges: %v", err)
	}
	if got := len(chunks); got != 2 {
		t.Fatalf("len(chunks) = %d, want 2", got)
	}
	if got := len(chunks[0].Lines); got != 1500 {
		t.Fatalf("len(chunks[0].Lines) = %d, want 1500", got)
	}
	if got := len(chunks[1].Lines); got != 500 {
		t.Fatalf("len(chunks[1].Lines) = %d, want 500", got)
	}
	if got := chunks[0].Lines[0].Line; got != 1 {
		t.Fatalf("first line = %d, want 1", got)
	}
	if got := chunks[1].Lines[len(chunks[1].Lines)-1].Line; got != 2000 {
		t.Fatalf("last line = %d, want 2000", got)
	}
}

func TestReadPathRangesSupportsNegativeLineNumbers(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	content := "alpha\nbeta\ncharlie\ndelta\necho\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := newScriptExecutorForWorkspace(t, dir)

	chunks, err := exec.readPathRanges("sample.txt", []starlarkFSReadRange{{StartLine: -2, EndLine: -1}})
	if err != nil {
		t.Fatalf("readPathRanges: %v", err)
	}
	if got := len(chunks); got != 1 {
		t.Fatalf("len(chunks) = %d, want 1", got)
	}
	if got := chunks[0].StartLine; got != 4 {
		t.Fatalf("start_line = %d, want 4", got)
	}
	if got := chunks[0].EndLine; got != 5 {
		t.Fatalf("end_line = %d, want 5", got)
	}
	if got := len(chunks[0].Lines); got != 2 {
		t.Fatalf("len(lines) = %d, want 2", got)
	}
	if got := chunks[0].Lines[0].Text; got != "delta" {
		t.Fatalf("first text = %q, want %q", got, "delta")
	}
	if got := chunks[0].Lines[1].Text; got != "echo" {
		t.Fatalf("last text = %q, want %q", got, "echo")
	}
}

func TestMatchContextReturnsPerMatchWindows(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	content := "alpha\nbeta target\ncharlie\ndelta target\necho\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := newScriptExecutorForWorkspace(t, dir)

	matches, err := exec.matchContext("sample.txt", starlark.String("target"), 1, 1, 20)
	if err != nil {
		t.Fatalf("matchContext: %v", err)
	}
	if got := len(matches); got != 2 {
		t.Fatalf("len(matches) = %d, want 2", got)
	}
	if got := matches[0].MatchLine; got != 2 {
		t.Fatalf("first line = %d, want 2", got)
	}
	if got := matches[0].Chunk.StartLine; got != 1 {
		t.Fatalf("first start = %d, want 1", got)
	}
	if got := matches[0].Chunk.EndLine; got != 3 {
		t.Fatalf("first end = %d, want 3", got)
	}
	if got := matches[0].Chunk.Lines[0].Text; got != "alpha" {
		t.Fatalf("first text = %q, want alpha", got)
	}
	if got := matches[1].Chunk.Lines[2].Text; got != "echo" {
		t.Fatalf("last text = %q, want echo", got)
	}
}

func TestPredeclaredFSIncludesContractedFSMethods(t *testing.T) {
	exec := &scriptExecutor{}
	dict := exec.predeclared()
	fsValue, ok := dict["fs"]
	if !ok {
		t.Fatalf("predeclared fs missing")
	}
	module, ok := fsValue.(*starlarkstruct.Module)
	if !ok {
		t.Fatalf("fs module type = %T, want *starlarkstruct.Module", fsValue)
	}
	for _, name := range []string{"find", "stat", "grep", "read", "match_context", "exists"} {
		if _, ok := module.Members[name]; !ok {
			t.Fatalf("fs.%s missing from predeclared fs module", name)
		}
	}
}

func TestPredeclaredDurableIncludesSpokenLanguage(t *testing.T) {
	exec := &scriptExecutor{}
	dict := exec.predeclared()
	durableValue, ok := dict["durable"]
	if !ok {
		t.Fatalf("predeclared durable missing")
	}
	module, ok := durableValue.(*starlarkstruct.Module)
	if !ok {
		t.Fatalf("durable module type = %T, want *starlarkstruct.Module", durableValue)
	}
	if _, ok := module.Members["spoken_language"]; !ok {
		keys := make([]string, 0, len(module.Members))
		for key := range module.Members {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		t.Fatalf("durable.spoken_language missing from predeclared durable module; members=%v", keys)
	}
}

func TestReadPathRangesRejectsZeroAndReversedRanges(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("alpha\nbeta\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := newScriptExecutorForWorkspace(t, dir)

	if _, err := exec.readPathRanges("sample.txt", []starlarkFSReadRange{{StartLine: -3, EndLine: -1}}); err == nil || !strings.Contains(err.Error(), "resolves before the start of file") {
		t.Fatalf("err = %v, want resolves-before-start validation error", err)
	}
	if _, err := exec.readPathRanges("sample.txt", []starlarkFSReadRange{{StartLine: 2, EndLine: 1}}); err == nil || !strings.Contains(err.Error(), "end_line must be >= start_line") {
		t.Fatalf("err = %v, want reversed-range validation error", err)
	}
}

func TestMatchContextRejectsNegativeWindow(t *testing.T) {
	exec := &scriptExecutor{}
	if _, err := exec.matchContext("sample.txt", starlark.String("target"), -1, 0, 20); err == nil || !strings.Contains(err.Error(), "before must be >= 0") {
		t.Fatalf("err = %v, want before validation error", err)
	}
}

func TestMatchContextHonorsMaxMatches(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	content := "target\na\ntarget\nb\ntarget\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := newScriptExecutorForWorkspace(t, dir)

	matches, err := exec.matchContext("sample.txt", starlark.String("target"), 0, 0, 2)
	if err != nil {
		t.Fatalf("matchContext: %v", err)
	}
	if got := len(matches); got != 2 {
		t.Fatalf("len(matches) = %d, want 2", got)
	}
}
