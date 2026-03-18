package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

func TestHandleAction_ScriptPrintsIntoActionProgressDisplay(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	filePath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(filePath, []byte("hello from script"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("text = fs.read_text(\"note.txt\")\nprint(text)")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var found bool
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && strings.Contains(p.Display, "hello from script") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected script print output in action progress display, events=%#v", evts)
	}
}

func TestHandleAction_ScriptCodeReplaceWritesFileWithDefaultWorkspaceWriteScope(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "todo.txt")
	if err := os.WriteFile(filePath, []byte("TODO"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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

	script := "text = fs.read_text(\"todo.txt\")\nif \"TODO\" in text:\n    code.replace(path=\"todo.txt\", old=\"TODO\", new=\"DONE\")"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "DONE\n" && string(data) != "DONE" {
		t.Fatalf("file content = %q, want DONE", string(data))
	}
}

func TestHandleAction_ScriptImmediateQuotaFailureDropsQueuedNoneCommands(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	filePath := filepath.Join(dir, "todo.txt")
	if err := os.WriteFile(filePath, []byte("TODO"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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

	script := "for i in range(24):\n    fs.exists(path=\"todo.txt\")\ncode.replace(path=\"todo.txt\", old=\"TODO\", new=\"DONE\")\nfs.exists(path=\"todo.txt\")"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "TODO" {
		t.Fatalf("file content = %q, want queued code.replace to be dropped", string(data))
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var failure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			failure = p.Summary
		}
	}
	if !strings.Contains(failure, "fs.exists: fs library quota exceeded") {
		t.Fatalf("expected fs quota failure, got %q", failure)
	}
}

func TestHandleAction_ScriptTermQuotaDropsQueuedTerminalCommands(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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

	script := "term.run(content=\"Write-Output first\", terminal_type=\"powershell.exe\")\nterm.run(content=\"Write-Output second\", terminal_type=\"powershell.exe\")"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var failure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindTerminal) {
			t.Fatalf("expected queued terminal commands to be dropped before dispatch, got terminal progress %#v", p)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			failure = p.Summary
		}
	}
	if !strings.Contains(failure, "term.run: term library quota exceeded") {
		t.Fatalf("expected term quota failure, got %q", failure)
	}
}

func TestHandleAction_ScriptCodeApplyPatchWritesFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "todo.txt")
	if err := os.WriteFile(filePath, []byte("TODO\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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

	script := "code.apply_patch(content=\"*** Begin Patch\\n*** Update File: todo.txt\\n@@\\n-TODO\\n+DONE\\n*** End Patch\")"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "DONE\n" {
		t.Fatalf("file content = %q, want DONE\\n", string(data))
	}
}

func TestHandleAction_ScriptCodeApplyPatchPreservesRawTripleQuotedContent(t *testing.T) {
	dir := t.TempDir()

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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

	script := "code.apply_patch(content=\"\"\"*** Begin Patch\n*** Add File: test/a.txt\n+alpha\n+TODO filesystem alpha\n+beta\n*** Add File: test/b.txt\n+hello\n+filesystem TODO beta\n+world\n*** Add File: test/c.txt\n+123\n+456\n+filesystem 789\n*** End Patch\"\"\")\n\nfs.pin(path=\"test/a.txt\", start_line=1, line_count=20)\nfs.pin(path=\"test/b.txt\", start_line=1, line_count=20)"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	cases := map[string]string{
		"test/a.txt": "alpha\nTODO filesystem alpha\nbeta\n",
		"test/b.txt": "hello\nfilesystem TODO beta\nworld\n",
		"test/c.txt": "123\n456\nfilesystem 789\n",
	}
	for rel, want := range cases {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", rel, err)
		}
		if string(data) != want {
			t.Fatalf("%s = %q, want %q", rel, string(data), want)
		}
	}
}

func TestHandleAction_ScriptCodeReplaceReportsRelativePathForVCSDeniedWrite(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	filePath := filepath.Join(dir, ".git", "config")
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filePath, []byte("TODO"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("code.replace(path=\".git/config\", old=\"TODO\", new=\"DONE\")")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var failure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			failure = p.Summary
		}
	}
	if !strings.Contains(failure, ".git/config") {
		t.Fatalf("expected relative target path in failure, got %q", failure)
	}
	if !strings.Contains(failure, "write access denied by scope") {
		t.Fatalf("expected scope denial in failure, got %q", failure)
	}
}

func TestHandleAction_ScriptControlStopRejectsNonChildTarget(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	parentID, err := rt.CreateTask(context.Background(), "parent", nil)
	if err != nil {
		t.Fatalf("CreateTask(parent): %v", err)
	}
	childID, err := rt.CreateChildTask(context.Background(), parentID, "child", nil, false)
	if err != nil {
		t.Fatalf("CreateChildTask(child): %v", err)
	}
	otherID, err := rt.CreateTask(context.Background(), "other", nil)
	if err != nil {
		t.Fatalf("CreateTask(other): %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), parentID)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	script := fmt.Sprintf("control.stop(target_task_id=%d, reason=\"stop\")", otherID)
	if err := rt.HandleAction(context.Background(), aid, parentID, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var failure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindStop) && p.Status == "errored" {
			failure = p.Summary
		}
	}
	if !strings.Contains(failure, "is not a direct child of task") {
		t.Fatalf("expected direct child failure, got %q", failure)
	}
	if taskState, ok := rt.TaskByID(childID); !ok || taskState.Status == "aborted" {
		t.Fatalf("child task should remain unaffected, got %+v ok=%v", taskState, ok)
	}
	if taskState, ok := rt.TaskByID(otherID); !ok || taskState.Status == "aborted" {
		t.Fatalf("other task should remain unaffected, got %+v ok=%v", taskState, ok)
	}
}

func TestHandleAction_ScriptGlobMatchesNestedGoFiles(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	paths := []string{
		filepath.Join(dir, "internal", "nox", "agent", "prompt.go"),
		filepath.Join(dir, "internal", "nox", "runtime", "runtime.go"),
	}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte("package test\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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

	script := "files = fs.glob(\"internal/nox/**/*.go\")\nprint(\"matched\", len(files), \"files\")\nfor path in files:\n    print(path)"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	var display string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) {
			display = p.Display
		}
	}
	if !strings.Contains(display, "matched 2 files") {
		t.Fatalf("expected recursive glob count in display, got %q", display)
	}
	if !strings.Contains(display, "internal/nox/agent/prompt.go") {
		t.Fatalf("expected recursive glob path in display, got %q", display)
	}
	if !strings.Contains(display, "internal/nox/runtime/runtime.go") {
		t.Fatalf("expected recursive glob path in display, got %q", display)
	}
}

