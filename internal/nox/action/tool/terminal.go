package tool

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
)

const terminalRenderMaxLines = 200

// TerminalCommandWhitelist is a prefix tree for structured term.exec command tokens.
// A leaf node means the matched prefix is considered safe and skips direct user approval.
type TerminalCommandWhitelist struct {
	Leaf     bool                                 `json:"leaf,omitempty"`
	Children map[string]*TerminalCommandWhitelist `json:"children,omitempty"`
}

func (w *TerminalCommandWhitelist) Match(tokens []string) ([]string, bool) {
	if w == nil || len(tokens) == 0 {
		return nil, false
	}
	node := w
	matched := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			return nil, false
		}
		next, ok := node.Children[token]
		if !ok || next == nil {
			return nil, false
		}
		matched = append(matched, token)
		node = next
		if node.Leaf {
			return append([]string(nil), matched...), true
		}
	}
	return nil, false
}

type terminalManager struct {
	mu       sync.RWMutex
	sessions map[int]*terminalSession
}

type terminalHistoryLine struct {
	Text   string
	Source string
}

type terminalSession struct {
	pid       int
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	cancel    context.CancelFunc
	createdAt time.Time
	closedAt  time.Time
	cmdName   string
	lastInput string
	lastLine  string
	lastErr   string
	history   []terminalHistoryLine
	markers   map[string]struct{}
	once      sync.Once
}

func newTerminalManager() *terminalManager {
	return &terminalManager{sessions: map[int]*terminalSession{}}
}

