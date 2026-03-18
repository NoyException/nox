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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("lines = fs.read_lines(path=\"note.txt\", end_line=10)\nprint(lines[0][\"text\"])")); err != nil {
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

func TestHandleAction_ScriptAllowsWhileLoopsInsideScriptBody(t *testing.T) {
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

	script := "i = 0\nwhile i < 3:\n    print(\"loop\", i)\n    i = i + 1"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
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
	if !strings.Contains(display, "loop 0") || !strings.Contains(display, "loop 1") || !strings.Contains(display, "loop 2") {
		t.Fatalf("expected while loop output in display, got %q", display)
	}
}

func TestHandleAction_ScriptQuotaLibraryReportsCurrentUsage(t *testing.T) {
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

	script := "print(\"quota-lib\", quota.limit(library=\"quota\"), quota.used(library=\"quota\"), quota.remaining(library=\"quota\"))\nprint(\"code-before\", quota.limit(library=\"code\"), quota.used(library=\"code\"), quota.remaining(library=\"code\"))\ncode.replace(path=\"todo.txt\", old=\"TODO\", new=\"DONE\")\nprint(\"code-after\", quota.limit(library=\"code\"), quota.used(library=\"code\"), quota.remaining(library=\"code\"))"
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

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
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
	if !strings.Contains(display, "quota-lib None 0 None") {
		t.Fatalf("expected unlimited quota library snapshot in display, got %q", display)
	}
	if !strings.Contains(display, "code-before 8 0 8") || !strings.Contains(display, "code-after 8 1 7") {
		t.Fatalf("expected code quota counters in display, got %q", display)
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

	script := "lines = fs.read_lines(path=\"todo.txt\", end_line=20)\nshould_replace = False\nfor item in lines:\n    if \"TODO\" in item[\"text\"]:\n        should_replace = True\nif should_replace:\n    code.replace(path=\"todo.txt\", old=\"TODO\", new=\"DONE\")"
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

func TestHandleAction_ScriptCodeApplyPatchInvalidDocumentFailsApplyPatchOnly(t *testing.T) {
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

	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("code.apply_patch(content=\"not a patch\")")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var scriptFailed bool
	var applyPatchFailure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			scriptFailed = true
		}
		if p.Kind == string(action.KindApplyPatch) && p.Status == "errored" {
			applyPatchFailure = p.Summary
		}
	}
	if scriptFailed {
		t.Fatalf("expected script to stay successful when apply_patch document is invalid")
	}
	if !strings.Contains(applyPatchFailure, "apply_patch") {
		t.Fatalf("expected apply_patch failure summary, got %q", applyPatchFailure)
	}
}

func TestHandleAction_ScriptCodeInsertAndReplaceComposeWithinOneTurn(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "todo.txt")
	if err := os.WriteFile(filePath, []byte("alpha\nTODO filesystem alpha\nbeta\n"), 0o644); err != nil {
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

	script := "code.insert_before(path=\"todo.txt\", pattern=\"alpha\", text=\"BEGIN\\n\")\ncode.insert_after(path=\"todo.txt\", pattern=matcher.exact(\"beta\"), text=\"\\nEND\")\ncode.replace_all(path=\"todo.txt\", old=\"TODO\", new=\"DONE\")"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	got := string(data)
	want := "BEGIN\nalpha\nDONE filesystem alpha\nbeta\nEND\n"
	if got != want {
		t.Fatalf("file content = %q, want %q", got, want)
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

	script := "code.apply_patch(content=\"\"\"\n*** Begin Patch\n*** Add File: test/a.txt\n+alpha\n+TODO filesystem alpha\n+beta\n*** Add File: test/b.txt\n+hello\n+filesystem TODO beta\n+world\n*** Add File: test/c.txt\n+123\n+456\n+filesystem 789\n*** End Patch\n\"\"\")\n\nfs.pin(path=\"test/a.txt\", start_line=1, line_count=20)\nfs.pin(path=\"test/b.txt\", start_line=1, line_count=20)"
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
	var scriptFailed bool
	var codeWriteFailure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			scriptFailed = true
		}
		if p.Kind == string(action.KindCodeWrite) && p.Status == "errored" {
			codeWriteFailure = p.Summary
		}
	}
	if scriptFailed {
		t.Fatalf("expected script to stay successful and code_write to fail separately, events=%#v", evts)
	}
	if !strings.Contains(codeWriteFailure, ".git/config") {
		t.Fatalf("expected relative target path in code_write failure, got %q", codeWriteFailure)
	}
	if !strings.Contains(codeWriteFailure, "write access denied by scope") {
		t.Fatalf("expected scope denial in code_write failure, got %q", codeWriteFailure)
	}
}

