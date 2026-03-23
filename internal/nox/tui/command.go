package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nox/internal/nox/task"
)

type CommandKind string

const (
	CmdSAY      CommandKind = "SAY"
	CmdCONTINUE CommandKind = "CONTINUE"
	CmdPATCH    CommandKind = "PATCH"
	CmdSTOP     CommandKind = "STOP"
	CmdKILL     CommandKind = "KILL"
	CmdAPPROVE  CommandKind = "APPROVE"
	CmdREJECT   CommandKind = "REJECT"
	CmdCHECK    CommandKind = "CHECK"
	CmdCOMPRESS CommandKind = "COMPRESS"

	// Local-only commands (handled by the TUI itself).
	CmdHELP CommandKind = "HELP"
	CmdEXIT CommandKind = "EXIT"
)

type Command struct {
	Kind         CommandKind
	TaskID       task.TaskID
	Text         string
	Patch        *task.Patch
	ActionID     uint64
	TargetTokens int
	AllActions   bool
}

func ParseCommandInContext(input string, defaultTaskID task.TaskID) (Command, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return Command{}, fmt.Errorf("empty command")
	}
	if !strings.HasPrefix(in, "/") {
		if defaultTaskID == 0 {
			return Command{}, fmt.Errorf("no selected task for SAY input")
		}
		return Command{Kind: CmdSAY, TaskID: defaultTaskID, Text: in}, nil
	}
	in = strings.TrimSpace(in[1:])
	if in == "" {
		return Command{}, fmt.Errorf("empty command")
	}

	parts := splitFirstN(in, 3)
	if len(parts) == 0 {
		return Command{}, fmt.Errorf("empty command")
	}
	kind := CommandKind(strings.ToUpper(strings.TrimSpace(parts[0])))
	if defaultTaskID != 0 {
		if cmd, ok, parseErr := parseCommandUsingSelectedTask(kind, parts, defaultTaskID); ok {
			return cmd, parseErr
		}
	}
	return ParseCommand(in)
}

func parseCommandUsingSelectedTask(kind CommandKind, parts []string, defaultTaskID task.TaskID) (Command, bool, error) {
	cmd := Command{Kind: kind, TaskID: defaultTaskID}
	rest := ""
	if len(parts) >= 2 {
		rest = strings.TrimSpace(parts[1])
	}
	more := ""
	if len(parts) >= 3 {
		more = strings.TrimSpace(parts[2])
	}
	joinedRest := strings.TrimSpace(strings.Join(parts[1:], " "))

	switch kind {
	case CmdHELP:
		if len(parts) == 1 {
			return Command{Kind: CmdHELP}, true, nil
		}
		return Command{}, true, fmt.Errorf("HELP does not accept arguments")
	case CmdEXIT:
		if len(parts) == 1 {
			return Command{Kind: CmdEXIT}, true, nil
		}
		return Command{}, true, fmt.Errorf("EXIT does not accept arguments")
	case CmdCONTINUE:
		if len(parts) != 1 {
			return Command{}, true, fmt.Errorf("CONTINUE does not accept arguments")
		}
		return Command{Kind: CmdCONTINUE, TaskID: defaultTaskID}, true, nil
	case CmdSAY:
		if len(parts) >= 3 && isDecimalToken(rest) {
			return Command{}, false, nil
		}
		cmd.Text = joinedRest
		return cmd, true, nil
	case CmdPATCH:
		if len(parts) >= 3 && isDecimalToken(rest) {
			return Command{}, false, nil
		}
		if rest == "" {
			return Command{}, true, fmt.Errorf("PATCH requires json payload for task.Patch")
		}
		if len(rest) > 256*1024 {
			return Command{}, true, fmt.Errorf("patch json too large (%d bytes)", len(rest))
		}
		var p task.Patch
		if err := json.Unmarshal([]byte(rest), &p); err != nil {
			return Command{}, true, fmt.Errorf("invalid patch json: %w", err)
		}
		cmd.Patch = &p
		return cmd, true, nil
	case CmdSTOP, CmdKILL:
		if len(parts) >= 3 && isDecimalToken(rest) {
			return Command{}, false, nil
		}
		cmd.Text = joinedRest
		return cmd, true, nil
	case CmdCHECK:
		if len(parts) >= 3 && isDecimalToken(rest) {
			return Command{}, false, nil
		}
		if len(parts) > 1 && rest != "" {
			return Command{}, true, fmt.Errorf("CHECK does not accept extra arguments")
		}
		return cmd, true, nil
	case CmdCOMPRESS:
		if len(parts) >= 3 && isDecimalToken(rest) {
			return Command{}, false, nil
		}
		if rest == "" {
			return cmd, true, nil
		}
		target, err := strconv.Atoi(rest)
		if err != nil || target <= 0 {
			return Command{}, true, fmt.Errorf("invalid compression target: %s", rest)
		}
		cmd.TargetTokens = target
		return cmd, true, nil
	case CmdAPPROVE, CmdREJECT:
		if len(parts) >= 3 && isDecimalToken(rest) && approvalToken(more) {
			return Command{}, false, nil
		}
		actionID, allActions, text, err := parseApprovalArgs(joinedRest)
		if err != nil {
			return Command{}, true, err
		}
		cmd.ActionID = actionID
		cmd.AllActions = allActions
		cmd.Text = text
		return cmd, true, nil
	default:
		return Command{}, false, nil
	}
}

