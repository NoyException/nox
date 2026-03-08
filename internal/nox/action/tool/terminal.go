package tool

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type terminalManager struct {
	mu       sync.RWMutex
	sessions map[int]*terminalSession
}

type terminalSession struct {
	pid    int
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	cancel context.CancelFunc
	once   sync.Once
}

func newTerminalManager() *terminalManager {
	return &terminalManager{sessions: map[int]*terminalSession{}}
}

func (m *terminalManager) create(ctx context.Context, req Request, logf func(delta string)) (Result, error) {
	_ = ctx
	cmdName, args := defaultTerminalCommand(req)
	cmdCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(cmdCtx, cmdName, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}

	pid := cmd.Process.Pid
	s := &terminalSession{pid: pid, cmd: cmd, stdin: stdin, cancel: cancel}
	m.mu.Lock()
	m.sessions[pid] = s
	m.mu.Unlock()

	go m.forwardPipe(pid, stdout, logf)
	go m.forwardPipe(pid, stderr, logf)
	go m.wait(pid, s)

	return Result{
		ID:      req.ID,
		Name:    req.Name,
		OK:      true,
		Summary: fmt.Sprintf("terminal created pid=%d shell=%s", pid, cmdName),
		Output: map[string]any{
			"pid":               pid,
			"interactive":       true,
			"auto_end":          false,
			"command":           cmdName,
			"args":              args,
			"approval_target":   "none",
			"terminal_types":    availableTerminalTypes(),
			"selected_terminal": cmdName,
		},
	}, nil
}

func (m *terminalManager) send(req Request, _ func(delta string)) (Result, error) {
	pid, ok := numberToInt(req.Input["pid"])
	if !ok || pid <= 0 {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "terminal_input.pid must be a positive integer"}, nil
	}
	text, _ := req.Input["text"].(string)
	if text == "" {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "terminal_input.text is required"}, nil
	}
	appendNewline := true
	if raw, exists := req.Input["append_newline"]; exists {
		if v, ok := raw.(bool); ok {
			appendNewline = v
		}
	}
	payload := text
	if appendNewline {
		payload += "\n"
	}

	m.mu.RLock()
	s := m.sessions[pid]
	m.mu.RUnlock()
	if s == nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: fmt.Sprintf("terminal session pid=%d not found", pid)}, nil
	}
	if _, err := io.WriteString(s.stdin, payload); err != nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: err.Error()}, nil
	}
	return Result{ID: req.ID, Name: req.Name, OK: true, Summary: fmt.Sprintf("terminal_input sent to pid=%d", pid), Output: map[string]any{"pid": pid, "bytes": len(payload), "text": text, "append_newline": appendNewline}}, nil
}

func (m *terminalManager) closeAll() {
	m.mu.RLock()
	sessions := make([]*terminalSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()
	for _, s := range sessions {
		m.kill(s.pid)
	}
}

func (m *terminalManager) kill(pid int) {
	m.mu.RLock()
	s := m.sessions[pid]
	m.mu.RUnlock()
	if s == nil {
		return
	}
	s.once.Do(func() {
		_ = s.stdin.Close()
		s.cancel()
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		m.mu.Lock()
		delete(m.sessions, pid)
		m.mu.Unlock()
	})
}

func (m *terminalManager) wait(pid int, s *terminalSession) {
	_ = s.cmd.Wait()
	s.once.Do(func() {
		_ = s.stdin.Close()
		s.cancel()
		m.mu.Lock()
		delete(m.sessions, pid)
		m.mu.Unlock()
	})
}

func (m *terminalManager) forwardPipe(pid int, r io.Reader, logf func(delta string)) {
	if logf == nil || r == nil {
		return
	}
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		logf(fmt.Sprintf("pid=%d %s", pid, line))
	}
}

