package dispatch

import (
	"os"
	"path/filepath"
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
	t.Cleanup(func() { _ = rt.Close() })

	return &scriptExecutor{
		engine: &DefaultEngine{rt: rt},
	}
}

func TestReadLinesSelectionAllowsTwoThousandLines(t *testing.T) {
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

	start := 1
	end := 2100
	lines, err := exec.readLinesSelection("sample.txt", &start, &end)
	if err != nil {
		t.Fatalf("readLinesSelection: %v", err)
	}
	if got := len(lines); got != 2000 {
		t.Fatalf("len(lines) = %d, want 2000", got)
	}
	if got := lines[0].Line; got != 1 {
		t.Fatalf("first line = %d, want 1", got)
	}
	if got := lines[len(lines)-1].Line; got != 2000 {
		t.Fatalf("last line = %d, want 2000", got)
	}
}

func TestSearchContextReturnsNeighborLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	content := "alpha\nbeta target\ncharlie\ndelta target\necho\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := newScriptExecutorForWorkspace(t, dir)

	matches, err := exec.searchContext("sample.txt", starlark.String("target"), 1, 1)
	if err != nil {
		t.Fatalf("searchContext: %v", err)
	}
	if got := len(matches); got != 2 {
		t.Fatalf("len(matches) = %d, want 2", got)
	}
	if got := matches[0].Line; got != 2 {
		t.Fatalf("first match line = %d, want 2", got)
	}
	if got := len(matches[0].Context); got != 3 {
		t.Fatalf("first context line count = %d, want 3", got)
	}
	if got := matches[0].Context[0].Line; got != 1 {
		t.Fatalf("first context first line number = %d, want 1", got)
	}
	if got := matches[0].Context[0].Text; got != "alpha" {
		t.Fatalf("first context first line = %q, want %q", got, "alpha")
	}
	if got := matches[0].Context[2].Text; got != "charlie" {
		t.Fatalf("first context last line = %q, want %q", got, "charlie")
	}
	if got := matches[1].Line; got != 4 {
		t.Fatalf("second match line = %d, want 4", got)
	}
	if got := matches[1].Context[0].Line; got != 3 {
		t.Fatalf("second context first line number = %d, want 3", got)
	}
	if got := matches[1].Context[0].Text; got != "charlie" {
		t.Fatalf("second context shared line = %q, want %q", got, "charlie")
	}
	if got := matches[1].Context[2].Text; got != "echo" {
		t.Fatalf("second context last line = %q, want %q", got, "echo")
	}
}

func TestPredeclaredFSIncludesSearchContext(t *testing.T) {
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
	if _, ok := module.Members["search_context"]; !ok {
		t.Fatalf("fs.search_context missing from predeclared fs module")
	}
}

func TestSearchContextRejectsNegativeWindow(t *testing.T) {
	exec := &scriptExecutor{}
	_, err := exec.searchContext("sample.txt", starlark.String("target"), -1, 0)
	if err == nil || !strings.Contains(err.Error(), "before must be >= 0") {
		t.Fatalf("err = %v, want before validation error", err)
	}
}