func approvalToken(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && (strings.EqualFold(s, "ALL") || isDecimalToken(s))
}

func isDecimalToken(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func ParseCommand(input string) (Command, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return Command{}, fmt.Errorf("empty command")
	}

	// Support slash-prefixed commands in the TUI.
	if strings.HasPrefix(in, "/") {
		in = strings.TrimSpace(in[1:])
	}

	// Single-token commands.
	// Keep the fast-path refusal for random single tokens to avoid surprise behavior and keep UI responsive.
	if !strings.ContainsAny(in, " \t\n") {
		switch strings.ToLower(in) {
		case "?", "help":
			return Command{Kind: CmdHELP}, nil
		case "exit", "quit":
			return Command{Kind: CmdEXIT}, nil
		default:
			return Command{}, fmt.Errorf("expected: <CMD> <task_id> ...")
		}
	}

	parts := splitFirstN(in, 3)
	if len(parts) < 2 {
		return Command{}, fmt.Errorf("expected: <CMD> <task_id> ...")
	}

	kind := strings.ToUpper(parts[0])
	tid64, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return Command{}, fmt.Errorf("invalid task id: %w", err)
	}
	cmd := Command{Kind: CommandKind(kind), TaskID: task.TaskID(tid64)}

	rest := ""
	if len(parts) >= 3 {
		rest = strings.TrimSpace(parts[2])
	}

	switch cmd.Kind {
	case CmdSAY:
		cmd.Text = rest
		return cmd, nil
	case CmdCONTINUE:
		if rest != "" {
			return Command{}, fmt.Errorf("CONTINUE does not accept extra arguments")
		}
		return cmd, nil
	case CmdSTOP, CmdKILL, CmdCHECK:
		cmd.Text = rest
		return cmd, nil
	case CmdCOMPRESS:
		if rest == "" {
			return cmd, nil
		}
		target, err := strconv.Atoi(rest)
		if err != nil || target <= 0 {
			return Command{}, fmt.Errorf("invalid compression target: %s", rest)
		}
		cmd.TargetTokens = target
		return cmd, nil
	case CmdAPPROVE:
		cmd.ActionID, cmd.AllActions, cmd.Text, err = parseApprovalArgs(rest)
		if err != nil {
			return Command{}, err
		}
		return cmd, nil
	case CmdREJECT:
		cmd.ActionID, cmd.AllActions, cmd.Text, err = parseApprovalArgs(rest)
		if err != nil {
			return Command{}, err
		}
		return cmd, nil
	case CmdPATCH:
		if rest == "" {
			return Command{}, fmt.Errorf("PATCH requires json payload for task.Patch")
		}
		// Avoid very large JSON payloads locking up the UI if pasted accidentally.
		if len(rest) > 256*1024 {
			return Command{}, fmt.Errorf("patch json too large (%d bytes)", len(rest))
		}
		var p task.Patch
		if err := json.Unmarshal([]byte(rest), &p); err != nil {
			return Command{}, fmt.Errorf("invalid patch json: %w", err)
		}
		cmd.Patch = &p
		return cmd, nil
	default:
		return Command{}, fmt.Errorf("unknown command: %s", kind)
	}
}

func parseApprovalArgs(rest string) (uint64, bool, string, error) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return 0, false, "", fmt.Errorf("requires an action ID or ALL")
	}
	parts := splitFirstN(rest, 2)
	token := strings.TrimSpace(parts[0])
	if strings.EqualFold(token, "ALL") {
		if len(parts) == 1 {
			return 0, true, "", nil
		}
		return 0, true, strings.TrimSpace(parts[1]), nil
	}
	actionID, err := strconv.ParseUint(token, 10, 64)
	if err != nil {
		return 0, false, "", fmt.Errorf("invalid action id: %w", err)
	}
	if len(parts) == 1 {
		return actionID, false, "", nil
	}
	return actionID, false, strings.TrimSpace(parts[1]), nil
}

func splitFirstN(s string, n int) []string {
	if n <= 1 {
		return []string{s}
	}
	out := make([]string, 0, n)
	for len(out) < n-1 {
		s = strings.TrimSpace(s)
		if s == "" {
			return out
		}
		sp := strings.IndexAny(s, " \t\n")
		if sp == -1 {
			out = append(out, s)
			return out
		}
		out = append(out, s[:sp])
		s = s[sp+1:]
	}
	s = strings.TrimSpace(s)
	if s != "" {
		out = append(out, s)
	}
	return out
}
