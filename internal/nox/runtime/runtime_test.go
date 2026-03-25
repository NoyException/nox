package runtime_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	runtimepkg "github.com/nox/internal/nox/runtime"
)

func TestNewWithConfig_RequiresExternalToolRegistry(t *testing.T) {
	_, err := runtimepkg.NewWithConfig(runtimepkg.Config{
		Global: noxconfig.DefaultGlobal(),
		Agent:  noxconfig.Agent{WorkspaceRoot: t.TempDir()},
	}, runtimepkg.Deps{})
	if err == nil {
		t.Fatal("expected NewWithConfig to require external tool registry")
	}
	if !strings.Contains(err.Error(), "tool registry is nil") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNewWithConfig_RegistersFilesystemTool(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	spec, ok := rt.ToolSpec("filesystem")
	if !ok {
		t.Fatal("expected filesystem tool to be registered")
	}
	if len(spec.Methods) != 3 {
		t.Fatalf("expected 3 filesystem methods, got %d", len(spec.Methods))
	}
	if spec.Methods[0].Name != "list" {
		t.Fatalf("expected first method to be list, got %q", spec.Methods[0].Name)
	}
	if spec.Methods[1].Name != "pin" {
		t.Fatalf("expected second method to be pin, got %q", spec.Methods[1].Name)
	}
	if spec.Methods[2].Name != "search" {
		t.Fatalf("expected third method to be search, got %q", spec.Methods[2].Name)
	}
}

func TestNewWithConfig_DefaultsWorkspaceRootToWorkingDirectory(t *testing.T) {
	wd, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()
	if rt.WorkspaceRoot() != wd {
		t.Fatalf("workspace root = %q, want %q", rt.WorkspaceRoot(), wd)
	}
}

func TestNewWithConfig_DefaultsHistoryCompressionBudgets(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	if got := rt.HistoryCompressionTriggerTokenBudget(); got != 192000 {
		t.Fatalf("history compression trigger token budget = %d, want 192000", got)
	}
	if got := rt.HistoryCompressionTargetTokenBudget(); got != 20000 {
		t.Fatalf("history compression target token budget = %d, want 20000", got)
	}
}

func TestNewWithConfig_AllowsOverridingHistoryCompressionBudgets(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{
		HistoryCompressionTriggerTokenBudget: 12345,
		HistoryCompressionTargetTokenBudget:  4321,
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	if got := rt.HistoryCompressionTriggerTokenBudget(); got != 12345 {
		t.Fatalf("history compression trigger token budget = %d, want 12345", got)
	}
	if got := rt.HistoryCompressionTargetTokenBudget(); got != 4321 {
		t.Fatalf("history compression target token budget = %d, want 4321", got)
	}
}

func TestCreateSession_DefaultScopeUsesWorkspaceRootWritable(t *testing.T) {
	dir := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	tsk, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatal("expected session in graph")
	}
	if len(tsk.Scope.Paths) != 1 || tsk.Scope.Paths[0] != dir {
		t.Fatalf("scope paths = %#v, want [%q]", tsk.Scope.Paths, dir)
	}
	if tsk.Scope.Perms != "rw" {
		t.Fatalf("scope perms = %q, want rw", tsk.Scope.Perms)
	}
}

func TestHandleAction_FilesystemListUsesConfiguredWorkspaceRoot(t *testing.T) {
	dir := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewFilesystemAction(action.FilesystemPayload{Method: "list", Path: "."})); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
}

func TestNewWithConfig_MockReplyUsesFilesystemList(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	client, ok := rt.LLMClient(rt.DefaultLLMProvider())
	if !ok {
		t.Fatalf("expected default llm provider %q", rt.DefaultLLMProvider())
	}
	_, err = client.Complete(context.Background(), llm.Request{ID: "test", Model: rt.DefaultLLMModel()})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
}

func TestHandleAction_FilesystemListIsNotBlockedByNetworkDeny(t *testing.T) {
	dir := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewFilesystemAction(action.FilesystemPayload{Method: "list", Path: "."})); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
	tsk, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatal("expected session in graph")
	}
	if tsk.Status == "blocked" {
		t.Fatalf("filesystem tool should not be blocked by network deny")
	}
}

func TestRuntimeExecTool_EmitsToolResultSummary(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewFilesystemAction(action.FilesystemPayload{Method: "list", Path: "."})); err != nil {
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
		case event.TypeActionProgress:
			var p event.ActionProgressPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal action_progress: %v", err)
			}
			if strings.Contains(p.Summary, `filesystem.list "."`) {
				hasSummary = true
			}
		case event.TypeActionEnd:
			hasEnd = true
		}
	}
	if !hasSummary {
		t.Fatal("expected action_progress event with filesystem summary")
	}
	if !hasEnd {
		t.Fatal("expected action_end event")
	}
}