func TestHandleAction_ScriptCodeReplaceAllNotFoundFailsCodeWriteOnly(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	aPath := filepath.Join(dir, "a.txt")
	bPath := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(aPath, []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(a): %v", err)
	}
	if err := os.WriteFile(bPath, []byte("TODO\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(b): %v", err)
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

	script := "code.replace_all(path=\"a.txt\", old=\"TODO\", new=\"DONE\")\ncode.replace(path=\"b.txt\", old=\"TODO\", new=\"DONE\")"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	aData, err := os.ReadFile(aPath)
	if err != nil {
		t.Fatalf("ReadFile(a): %v", err)
	}
	if got := string(aData); got != "alpha\nbeta\n" {
		t.Fatalf("a.txt content = %q, want unchanged", got)
	}
	bData, err := os.ReadFile(bPath)
	if err != nil {
		t.Fatalf("ReadFile(b): %v", err)
	}
	if got := string(bData); got != "DONE\n" && got != "DONE" {
		t.Fatalf("b.txt content = %q, want DONE", got)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var scriptFailed bool
	var codeWriteFailure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			scriptFailed = true
		}
		if p.Kind == string(action.KindCodeWrite) && p.Status == "errored" {
			codeWriteFailure = p.Summary
		}
	}
	if scriptFailed {
		t.Fatalf("expected script to stay successful when replace_all misses")
	}
	if !strings.Contains(codeWriteFailure, "code.replace_all: old text not found in a.txt") {
		t.Fatalf("expected code_write failure for missing replace_all text, got %q", codeWriteFailure)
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
	var scriptFailed bool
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
			scriptFailed = true
		}
		if p.Kind == string(action.KindStop) && p.Status == "errored" {
			failure = p.Summary
		}
	}
	if scriptFailed {
		t.Fatalf("expected script to stay successful when stop action rejects target")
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

func TestHandleAction_ScriptListReturnsStructuredEntries(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	paths := map[string]string{
		"src/main.go":     "package main\n",
		"src/pkg/util.go": "package pkg\n",
		"src/README.md":   "# readme\n",
	}
	for rel, content := range paths {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", rel, err)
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

	script := "entries = fs.list(path=\"src\", recurse=False)\nfor entry in entries:\n    print(entry[\"path\"], entry[\"kind\"], entry[\"ext\"])"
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
	if !strings.Contains(display, "src/README.md file .md") || !strings.Contains(display, "src/main.go file .go") || !strings.Contains(display, "src/pkg dir") {
		t.Fatalf("expected structured fs.list output in display, got %q", display)
	}
	if strings.Contains(display, "src/pkg/util.go") {
		t.Fatalf("expected non-recursive fs.list to skip nested files, got %q", display)
	}
}

func TestHandleAction_ScriptSearchFindsMatchesWithContext(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	paths := map[string]string{
		"src/a.go": "alpha\nTODO: fix alpha\nomega\n",
		"src/b.go": "beta\nnoop\n",
	}
	for rel, content := range paths {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", rel, err)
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

	script := "matches = fs.search(path=\"src\", content=matcher.begin_with(\"TODO\"), filename=matcher.end_with(\".go\"), before=1, after=1)\nitem = matches[0]\nprint(item[\"path\"], item[\"line\"], item[\"before\"][0][\"text\"], item[\"text\"], item[\"after\"][0][\"text\"])"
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
	if !strings.Contains(display, "src/a.go 2 alpha TODO: fix alpha omega") {
		t.Fatalf("expected fs.search match with context in display, got %q", display)
	}
}

func TestHandleAction_ScriptReadLinesSupportsInclusiveAndOpenEndedBounds(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	filePath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(filePath, []byte("one\ntwo\nthree\nfour\n"), 0o644); err != nil {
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

	script := "head = fs.read_lines(path=\"note.txt\", start_line=None, end_line=1)\nmid = fs.read_lines(path=\"note.txt\", start_line=2, end_line=3)\ntail = fs.read_lines(path=\"note.txt\", start_line=4, end_line=None)\nprint(\"head\", head[0][\"line\"], head[0][\"text\"])\nfor item in mid:\n    print(\"mid\", item[\"line\"], item[\"text\"])\nprint(\"tail\", tail[0][\"line\"], tail[0][\"text\"])"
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
	if !strings.Contains(display, "head 1 one") || !strings.Contains(display, "mid 2 two") || !strings.Contains(display, "mid 3 three") || !strings.Contains(display, "tail 4 four") {
		t.Fatalf("expected fs.read_lines open-ended slice output in display, got %q", display)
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

func TestHandleAction_ScriptPinMissingFileFailsFilesystemOnly(t *testing.T) {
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

	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("fs.pin(path=\"missing.txt\", start_line=1, line_count=2)")); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var scriptFailed bool
	var filesystemFailure string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) && p.Status == "errored" {
			scriptFailed = true
		}
		if p.Kind == string(action.KindFilesystem) && p.Status == "errored" {
			filesystemFailure = p.Summary
		}
	}
	if scriptFailed {
		t.Fatalf("expected script to stay successful when fs.pin target is missing")
	}
	if filesystemFailure == "" {
		t.Fatalf("expected filesystem pin action to fail separately")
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

	script := "load(\"math\", \"math\")\nload(\"json\", \"json\")\nprint(math.ceil(1.2), json.encode({\"a\": 1}), matcher.regex(\"file[a-z]+\"))"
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
	if !strings.Contains(display, `2 {"a":1} matcher.regex("file[a-z]+")`) {
		t.Fatalf("expected whitelisted module output in display, got %q", display)
	}
}

func TestHandleAction_ScriptMatcherMatchesAndReplaceStrings(t *testing.T) {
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

	script := "print(matcher.matches(pattern=matcher.begin_with(\"TODO\"), text=\"TODO: fix\"), matcher.matches(pattern=\"fix\", text=\"TODO: fix\"))\nprint(matcher.replace(pattern=matcher.regex(\"TODO|FIXME\"), text=\"TODO and FIXME\", repl=\"DONE\"))"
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
	if !strings.Contains(display, "True True") || !strings.Contains(display, "DONE and DONE") {
		t.Fatalf("expected matcher.matches and matcher.replace output in display, got %q", display)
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
	if !strings.Contains(failure, `allowed modules: math, json`) {
		t.Fatalf("expected non-whitelisted load failure, got %q", failure)
	}
}

func TestHandleAction_ScriptReadLinesDecodesGBKToUTF8(t *testing.T) {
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
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction("for item in fs.read_lines(path=\"legacy.txt\", end_line=10):\n    print(item[\"text\"])")); err != nil {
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
