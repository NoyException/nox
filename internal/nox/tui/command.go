package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nox/internal/nox/session"
)

type CommandKind string

const (
	CmdSAY       CommandKind = "SAY"
	CmdCONTINUE  CommandKind = "CONTINUE"
	CmdPATCH     CommandKind = "PATCH"
	CmdSTOP      CommandKind = "STOP"
	CmdINTERRUPT CommandKind = "INTERRUPT"
	CmdAPPROVE   CommandKind = "APPROVE"
	CmdREJECT    CommandKind = "REJECT"
	CmdCHECK     CommandKind = "CHECK"
	CmdCOMPRESS  CommandKind = "COMPRESS"

	// Local-only commands (handled by the TUI itself).
	CmdHELP CommandKind = "HELP"
	CmdEXIT CommandKind = "EXIT"
)

type Command struct {
	Kind         CommandKind
	SID          session.ID
	Text         string
	Patch        *session.Patch
	ActionID     uint64
	TargetTokens int
}

func ParseCommandInContext(input string, defaultSessionID session.ID) (Command, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return Command{}, fmt.Errorf("empty command")
	}
	if !strings.HasPrefix(in, "/") {
		if defaultSessionID == 0 {
			return Command{}, fmt.Errorf("no selected session for SAY input")
		}
		return Command{Kind: CmdSAY, SID: defaultSessionID, Text: in}, nil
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
	if defaultSessionID != 0 {
		if cmd, ok, parseErr := parseCommandUsingSelectedSession(kind, parts, defaultSessionID); ok {
			return cmd, parseErr
		}
	}
	return ParseCommand(in)
}

func parseCommandUsingSelectedSession(kind CommandKind, parts []string, defaultSessionID session.ID) (Command, bool, error) {
	cmd := Command{Kind: kind, SID: defaultSessionID}
	rest := ""
	if len(parts) >= 2 {
		rest = strings.TrimSpace(parts[1])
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
		return Command{Kind: CmdCONTINUE, SID: defaultSessionID}, true, nil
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
			return Command{}, true, fmt.Errorf("PATCH requires json payload for session patch")
		}
		if len(rest) > 256*1024 {
			return Command{}, true, fmt.Errorf("patch json too large (%d bytes)", len(rest))
		}
		var p session.Patch
		if err := json.Unmarshal([]byte(rest), &p); err != nil {
			return Command{}, true, fmt.Errorf("invalid patch json: %w", err)
		}
		cmd.Patch = &p
		return cmd, true, nil
	case CmdSTOP, CmdINTERRUPT:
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
		cmd.Text = strings.TrimSpace(joinedRest)
		return cmd, true, nil
	default:
		return Command{}, false, nil
	}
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
			return Command{}, fmt.Errorf("expected: <CMD> <session_id> ...")
		}
	}

	parts := splitFirstN(in, 3)
	if len(parts) < 2 {
		return Command{}, fmt.Errorf("expected: <CMD> <session_id> ...")
	}

	kind := strings.ToUpper(parts[0])
	sid64, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return Command{}, fmt.Errorf("invalid session id: %w", err)
	}
	cmd := Command{Kind: CommandKind(kind), SID: session.ID(sid64)}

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
	case CmdSTOP, CmdINTERRUPT, CmdCHECK:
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
		cmd.Text = strings.TrimSpace(rest)
		return cmd, nil
	case CmdREJECT:
		cmd.Text = strings.TrimSpace(rest)
		return cmd, nil
	case CmdPATCH:
		if rest == "" {
			return Command{}, fmt.Errorf("PATCH requires json payload for session patch")
		}
		// Avoid very large JSON payloads locking up the UI if pasted accidentally.
		if len(rest) > 256*1024 {
			return Command{}, fmt.Errorf("patch json too large (%d bytes)", len(rest))
		}
		var p session.Patch
		if err := json.Unmarshal([]byte(rest), &p); err != nil {
			return Command{}, fmt.Errorf("invalid patch json: %w", err)
		}
		cmd.Patch = &p
		return cmd, nil
	default:
		return Command{}, fmt.Errorf("unknown command: %s", kind)
	}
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
