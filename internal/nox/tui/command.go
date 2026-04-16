package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nox/internal/nox/session"
)

type CommandKind string

const (
	CmdSAY       CommandKind = "SAY"
	CmdCONTINUE  CommandKind = "CONTINUE"
	CmdSTOP      CommandKind = "STOP"
	CmdINTERRUPT CommandKind = "INTERRUPT"
	CmdAPPROVE   CommandKind = "APPROVE"
	CmdREJECT    CommandKind = "REJECT"
	CmdCHECK     CommandKind = "CHECK"
	CmdCOMPRESS  CommandKind = "COMPRESS"
	CmdDELETE    CommandKind = "DELETE"
	CmdPROVIDER  CommandKind = "PROVIDER"

	// Local-only commands (handled by the TUI itself).
	CmdHELP CommandKind = "HELP"
	CmdEXIT CommandKind = "EXIT"
)

type Command struct {
	Kind         CommandKind
	SID          session.ID
	Text         string
	ActionID     uint64
	TargetTokens int
	Recursive    bool
	Force        bool
	ProviderName string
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
	if cmd, ok, err := parseToCommand(in); ok {
		return cmd, err
	}

	parts := splitFirstN(in, 3)
	if len(parts) == 0 {
		return Command{}, fmt.Errorf("empty command")
	}
	kind := CommandKind(strings.ToUpper(strings.TrimSpace(parts[0])))
	return parseCommandUsingSelectedSession(kind, parts, defaultSessionID)
}

func parseCommandUsingSelectedSession(kind CommandKind, parts []string, defaultSessionID session.ID) (Command, error) {
	cmd := Command{Kind: kind, SID: defaultSessionID}
	rest := ""
	if len(parts) >= 2 {
		rest = strings.TrimSpace(parts[1])
	}
	joinedRest := strings.TrimSpace(strings.Join(parts[1:], " "))

	switch kind {
	case CmdHELP:
		if len(parts) == 1 {
			return Command{Kind: CmdHELP}, nil
		}
		return Command{}, fmt.Errorf("HELP does not accept arguments")
	case CmdEXIT:
		if len(parts) == 1 {
			return Command{Kind: CmdEXIT}, nil
		}
		if len(parts) == 2 && strings.EqualFold(strings.TrimSpace(parts[1]), "force") {
			return Command{Kind: CmdEXIT, Force: true}, nil
		}
		return Command{}, fmt.Errorf("EXIT only accepts the optional argument: force")
	}

	if defaultSessionID == 0 {
		return Command{}, fmt.Errorf("no selected session")
	}

	switch kind {
	case CmdCONTINUE:
		if len(parts) != 1 {
			return Command{}, fmt.Errorf("CONTINUE does not accept arguments")
		}
		return Command{Kind: CmdCONTINUE, SID: defaultSessionID}, nil
	case CmdSAY:
		cmd.Text = joinedRest
		return cmd, nil
	case CmdSTOP, CmdINTERRUPT:
		cmd.Text = joinedRest
		return cmd, nil
	case CmdCHECK:
		if len(parts) > 1 && rest != "" {
			return Command{}, fmt.Errorf("CHECK does not accept extra arguments")
		}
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
	case CmdDELETE:
		recursive, err := parseDeleteRecursiveArg(rest)
		if err != nil {
			return Command{}, err
		}
		cmd.Recursive = recursive
		return cmd, nil
	case CmdAPPROVE, CmdREJECT:
		cmd.Text = strings.TrimSpace(joinedRest)
		return cmd, nil
	case CmdPROVIDER:
		name := strings.TrimSpace(rest)
		if name == "" {
			return Command{}, fmt.Errorf("PROVIDER requires a provider name")
		}
		cmd.ProviderName = name
		return cmd, nil
	default:
		return Command{}, fmt.Errorf("unknown command: %s", kind)
	}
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
	if cmd, ok, err := parseToCommand(in); ok {
		return cmd, err
	}
	if parsed, err := parseCommandUsingSelectedSession(CommandKind(strings.ToUpper(strings.TrimSpace(strings.SplitN(in, " ", 2)[0]))), splitFirstN(in, 2), 0); err == nil && parsed.Kind == CmdEXIT {
		return parsed, nil
	}

	// Single-token commands.
	// Keep the fast-path refusal for random single tokens to avoid surprise behavior and keep UI responsive.
	if !strings.ContainsAny(in, " \t\n") {
		switch strings.ToLower(in) {
		case "?", "help":
			return Command{Kind: CmdHELP}, nil
		case "exit", "quit":
			return Command{Kind: CmdEXIT}, nil
		case "continue", "stop", "interrupt", "check", "compress", "delete", "approve", "reject", "provider", "say":
			return Command{}, fmt.Errorf("this command requires a selected session or /to <sid> run <cmd>")
		default:
			return Command{}, fmt.Errorf("unknown command: %s", in)
		}
	}
	return Command{}, fmt.Errorf("this command requires a selected session or /to <sid> run <cmd>")
}

func parseDeleteRecursiveArg(s string) (bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return false, nil
	}
	if strings.EqualFold(s, "recursive") {
		return true, nil
	}
	return false, fmt.Errorf("DELETE only accepts the optional argument: recursive")
}

func parseToCommand(input string) (Command, bool, error) {
	parts := splitFirstN(input, 4)
	if len(parts) == 0 || !strings.EqualFold(strings.TrimSpace(parts[0]), "to") {
		return Command{}, false, nil
	}
	if len(parts) < 4 {
		return Command{}, true, fmt.Errorf("expected: /to <sid> run <cmd>")
	}
	sid64, err := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil || sid64 == 0 {
		return Command{}, true, fmt.Errorf("invalid session id: %s", strings.TrimSpace(parts[1]))
	}
	if !strings.EqualFold(strings.TrimSpace(parts[2]), "run") {
		return Command{}, true, fmt.Errorf("expected: /to <sid> run <cmd>")
	}
	nested := strings.TrimSpace(parts[3])
	if nested == "" {
		return Command{}, true, fmt.Errorf("expected: /to <sid> run <cmd>")
	}
	if strings.HasPrefix(nested, "/") {
		cmd, err := ParseCommandInContext(nested, session.ID(sid64))
		return cmd, true, err
	}
	return Command{Kind: CmdSAY, SID: session.ID(sid64), Text: nested}, true, nil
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