func (m *terminalManager) create(input map[string]any) (State, error) {
	cmdName, args := defaultTerminalCommand(input)
	cmdCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(cmdCtx, cmdName, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return State{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return State{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return State{}, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return State{}, err
	}

	pid := cmd.Process.Pid
	s := &terminalSession{
		pid:       pid,
		cmd:       cmd,
		stdin:     stdin,
		cancel:    cancel,
		createdAt: time.Now(),
		cmdName:   cmdName,
		markers:   map[string]struct{}{},
	}
	m.mu.Lock()
	m.sessions[pid] = s
	m.mu.Unlock()

	go m.forwardPipe(pid, stdout, false)
	go m.forwardPipe(pid, stderr, true)
	go m.wait(pid, s)

	state := State{
		Name:      "terminal",
		RenderKey: fmt.Sprintf("terminal:%d", pid),
		Status:    StatusRunning,
		Summary:   fmt.Sprintf("terminal pid=%d running", pid),
		Snapshot: map[string]any{
			"pid":             pid,
			"running":         true,
			"exited":          false,
			"terminal_type":   cmdName,
			"terminal_types":  availableTerminalTypes(),
			"created_at_unix": s.createdAt.UnixMilli(),
			"recent_lines":    []string{},
		},
		Result: map[string]any{
			"pid":            pid,
			"terminal_type":  cmdName,
			"terminal_types": availableTerminalTypes(),
		},
	}
	content, _ := input["content"].(string)
	content = strings.TrimSpace(content)
	if content != "" {
		sendInput := map[string]any{"pid": pid, "content": content}
		if marker := strings.TrimSpace(firstNonEmptyString(input["__action_marker"])); marker != "" {
			sendInput["__action_marker"] = marker
		}
		if _, _, err := m.send(sendInput); err != nil {
			state.Status = StatusErrored
			state.Error = err.Error()
			state.Summary = err.Error()
			return state, nil
		}
		sendSnapshot, summary, _, err := m.snapshot(pid, strings.TrimSpace(firstNonEmptyString(input["__action_marker"])))
		if err != nil {
			state.Status = StatusErrored
			state.Error = err.Error()
			state.Summary = err.Error()
			return state, nil
		}
		for key, value := range sendSnapshot {
			state.Snapshot[key] = value
		}
		state.Summary = summary
	}
	return state, nil
}

func (m *terminalManager) send(input map[string]any) (map[string]any, string, error) {
	pid, ok := numberToInt(input["pid"])
	if !ok || pid <= 0 {
		return nil, "", fmt.Errorf("terminal.pid must be a positive integer")
	}
	content, _ := input["content"].(string)
	if strings.TrimSpace(content) == "" {
		return nil, "", fmt.Errorf("terminal.content is required")
	}
	payload := content
	if marker := strings.TrimSpace(firstNonEmptyString(input["__action_marker"])); marker != "" {
		if !strings.HasSuffix(payload, "\n") {
			payload += "\n"
		}
		payload += "echo " + marker
	}
	if !strings.HasSuffix(payload, "\n") {
		payload += "\n"
	}

	m.mu.RLock()
	s := m.sessions[pid]
	m.mu.RUnlock()
	if s == nil {
		return nil, "", fmt.Errorf("terminal session pid=%d not found", pid)
	}
	m.mu.Lock()
	if s2 := m.sessions[pid]; s2 != nil {
		s2.lastInput = content
		for _, line := range splitTerminalCommandLines(content) {
			s2.history = appendTerminalHistoryLine(s2.history, terminalHistoryLine{Text: line, Source: "input"})
		}
	}
	m.mu.Unlock()
	if _, err := io.WriteString(s.stdin, payload); err != nil {
		return nil, "", err
	}
	return map[string]any{
		"pid":           pid,
		"bytes":         len(payload),
		"content":       content,
		"terminal_type": s.cmdName,
	}, fmt.Sprintf("terminal execute pid=%d", pid), nil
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
		s.closedAt = time.Now()
		m.mu.Lock()
		delete(m.sessions, pid)
		m.mu.Unlock()
	})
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

func (m *terminalManager) snapshot(pid int, actionMarker string) (map[string]any, string, Status, error) {
	m.mu.RLock()
	s := m.sessions[pid]
	m.mu.RUnlock()
	if s == nil {
		return map[string]any{
			"pid":          pid,
			"running":      false,
			"exited":       true,
			"recent_lines": []string{},
		}, fmt.Sprintf("terminal pid=%d exited", pid), StatusCompleted, nil
	}
	actionMarker = strings.TrimSpace(actionMarker)
	if actionMarker != "" {
		if _, done := s.markers[actionMarker]; done {
			summary := fmt.Sprintf("terminal pid=%d completed", pid)
			recentLines := make([]string, 0, len(s.history))
			for _, line := range s.history {
				recentLines = append(recentLines, formatTerminalHistoryLine(line))
			}
			return map[string]any{
				"pid":             pid,
				"running":         false,
				"exited":          true,
				"session_running": true,
				"terminal_type":   s.cmdName,
				"last_input":      s.lastInput,
				"last_output":     s.lastLine,
				"last_error":      s.lastErr,
				"action_marker":   actionMarker,
				"terminal_types":  availableTerminalTypes(),
				"created_at_unix": s.createdAt.UnixMilli(),
				"recent_lines":    recentLines,
			}, summary, StatusCompleted, nil
		}
	}
	summary := fmt.Sprintf("terminal pid=%d running", pid)
	recentLines := make([]string, 0, len(s.history))
	for _, line := range s.history {
		recentLines = append(recentLines, formatTerminalHistoryLine(line))
	}
	return map[string]any{
		"pid":             pid,
		"running":         true,
		"exited":          false,
		"terminal_type":   s.cmdName,
		"last_input":      s.lastInput,
		"last_output":     s.lastLine,
		"last_error":      s.lastErr,
		"action_marker":   actionMarker,
		"terminal_types":  availableTerminalTypes(),
		"created_at_unix": s.createdAt.UnixMilli(),
		"recent_lines":    recentLines,
	}, summary, StatusRunning, nil
}

func (m *terminalManager) wait(pid int, s *terminalSession) {
	_ = s.cmd.Wait()
	s.once.Do(func() {
		_ = s.stdin.Close()
		s.cancel()
		s.closedAt = time.Now()
		m.mu.Lock()
		delete(m.sessions, pid)
		m.mu.Unlock()
	})
}

func (m *terminalManager) forwardPipe(pid int, r io.Reader, isErr bool) {
	if r == nil {
		return
	}
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		m.mu.Lock()
		if s := m.sessions[pid]; s != nil {
			if marker := strings.TrimSpace(parseTerminalActionMarkerLine(line)); marker != "" {
				s.markers[marker] = struct{}{}
				m.mu.Unlock()
				continue
			}
			if isErr {
				s.lastErr = line
			} else {
				s.lastLine = line
			}
			source := "stdout"
			if isErr {
				source = "stderr"
			}
			s.history = appendTerminalHistoryLine(s.history, terminalHistoryLine{Text: line, Source: source})
		}
		m.mu.Unlock()
	}
}

