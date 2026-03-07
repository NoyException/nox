package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
)

func TestNewWithConfig_RegistersFilesystemTool(t *testing.T) {
	rt, err := NewWithConfig(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	spec, ok := rt.tools.GetSpec("filesystem")
	if !ok {
		t.Fatal("expected filesystem tool to be registered")
	}
	if len(spec.Methods) != 3 {
		t.Fatalf("expected 3 filesystem methods, got %d", len(spec.Methods))
	}
	if spec.Methods[0].Name != "list" {
		t.Fatalf("expected first method to be list, got %q", spec.Methods[0].Name)
	}
	if spec.Methods[1].Name != "read_range" {
		t.Fatalf("expected second method to be read_range, got %q", spec.Methods[1].Name)
	}
	if spec.Methods[2].Name != "search" {
		t.Fatalf("expected third method to be search, got %q", spec.Methods[2].Name)
	}
}

func TestNewWithConfig_DefaultsProjectRootToWorkingDirectory(t *testing.T) {
	wd, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	rt, err := NewWithConfig(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()
	if rt.ProjectRoot() != wd {
		t.Fatalf("project root = %q, want %q", rt.ProjectRoot(), wd)
	}
}

func TestCreateTask_DefaultScopeUsesProjectRootReadonly(t *testing.T) {
	dir := t.TempDir()
	rt, err := NewWithConfig(Config{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	tsk, ok := rt.store.Graph.Get(tid)
	if !ok {
		t.Fatal("expected task in graph")
	}
	if len(tsk.Scope.Paths) != 1 || tsk.Scope.Paths[0] != dir {
		t.Fatalf("scope paths = %#v, want [%q]", tsk.Scope.Paths, dir)
	}
	if tsk.Scope.Perms != "ro" {
		t.Fatalf("scope perms = %q, want ro", tsk.Scope.Perms)
	}
}

func TestHandleAction_FilesystemListUsesConfiguredProjectRoot(t *testing.T) {
	dir := t.TempDir()
	rt, err := NewWithConfig(Config{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.handleAction(context.Background(), aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "filesystem", Input: map[string]any{"method": "list", "path": "."}}}); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
}

func TestNewWithConfig_MockReplyUsesFilesystemList(t *testing.T) {
	rt, err := NewWithConfig(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	client, ok := rt.llms.Get(rt.llmDefaultProv)
	if !ok {
		t.Fatalf("expected default llm provider %q", rt.llmDefaultProv)
	}
	_, err = client.Complete(context.Background(), llm.Request{ID: "test", Model: rt.llmDefaultModel})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
}

func TestHandleAction_FilesystemListIsNotBlockedByNetworkDeny(t *testing.T) {
	dir := t.TempDir()
	rt, err := NewWithConfig(Config{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.handleAction(context.Background(), aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "filesystem", Input: map[string]any{"method": "list", "path": "."}}}); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
	tsk, ok := rt.store.Graph.Get(tid)
	if !ok {
		t.Fatal("expected task in graph")
	}
	if tsk.Status == "blocked" {
		t.Fatalf("filesystem tool should not be blocked by network deny")
	}
}

func TestRuntimeExecTool_EmitsToolResultSummary(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	rt, err := NewWithConfig(Config{LogPath: logPath, ProjectRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.handleAction(context.Background(), aid, tid, llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "filesystem", Input: map[string]any{"method": "list", "path": "."}}}); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var hasSummary, hasEnd bool
	for _, e := range evts {
		switch e.Type {
		case event.TypeActionResult:
			var p event.ActionResultPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal action_result: %v", err)
			}
			if strings.Contains(p.Summary, `filesystem.list "."`) {
				hasSummary = true
			}
		case event.TypeActionEnd:
			hasEnd = true
		}
	}
	if !hasSummary {
		t.Fatal("expected action_result event with filesystem summary")
	}
	if !hasEnd {
		t.Fatal("expected action_end event")
	}
}
