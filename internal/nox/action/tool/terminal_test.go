package tool

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTerminalApprovalForExecSkipsApprovalWhenWhitelistLeafMatches(t *testing.T) {
	term := NewTerminalForRuntimeWithSafeExecPrefixes(nil, &TerminalCommandWhitelist{
		Children: map[string]*TerminalCommandWhitelist{
			"go": {
				Children: map[string]*TerminalCommandWhitelist{
					"test": {Leaf: true},
				},
			},
		},
	})

	approval := term.ApprovalFor("exec", map[string]any{
		"operation": "exec",
		"cmd":       "go",
		"args":      []string{"test", "./..."},
	}, nil)
	if approval.Required {
		t.Fatalf("expected safe exec prefix leaf to skip approval, got %+v", approval)
	}
	if !strings.Contains(approval.Reason, "go test") {
		t.Fatalf("expected matched prefix in reason, got %+v", approval)
	}
}

func TestTerminalApprovalForExecRequiresApprovalUntilWhitelistLeaf(t *testing.T) {
	term := NewTerminalForRuntimeWithSafeExecPrefixes(nil, &TerminalCommandWhitelist{
		Children: map[string]*TerminalCommandWhitelist{
			"go": {
				Children: map[string]*TerminalCommandWhitelist{
					"test": {Leaf: true},
				},
			},
		},
	})

	approval := term.ApprovalFor("exec", map[string]any{
		"operation": "exec",
		"cmd":       "go",
		"args":      []string{"tool"},
	}, nil)
	if !approval.Required {
		t.Fatalf("expected non-leaf prefix to keep approval, got %+v", approval)
	}
	if !strings.Contains(approval.Reason, "direct user approval") {
		t.Fatalf("expected dangerous approval reason, got %+v", approval)
	}
}

func TestTerminalCreatesSessionReturnsPIDWithoutCreationDelta(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)
	var deltas []string
	res, err := term.Run(context.Background(), Request{ID: "term-1", Name: "terminal", Input: map[string]any{"terminal_type": "powershell.exe", "content": "Write-Output ready"}}, func(delta string) {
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
	if !strings.Contains(res.Summary, fmt.Sprintf("pid=%d", pid)) {
		t.Fatalf("summary = %q, want pid", res.Summary)
	}
	meta, ok := res.Output["meta"].(map[string]any)
	if !ok {
		t.Fatalf("meta = %#v, want map", res.Output["meta"])
	}
	if got, _ := meta["pid"].(int); got != pid {
		t.Fatalf("meta.pid = %#v, want %d", meta["pid"], pid)
	}
	if got, _ := meta["terminal_type"].(string); strings.TrimSpace(got) == "" {
		t.Fatalf("meta.terminal_type = %#v, want non-empty string", meta["terminal_type"])
	}
	if content, _ := res.Output["content"].(string); strings.TrimSpace(content) == "" {
		t.Fatalf("content = %q, want non-empty readable render content", content)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "[sent] > Write-Output ready") {
		t.Fatalf("display = %q, want sent command event", display)
	}
	if !strings.Contains(display, "[status]") {
		t.Fatalf("display = %q, want status line", display)
	}
}

func TestTerminalSendWritesIntoExistingSession(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)
	_, err := term.Run(context.Background(), Request{ID: "term-2", Name: "terminal", Input: map[string]any{"terminal_type": "powershell.exe", "content": "Write-Output boot"}}, nil)
	if err != nil {
		t.Fatalf("create terminal: %v", err)
	}
	pid := mgr.(*terminalManager).firstPID()
	if pid <= 0 {
		t.Fatalf("expected active terminal pid, got %d", pid)
	}
	res, err := term.Run(context.Background(), Request{ID: "send-1", Name: "terminal", Input: map[string]any{"pid": float64(pid), "content": "Write-Output ready"}}, nil)
	if err != nil {
		t.Fatalf("terminal send: %v", err)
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
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "[sent] > Write-Output ready") {
		t.Fatalf("display = %q, want send command event", display)
	}
	if !strings.Contains(display, "[status]") {
		t.Fatalf("display = %q, want status line", display)
	}
}