func defaultTerminalCommand(input map[string]any) (string, []string) {
	if runtime.GOOS == "windows" {
		base := "powershell.exe"
		args := []string{"-NoLogo", "-NoExit", "-Command", "-"}
		if shell, _ := input["terminal_type"].(string); strings.TrimSpace(shell) != "" {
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

func terminalApprovalReason(input map[string]any) string {
	if strings.EqualFold(strings.TrimSpace(firstNonEmptyString(input["operation"])), "exec") {
		cmd := strings.TrimSpace(firstNonEmptyString(input["cmd"]))
		cwd := strings.TrimSpace(firstNonEmptyString(input["cwd"]))
		terminalType := strings.TrimSpace(firstNonEmptyString(input["terminal_type"]))
		args := stringSliceFromAny(input["args"])
		summary := "dangerous terminal execution requires direct user approval: cmd=" + strconv.Quote(cmd)
		if terminalType != "" {
			summary += " terminal_type=" + strconv.Quote(terminalType)
		}
		if len(args) > 0 {
			summary += " args=" + strconv.Quote(strings.Join(args, " "))
		}
		if cwd != "" {
			summary += " cwd=" + strconv.Quote(cwd)
		}
		return summary
	}
	pid, _ := numberToInt(input["pid"])
	text, _ := input["content"].(string)
	text = strings.TrimSpace(text)
	if len(text) > 120 {
		text = text[:120] + "..."
	}
	terminalType, _ := input["terminal_type"].(string)
	terminalType = strings.TrimSpace(terminalType)
	if pid > 0 {
		return "dangerous terminal execution requires direct user approval: pid=" + strconv.Itoa(pid) + " content=" + strconv.Quote(text)
	}
	if terminalType != "" {
		return "dangerous terminal execution requires direct user approval: terminal_type=" + terminalType + " content=" + strconv.Quote(text)
	}
	return "dangerous terminal execution requires direct user approval: content=" + strconv.Quote(text)
}

func TerminalApprovalReasonForRuntime(input map[string]any) string {
	return terminalApprovalReason(input)
}

func NewTerminalManagerForRuntime() any { return newTerminalManager() }

func CloseAllTerminalsForRuntime(manager any) {
	mgr, _ := manager.(*terminalManager)
	if mgr != nil {
		mgr.closeAll()
	}
}

type Terminal struct {
	Manager           *terminalManager
	SafeExecWhitelist *TerminalCommandWhitelist
}

func (t Terminal) Spec() Spec {
	approvalSummary := "all terminal execution requests require direct user approval"
	execNotes := "Returns structured exit_code/stdout/stderr/timed_out data. All terminal execution requests require direct user approval."
	if t.SafeExecWhitelist != nil {
		approvalSummary = "terminal execution may require direct user approval; configured safe term.exec prefixes can bypass it"
		execNotes = "Returns structured exit_code/stdout/stderr/timed_out data. Structured term.exec commands that match a configured safe prefix leaf can bypass direct user approval."
	}
	return Spec{
		Name:        "terminal",
		Description: "detached terminal capability for executing content in either a new terminal or an existing terminal pid",
		Dangerous:   true,
		Interactive: true,
		Approval: ApprovalSpec{
			Required: true,
			Target:   "user",
			Reason:   approvalSummary,
		},
		Operations: []OperationSpec{
			{
				Name:        "execute",
				Description: "Execute content in a new terminal or an existing terminal pid. Use terminal_type for a new session, or pid for an existing session.",
				InputSchema: `{"terminal_type":"powershell.exe","content":"dir"}`,
				Notes:       terminalTypeDescription() + " All terminal execution requests require direct user approval.",
				Approval: ApprovalSpec{
					Required: true,
					Target:   "user",
					Reason:   "all terminal execution requests require direct user approval",
				},
			},
			{
				Name:        "exec",
				Description: "Run one non-interactive command once with explicit terminal_type, cmd, args, cwd, env_allowlist, and timeout.",
				InputSchema: `{"operation":"exec","terminal_type":"powershell.exe","cmd":"go","args":["test","./..."],"cwd":".","env_allowlist":["PATH","SystemRoot"],"timeout_ms":30000}`,
				Notes:       execNotes,
				Approval: ApprovalSpec{
					Required: true,
					Target:   "user",
					Reason:   approvalSummary,
				},
			},
		},
	}
}

func (t Terminal) ApprovalFor(action string, input map[string]any, _ *State) ApprovalSpec {
	if strings.EqualFold(strings.TrimSpace(action), "exec") {
		if prefix, ok := t.safeExecPrefix(input); ok {
			return ApprovalSpec{
				Required: false,
				Reason:   "terminal exec matched safe command prefix: " + strings.Join(prefix, " "),
			}
		}
	}
	return ApprovalSpec{
		Required: true,
		Target:   "user",
		Reason:   terminalApprovalReason(input),
	}
}

func (t Terminal) Start(_ context.Context, req StartRequest) (State, error) {
	if strings.EqualFold(strings.TrimSpace(firstNonEmptyString(req.Input["operation"])), "exec") {
		return t.startExec(req)
	}
	if t.Manager == nil {
		return State{}, fmt.Errorf("terminal manager is nil")
	}
	if pid, _ := numberToInt(req.Input["pid"]); pid > 0 {
		input := CloneMap(req.Input)
		input["__action_marker"] = terminalActionMarker(req.ActionID)
		if _, _, err := t.Manager.send(input); err != nil {
			return State{
				ActionID: req.ActionID,
				Name:     req.Name,
				Status:   StatusErrored,
				Summary:  err.Error(),
				Error:    err.Error(),
			}, nil
		}
		snapshot, summary, status, err := t.Manager.snapshot(pid, terminalActionMarker(req.ActionID))
		if err != nil {
			return State{
				ActionID: req.ActionID,
				Name:     req.Name,
				Status:   StatusErrored,
				Summary:  err.Error(),
				Error:    err.Error(),
			}, nil
		}
		pid, _ := numberToInt(snapshot["pid"])
		return State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: fmt.Sprintf("terminal:%d", pid),
			Status:    status,
			Summary:   summary,
			Snapshot:  snapshot,
			Result:    map[string]any{"pid": pid, "render_key": fmt.Sprintf("terminal:%d", pid)},
		}, nil
	}

	if strings.TrimSpace(firstNonEmptyString(req.Input["terminal_type"])) == "" {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  "terminal requires exactly one of pid or terminal_type",
			Error:    "terminal requires exactly one of pid or terminal_type",
		}, nil
	}
	input := CloneMap(req.Input)
	input["__action_marker"] = terminalActionMarker(req.ActionID)
	state, err := t.Manager.create(input)
	if err != nil {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  err.Error(),
			Error:    err.Error(),
		}, nil
	}
	state.ActionID = req.ActionID
	return state, nil
}