func TestHandleAction_ScriptPinUpdatesPinnedSnapshots(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(filePath, []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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

	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("fs.pin(path=\"note.txt\", start_line=1, line_count=2)")); err != nil {
		t.Fatalf("HandleAction(pin): %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		snap, ok := rt.AgentLocalContextSnapshot(aid)
		if ok && len(snap.ActionSnapshots) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	snap, ok := rt.AgentLocalContextSnapshot(aid)
	if !ok {
		t.Fatalf("agent %d not found", aid)
	}
	if len(snap.ActionSnapshots) != 1 {
		t.Fatalf("expected one pinned snapshot, got %#v", snap.ActionSnapshots)
	}
}

func TestHandleAction_ScriptAllowsWhitelistedOfficialModules(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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

	script := "load(\"math\", \"math\")\nload(\"json\", \"json\")\nload(\"regex\", \"regex\")\nprint(math.ceil(1.2), json.encode({\"a\": 1}), regex.find(\"file[a-z]+\", \"filesystem\"))"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var display string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) {
			display = p.Display
		}
	}
	if !strings.Contains(display, `2 {"a":1} filesystem`) {
		t.Fatalf("expected whitelisted module output in display, got %q", display)
	}
}

func TestHandleAction_ScriptRejectsNonWhitelistedLoadModule(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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

	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("load(\"time\", \"time\")")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var failure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			failure = p.Summary
		}
	}
	if !strings.Contains(failure, `allowed modules: math, json, regex`) {
		t.Fatalf("expected non-whitelisted load failure, got %q", failure)
	}
}

func TestHandleAction_ScriptReadTextDecodesGBKToUTF8(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	data, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), []byte("你好\r\n第二行\r\n"))
	if err != nil {
		t.Fatalf("GBK encode: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy.txt"), data, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, ProjectRoot: dir})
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("print(fs.read_text(\"legacy.txt\"))")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var display string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) {
			display = p.Display
		}
	}
	if !strings.Contains(display, "你好") || !strings.Contains(display, "第二行") {
		t.Fatalf("expected UTF-8 decoded text in display, got %q", display)
	}
}

func TestHandleAction_ScriptCodeReplacePreservesGBKEncoding(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "legacy.txt")
	data, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), []byte("你好\r\n旧行\r\n"))
	if err != nil {
		t.Fatalf("GBK encode: %v", err)
	}
	if err := os.WriteFile(filePath, data, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("code.replace(path=\"legacy.txt\", old=\"旧行\", new=\"新行\")")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	updated, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	decoded, err := tool.DecodeTextBytes(updated)
	if err != nil {
		t.Fatalf("DecodeTextBytes: %v", err)
	}
	if decoded.Encoding != tool.TextEncoding("gbk") {
		t.Fatalf("encoding = %q, want gbk", decoded.Encoding)
	}
	if decoded.Text != "你好\r\n新行\r\n" {
		t.Fatalf("decoded text = %q", decoded.Text)
	}
}

func TestHandleAction_ScriptCodeReplacePreservesUTF16LEBOMEncoding(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "legacy.txt")
	data, _, err := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder(), []byte("old\r\nkeep\r\n"))
	if err != nil {
		t.Fatalf("UTF16 encode: %v", err)
	}
	if err := os.WriteFile(filePath, data, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("code.replace(path=\"legacy.txt\", old=\"old\", new=\"new\")")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	updated, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	decoded, err := tool.DecodeTextBytes(updated)
	if err != nil {
		t.Fatalf("DecodeTextBytes: %v", err)
	}
	if decoded.Encoding != tool.TextEncoding("utf-16le-bom") {
		t.Fatalf("encoding = %q, want utf-16le-bom", decoded.Encoding)
	}
	if decoded.Text != "new\r\nkeep\r\n" {
		t.Fatalf("decoded text = %q", decoded.Text)
	}
}

func TestHandleAction_ScriptCodeTranscodeRewritesFileToRequestedEncoding(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(filePath, []byte("hello\r\nworld\r\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{ProjectRoot: dir})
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("code.transcode(path=\"note.txt\", encoding=\"utf-16le-bom\")")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	updated, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	decoded, err := tool.DecodeTextBytes(updated)
	if err != nil {
		t.Fatalf("DecodeTextBytes: %v", err)
	}
	if decoded.Encoding != tool.TextEncoding("utf-16le-bom") {
		t.Fatalf("encoding = %q, want utf-16le-bom", decoded.Encoding)
	}
	if decoded.Text != "hello\r\nworld\r\n" {
		t.Fatalf("decoded text = %q", decoded.Text)
	}
}