func defaultTerminalCommand(req Request) (string, []string) {
	if runtime.GOOS == "windows" {
		base := "powershell.exe"
		args := []string{"-NoLogo", "-NoExit", "-Command", "-"}
		if shell, _ := req.Input["shell"].(string); strings.TrimSpace(shell) != "" {
			base = strings.TrimSpace(shell)
			if strings.EqualFold(base, "cmd") || strings.EqualFold(base, "cmd.exe") {
				args = []string{"/Q", "/K"}
			}
		}
		return base, args
	}
	return "/bin/sh", []string{"-i"}
}

func availableTerminalTypes() []string {
	var out []string
	switch runtime.GOOS {
	case "windows":
		out = []string{"powershell.exe", "cmd.exe"}
	case "darwin":
		out = []string{"/bin/zsh", "/bin/sh", "/bin/bash"}
	default:
		out = []string{"/bin/sh", "/bin/bash"}
	}
	sort.Strings(out)
	return out
}

func terminalTypeDescription() string {
	return "Available terminal types on this system: " + strings.Join(availableTerminalTypes(), ", ") + "."
}

func (m *terminalManager) sessionCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.sessions)
}

func (m *terminalManager) hasSession(pid int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.sessions[pid]
	return ok
}

func (m *terminalManager) firstPID() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for pid := range m.sessions {
		return pid
	}
	return 0
}

func terminalApprovalReason(input map[string]any) string {
	pid, _ := numberToInt(input["pid"])
	text, _ := input["text"].(string)
	text = strings.TrimSpace(text)
	if len(text) > 120 {
		text = text[:120] + "..."
	}
	return "dangerous terminal input requires direct user approval: pid=" + strconv.Itoa(pid) + " text=" + strconv.Quote(text)
}

func TerminalApprovalReasonForRuntime(input map[string]any) string {
	return terminalApprovalReason(input)
}
func NewTerminalManagerForRuntime() any { return newTerminalManager() }
func NewTerminalForRuntime(manager any) Executor {
	mgr, _ := manager.(*terminalManager)
	return Terminal{Manager: mgr}
}
func NewTerminalInputForRuntime(manager any) Executor {
	mgr, _ := manager.(*terminalManager)
	return TerminalInput{Manager: mgr}
}
func CloseAllTerminalsForRuntime(manager any) {
	mgr, _ := manager.(*terminalManager)
	if mgr != nil {
		mgr.closeAll()
	}
}

// Terminal creates a terminal session and returns immediately.
type Terminal struct{ Manager *terminalManager }

func (t Terminal) Spec() Spec {
	return Spec{
		Name:        "terminal",
		Description: "create a terminal session and return its pid.",
		Methods: []MethodSpec{{
			Name:        "create",
			Description: "Start a terminal process and return its pid in the tool result.",
			InputSchema: `{"shell":"powershell.exe"}`,
			Notes:       terminalTypeDescription(),
		}},
	}
}

func (t Terminal) Run(ctx context.Context, req Request, logf func(delta string)) (Result, error) {
	_ = ctx
	if t.Manager == nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "terminal manager is nil"}, nil
	}
	return t.Manager.create(ctx, req, logf)
}

// TerminalInput sends text to a terminal session and is always user-approved.
type TerminalInput struct{ Manager *terminalManager }

func (t TerminalInput) Spec() Spec {
	return Spec{
		Name:        "terminal_input",
		Description: "send input to an existing terminal session after direct user approval",
		Interactive: true,
		Dangerous:   true,
		Approval: ApprovalSpec{
			Required: true,
			Target:   "user",
			Reason:   "every terminal input request must be approved or rejected directly by the user",
		},
		Methods: []MethodSpec{{
			Name:        "send",
			Description: "Send text into the terminal identified by pid. Every request requires direct user approval.",
			InputSchema: `{"pid":1234,"text":"dir","append_newline":true}`,
			Notes:       "Dangerous interactive tool. Use only when the user has explicitly approved the exact input.",
		}},
	}
}

func (t TerminalInput) Run(ctx context.Context, req Request, logf func(delta string)) (Result, error) {
	_ = ctx
	if t.Manager == nil {
		return Result{ID: req.ID, Name: req.Name, OK: false, Error: "terminal manager is nil"}, nil
	}
	return t.Manager.send(req, logf)
}