func (t Terminal) startExec(req StartRequest) (State, error) {
	cmdName := strings.TrimSpace(firstNonEmptyString(req.Input["cmd"]))
	if cmdName == "" {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  "terminal exec requires cmd",
			Error:    "terminal exec requires cmd",
		}, nil
	}
	terminalType := strings.TrimSpace(firstNonEmptyString(req.Input["terminal_type"]))
	if terminalType == "" {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  "terminal exec requires terminal_type",
			Error:    "terminal exec requires terminal_type",
		}, nil
	}
	cwd := strings.TrimSpace(firstNonEmptyString(req.Input["cwd"]))
	if cwd == "" {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  "terminal exec requires cwd",
			Error:    "terminal exec requires cwd",
		}, nil
	}
	if info, err := os.Stat(cwd); err != nil {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  err.Error(),
			Error:    err.Error(),
		}, nil
	} else if !info.IsDir() {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  "terminal exec cwd is not a directory",
			Error:    "terminal exec cwd is not a directory",
		}, nil
	}

	args := stringSliceFromAny(req.Input["args"])
	envAllowlist := stringSliceFromAny(req.Input["env_allowlist"])
	cmd := exec.CommandContext(context.Background(), cmdName, args...)
	cmd.Dir = cwd
	cmd.Env = terminalExecEnv(envAllowlist)

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runCtx := context.Background()
	cancel := func() {}
	if req.TimeoutMS > 0 {
		runCtx, cancel = context.WithTimeout(context.Background(), time.Duration(req.TimeoutMS)*time.Millisecond)
	}
	defer cancel()
	cmd = exec.CommandContext(runCtx, cmdName, args...)
	cmd.Dir = cwd
	cmd.Env = terminalExecEnv(envAllowlist)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	exitCode := terminalExecExitCode(cmd.ProcessState)
	stdoutText := strings.TrimRight(stdout.String(), "\r\n")
	stderrText := strings.TrimRight(stderr.String(), "\r\n")
	result := map[string]any{
		"terminal_type": terminalType,
		"operation":     "exec",
		"cmd":           cmdName,
		"args":          append([]string{}, args...),
		"cwd":           cwd,
		"env_allowlist": append([]string{}, envAllowlist...),
		"exit_code":     exitCode,
		"stdout":        stdoutText,
		"stderr":        stderrText,
		"timed_out":     timedOut,
		"running":       false,
		"exited":        true,
	}
	if timedOut {
		return State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: fmt.Sprintf("terminal_exec:%d", req.ActionID),
			Status:    StatusCompleted,
			Summary:   "terminal exec timed out",
			Snapshot:  CloneMap(result),
			Result:    CloneMap(result),
		}, nil
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return State{
			ActionID: req.ActionID,
			Name:     req.Name,
			Status:   StatusErrored,
			Summary:  runErr.Error(),
			Error:    runErr.Error(),
			Snapshot: CloneMap(result),
			Result:   CloneMap(result),
		}, nil
	}
	summary := fmt.Sprintf("terminal exec exited with code %d", exitCode)
	if exitCode == 0 {
		summary = "terminal exec completed"
	}
	return State{
		ActionID:  req.ActionID,
		Name:      req.Name,
		RenderKey: fmt.Sprintf("terminal_exec:%d", req.ActionID),
		Status:    StatusCompleted,
		Summary:   summary,
		Snapshot:  CloneMap(result),
		Result:    CloneMap(result),
	}, nil
}