func TestTerminalUpdateMarksCommandCompletedWhileSessionStaysAlive(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)

	state, err := term.Start(context.Background(), StartRequest{
		ActionID: 1,
		Name:     "terminal",
		Input: map[string]any{
			"terminal_type": "powershell.exe",
			"content":       "Write-Output ready",
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	pid, _ := numberToInt(state.Snapshot["pid"])
	if pid <= 0 {
		t.Fatalf("pid = %#v, want positive int", state.Snapshot["pid"])
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state, err = term.Update(context.Background(), state, ControlRequest{ActionID: 1})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if state.Status == StatusCompleted {
			if !mgr.(*terminalManager).hasSession(pid) {
				t.Fatalf("terminal session pid=%d should stay alive after command completion", pid)
			}
			rendered, err := term.Render(state)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if !strings.Contains(rendered.Display, "[status] completed") {
				t.Fatalf("display = %q, want completed status", rendered.Display)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}

	t.Fatalf("expected terminal action to complete while session stayed alive, got status=%s snapshot=%#v", state.Status, state.Snapshot)
}

func TestTerminalRenderExitedSessionShowsCompleted(t *testing.T) {
	term := NewTerminalForRuntime(nil)
	rendered, err := term.Render(State{
		ActionID:  1,
		Name:      "terminal",
		RenderKey: "terminal:42",
		Status:    StatusCompleted,
		Summary:   "terminal pid=42 exited",
		Snapshot: map[string]any{
			"pid":           42,
			"running":       false,
			"exited":        true,
			"terminal_type": "powershell.exe",
			"recent_lines":  []string{"[sent] > go test ./...", "[received] < ok"},
		},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(rendered.Display, "[status] completed") {
		t.Fatalf("display = %q, want completed status", rendered.Display)
	}
	if strings.Contains(rendered.Display, "[status] unknown") {
		t.Fatalf("display = %q, should not be unknown", rendered.Display)
	}
}

func TestTerminalExecReturnsStructuredOutput(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)

	envName := "NOX_TERM_EXEC_TEST"
	envValue := "ready"
	if err := os.Setenv(envName, envValue); err != nil {
		t.Fatalf("Setenv: %v", err)
	}

	terminalType, cmd, args, allowlist := terminalExecFixture(t, `Write-Output ("OUT:" + $env:NOX_TERM_EXEC_TEST); [Console]::Error.WriteLine("ERR"); exit 7`, `printf 'OUT:%s\n' "$NOX_TERM_EXEC_TEST"; printf 'ERR\n' 1>&2; exit 7`, envName)
	res, err := term.Run(context.Background(), Request{
		ID:        "term-exec-1",
		Name:      "terminal",
		TimeoutMS: 2_000,
		Input: map[string]any{
			"terminal_type": terminalType,
			"operation":     "exec",
			"cmd":           cmd,
			"args":          args,
			"cwd":           t.TempDir(),
			"env_allowlist": allowlist,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok result, got %s", res.Error)
	}
	if got, _ := res.Output["exit_code"].(int); got != 7 {
		t.Fatalf("exit_code = %#v, want 7", res.Output["exit_code"])
	}
	if got, _ := res.Output["stdout"].(string); got != "OUT:"+envValue {
		t.Fatalf("stdout = %#v, want %q", res.Output["stdout"], "OUT:"+envValue)
	}
	if got, _ := res.Output["stderr"].(string); got != "ERR" {
		t.Fatalf("stderr = %#v, want %q", res.Output["stderr"], "ERR")
	}
	if got, _ := res.Output["timed_out"].(bool); got {
		t.Fatalf("timed_out = %#v, want false", res.Output["timed_out"])
	}
	if got, _ := res.Output["terminal_type"].(string); got != terminalType {
		t.Fatalf("terminal_type = %#v, want %q", res.Output["terminal_type"], terminalType)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "[terminal_type] "+terminalType) || !strings.Contains(display, "stdout:") || !strings.Contains(display, "stderr:") || !strings.Contains(display, "exit_code=7") {
		t.Fatalf("display = %q, want structured exec render", display)
	}
}

func TestTerminalExecTimeoutReturnsStructuredTimeout(t *testing.T) {
	mgr := NewTerminalManagerForRuntime()
	defer CloseAllTerminalsForRuntime(mgr)
	term := NewTerminalForRuntime(mgr)

	terminalType, cmd, args, allowlist := terminalExecFixture(t, "Start-Sleep -Milliseconds 500; Write-Output done", "sleep 0.5; printf 'done\\n'", "")
	res, err := term.Run(context.Background(), Request{
		ID:        "term-exec-timeout",
		Name:      "terminal",
		TimeoutMS: 100,
		Input: map[string]any{
			"terminal_type": terminalType,
			"operation":     "exec",
			"cmd":           cmd,
			"args":          args,
			"cwd":           t.TempDir(),
			"env_allowlist": allowlist,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected timeout to return structured completed result, got %s", res.Error)
	}
	if got, _ := res.Output["timed_out"].(bool); !got {
		t.Fatalf("timed_out = %#v, want true", res.Output["timed_out"])
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "[status] timed out") {
		t.Fatalf("display = %q, want timed out status", display)
	}
}

func TestRenderTerminalExecStripsTerminalControlSequences(t *testing.T) {
	rendered := renderTerminalExec(State{
		ActionID:  11,
		RenderKey: "terminal_exec:11",
		Result: map[string]any{
			"terminal_type": "powershell.exe",
			"stdout":        "\x1b[31mFAIL\x1b[0m",
			"stderr":        "warn\x1b]0;title\x07",
			"exit_code":     1,
			"timed_out":     false,
		},
	})
	if strings.ContainsRune(rendered.Display, '\x1b') {
		t.Fatalf("display contains raw escape bytes: %q", rendered.Display)
	}
	if !strings.Contains(rendered.Display, "FAIL") || !strings.Contains(rendered.Display, "warn") {
		t.Fatalf("display = %q, want sanitized stdout/stderr text", rendered.Display)
	}
	gotStdout, _ := rendered.Output["stdout"].(string)
	if gotStdout != "FAIL" {
		t.Fatalf("stdout = %q, want %q", gotStdout, "FAIL")
	}
	gotStderr, _ := rendered.Output["stderr"].(string)
	if gotStderr != "warn" {
		t.Fatalf("stderr = %q, want %q", gotStderr, "warn")
	}
}

func TestFormatTerminalHistoryLineStripsTerminalControlSequences(t *testing.T) {
	got := formatTerminalHistoryLine(terminalHistoryLine{Source: "stdout", Text: "ok\x1b[2Jdone"})
	if strings.ContainsRune(got, '\x1b') {
		t.Fatalf("history line contains raw escape bytes: %q", got)
	}
	if !strings.Contains(got, "okdone") {
		t.Fatalf("history line = %q, want sanitized output", got)
	}
}

func terminalExecFixture(t *testing.T, windowsScript, posixScript, envName string) (terminalType string, cmd string, args []string, allowlist []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		terminalType = "powershell.exe"
		cmd = "powershell.exe"
		args = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", windowsScript}
		allowlist = []string{"SystemRoot", "ComSpec", "PATH", "PATHEXT", "TMP", "TEMP"}
		if strings.TrimSpace(envName) != "" {
			allowlist = append(allowlist, envName)
		}
		return terminalType, cmd, args, allowlist
	}
	terminalType = "/bin/sh"
	cmd = "/bin/sh"
	args = []string{"-lc", posixScript}
	allowlist = []string{"PATH", "HOME", "TMPDIR"}
	if strings.TrimSpace(envName) != "" {
		allowlist = append(allowlist, envName)
	}
	return terminalType, cmd, args, allowlist
}
