package tool

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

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
	if !strings.Contains(display, "terminal_type: powershell.exe") {
		t.Fatalf("display = %q, want terminal_type header", display)
	}
	if !strings.Contains(display, fmt.Sprintf("pid: %d", pid)) {
		t.Fatalf("display = %q, want pid header", display)
	}
	if !strings.Contains(display, "content:\n```") {
		t.Fatalf("display = %q, want fenced content", display)
	}
	if !strings.Contains(display, "$ Write-Output ready") {
		t.Fatalf("display = %q, want executed command in history", display)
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
	if !strings.Contains(display, fmt.Sprintf("pid: %d", pid)) {
		t.Fatalf("display = %q, want pid header", display)
	}
	if !strings.Contains(display, "$ Write-Output ready") {
		t.Fatalf("display = %q, want send command in history", display)
	}
}