func (t Terminal) Cancel(_ context.Context, state State, req ControlRequest) (State, error) {
	if t.Manager == nil {
		return state, fmt.Errorf("terminal manager is nil")
	}
	pid, _ := numberToInt(req.Input["pid"])
	if pid <= 0 {
		pid, _ = numberToInt(state.Snapshot["pid"])
	}
	if pid <= 0 {
		state.Status = StatusErrored
		state.Error = "terminal cancel requires pid"
		state.Summary = state.Error
		return state, nil
	}
	t.Manager.kill(pid)
	state.Status = StatusCancelled
	state.Summary = fmt.Sprintf("terminal pid=%d cancelled", pid)
	state.Snapshot = CloneMap(state.Snapshot)
	if state.Snapshot == nil {
		state.Snapshot = map[string]any{}
	}
	state.Snapshot["pid"] = pid
	state.Snapshot["running"] = false
	state.Snapshot["exited"] = true
	state.Result = map[string]any{"pid": pid}
	return state, nil
}

func (t Terminal) Update(_ context.Context, state State, req ControlRequest) (State, error) {
	if t.Manager == nil {
		return state, fmt.Errorf("terminal manager is nil")
	}
	pid, _ := numberToInt(req.Input["pid"])
	if pid <= 0 {
		pid, _ = numberToInt(state.Snapshot["pid"])
	}
	if pid <= 0 {
		return state, nil
	}
	snapshot, summary, status, err := t.Manager.snapshot(pid, firstNonEmptyString(state.Snapshot["action_marker"]))
	if err != nil {
		state.Status = StatusErrored
		state.Error = err.Error()
		state.Summary = err.Error()
		return state, nil
	}
	state.RenderKey = fmt.Sprintf("terminal:%d", pid)
	state.Status = status
	state.Summary = summary
	state.Snapshot = snapshot
	if status != StatusRunning {
		state.Result = snapshot
	}
	return state, nil
}

func terminalActionMarker(actionID uint64) string {
	if actionID == 0 {
		return ""
	}
	return fmt.Sprintf("__NOX_ACTION_DONE_%d__", actionID)
}

func parseTerminalActionMarkerLine(line string) string {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "__NOX_ACTION_DONE_") && strings.HasSuffix(line, "__") {
		return line
	}
	return ""
}

func (t Terminal) Status(ctx context.Context, state State, req ControlRequest) (State, error) {
	return t.Update(ctx, state, req)
}

func (t Terminal) Render(state State) (action.Rendered, error) {
	if strings.EqualFold(strings.TrimSpace(firstNonEmptyString(state.Snapshot["operation"], state.Result["operation"])), "exec") {
		return renderTerminalExec(state), nil
	}
	meta := map[string]any{
		"terminal_type": firstNonEmptyString(state.Snapshot["terminal_type"]),
		"pid":           state.Snapshot["pid"],
		"running":       state.Snapshot["running"],
		"exited":        state.Snapshot["exited"],
	}
	recentLines := stringSliceFromAny(state.Snapshot["recent_lines"])
	if len(recentLines) == 0 {
		if exited, _ := state.Snapshot["exited"].(bool); exited {
			recentLines = []string{"[received] < (no output)"}
		} else {
			recentLines = []string{"[received] < (no output yet)"}
		}
	}
	content := strings.Join(recentLines, "\n")
	output := CloneMap(state.Snapshot)
	if output == nil {
		output = map[string]any{}
	}
	output["meta"] = pruneNilMap(meta)
	output["content"] = content
	display := terminalRenderDisplay(state.Status, meta, content)
	output["display"] = display
	return action.Rendered{
		ActionID:  state.ActionID,
		RenderKey: state.RenderKey,
		Summary:   state.Summary,
		Display:   display,
		Output:    output,
	}, nil
}

func renderTerminalExec(state State) action.Rendered {
	output := CloneMap(state.Result)
	if output == nil {
		output = CloneMap(state.Snapshot)
	}
	if output == nil {
		output = map[string]any{}
	}
	exitCode, _ := numberToInt(output["exit_code"])
	timedOut, _ := output["timed_out"].(bool)
	terminalType := strings.TrimSpace(firstNonEmptyString(output["terminal_type"]))
	stdout := strings.TrimSpace(firstNonEmptyString(output["stdout"]))
	stderr := strings.TrimSpace(firstNonEmptyString(output["stderr"]))

	var b strings.Builder
	if terminalType != "" {
		b.WriteString("[terminal_type] ")
		b.WriteString(terminalType)
		b.WriteByte('\n')
	}
	if stdout != "" {
		b.WriteString("stdout:\n")
		b.WriteString(stdout)
	}
	if stderr != "" {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("stderr:\n")
		b.WriteString(stderr)
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	if timedOut {
		b.WriteString(fmt.Sprintf("[status] timed out exit_code=%d", exitCode))
	} else {
		b.WriteString(fmt.Sprintf("[status] completed exit_code=%d", exitCode))
	}
	display := b.String()
	output["display"] = display
	return action.Rendered{
		ActionID:  state.ActionID,
		RenderKey: state.RenderKey,
		Summary:   state.Summary,
		Display:   display,
		Output:    output,
	}
}

func appendTerminalHistoryLine(history []terminalHistoryLine, line terminalHistoryLine) []terminalHistoryLine {
	history = append(history, line)
	if len(history) > terminalRenderMaxLines {
		history = append([]terminalHistoryLine(nil), history[len(history)-terminalRenderMaxLines:]...)
	}
	return history
}

func splitTerminalCommandLines(content string) []string {
	raw := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func formatTerminalHistoryLine(line terminalHistoryLine) string {
	switch line.Source {
	case "input":
		return "[sent] > " + line.Text
	case "stderr":
		return "[received][stderr] < " + line.Text
	default:
		return "[received] < " + line.Text
	}
}

func terminalRenderDisplay(status Status, meta map[string]any, content string) string {
	var b strings.Builder
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	running, _ := meta["running"].(bool)
	exited, _ := meta["exited"].(bool)
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	switch status {
	case StatusCancelled:
		b.WriteString("[status] cancelled")
	case StatusErrored:
		b.WriteString("[status] errored")
	case StatusTimedOut:
		b.WriteString("[status] timed out")
	default:
		switch {
		case running:
			b.WriteString("[status] still running")
		case exited:
			b.WriteString("[status] completed")
		default:
			b.WriteString("[status] unknown")
		}
	}
	return b.String()
}

func (t Terminal) Run(ctx context.Context, req Request, _ func(delta string)) (Result, error) {
	return RunDetached(t, ctx, req)
}

func NewTerminalForRuntime(manager any) Terminal {
	return NewTerminalForRuntimeWithSafeExecPrefixes(manager, nil)
}

func NewTerminalForRuntimeWithSafeExecPrefixes(manager any, whitelist *TerminalCommandWhitelist) Terminal {
	mgr, _ := manager.(*terminalManager)
	return Terminal{Manager: mgr, SafeExecWhitelist: whitelist}
}

func (t Terminal) safeExecPrefix(input map[string]any) ([]string, bool) {
	if t.SafeExecWhitelist == nil {
		return nil, false
	}
	cmdName := strings.TrimSpace(firstNonEmptyString(input["cmd"]))
	if cmdName == "" {
		return nil, false
	}
	tokens := []string{cmdName}
	for _, arg := range stringSliceFromAny(input["args"]) {
		arg = strings.TrimSpace(arg)
		if arg == "" {
			return nil, false
		}
		tokens = append(tokens, arg)
	}
	return t.SafeExecWhitelist.Match(tokens)
}

func firstNonEmptyString(values ...any) string {
	for _, value := range values {
		if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func terminalExecEnv(allowlist []string) []string {
	if len(allowlist) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(allowlist))
	for _, key := range allowlist {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, ok := seen[strings.ToUpper(key)]; ok {
			continue
		}
		seen[strings.ToUpper(key)] = struct{}{}
		if value, ok := os.LookupEnv(key); ok {
			out = append(out, key+"="+value)
		}
	}
	return out
}

func terminalExecExitCode(state *os.ProcessState) int {
	if state == nil {
		return -1
	}
	return state.ExitCode()
}

func pruneNilMap(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		switch value := v.(type) {
		case nil:
			continue
		case string:
			if strings.TrimSpace(value) == "" {
				continue
			}
		}
		out[k] = v
	}
	return out
}
