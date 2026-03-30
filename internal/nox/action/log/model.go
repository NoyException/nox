package log

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/session"
)

type Entry struct {
	TS        time.Time
	SessionID session.ID
	AgentID   uint64
	Kind      action.ActionKind
	Text      string
}

type Source interface {
	SubscribeActions(buffer int) (<-chan Entry, func())
}

func Summarize(ts time.Time, sid session.ID, aid uint64, act action.Action) Entry {
	entry := Entry{TS: ts, SessionID: sid, AgentID: aid}
	if act.Kind == "" {
		entry.Kind = "unknown"
		entry.Text = "nil action"
		return entry
	}
	entry.Kind = act.Kind

	switch act.Kind {
	case action.KindFilesystem:
		if act.Filesystem != nil {
			entry.Text = summarizeFilesystemAction(*act.Filesystem)
			break
		}
	case action.KindWeb:
		if act.Web != nil {
			entry.Text = summarizeWebAction(*act.Web)
			break
		}
	case action.KindTerminal:
		if act.Terminal != nil {
			entry.Text = summarizeTerminalAction(*act.Terminal)
			break
		}
	case action.KindApplyPatch:
		if act.ApplyPatch != nil {
			entry.Text = summarizeApplyPatchAction(*act.ApplyPatch)
			break
		}
	case action.KindCodeWrite:
		if act.CodeWrite != nil {
			method := strings.TrimSpace(act.CodeWrite.Method)
			if method == "" {
				method = "write"
			}
			entry.Text = "code." + method + " " + strings.TrimSpace(act.CodeWrite.Path)
			break
		}
	case action.KindDurable:
		if act.Durable != nil {
			entry.Text = summarizeDurableAction(*act.Durable)
			break
		}
	case action.KindSession:
		if act.Session != nil {
			entry.Text = summarizeSessionAction(sid, *act.Session)
			break
		}
	case action.KindSay:
		if act.Say != nil {
			entry.Text = summarizeSayAction(*act.Say)
			break
		}
	case action.KindStop:
		if act.Stop != nil {
			entry.Text = summarizeReason(fmt.Sprintf("stop %d", act.Stop.TargetSessionID), act.Stop.Reason)
			break
		}
	case action.KindInterrupt:
		if act.Interrupt != nil {
			entry.Text = summarizeReason(fmt.Sprintf("interrupt %d", act.Interrupt.TargetSessionID), act.Interrupt.Reason)
			break
		}
	}
	if strings.TrimSpace(entry.Text) == "" {
		if raw := strings.TrimSpace(act.RawText); raw != "" {
			entry.Text = truncateSummary(raw, 72)
		} else {
			entry.Text = strings.TrimSpace(string(act.Kind))
		}
	}
	return entry
}

func summarizeDurableAction(req action.DurablePayload) string {
	switch req.Method {
	case action.DurableMethodSetObjective:
		return "durable set_objective"
	case action.DurableMethodAddAssumption:
		return "durable add_assumption"
	case action.DurableMethodValidateAssumption:
		return "durable validate_assumption " + strings.TrimSpace(req.AssumptionID)
	case action.DurableMethodInvalidateAssumption:
		return "durable invalidate_assumption " + strings.TrimSpace(req.AssumptionID)
	case action.DurableMethodAcceptDecision:
		return "durable accept_decision"
	case action.DurableMethodRejectDecision:
		return "durable reject_decision"
	case action.DurableMethodRetractDecision:
		return "durable retract_decision " + strings.TrimSpace(req.DecisionID)
	case action.DurableMethodAddThread:
		return "durable add_thread"
	case action.DurableMethodResolveThread:
		return "durable resolve_thread " + strings.TrimSpace(req.ThreadID)
	case action.DurableMethodDropThread:
		return "durable drop_thread " + strings.TrimSpace(req.ThreadID)
	default:
		return "durable"
	}
}

func summarizeWebAction(req action.WebPayload) string {
	method := strings.TrimSpace(req.Method)
	switch method {
	case "search":
		return "web.search " + strconv.Quote(strings.TrimSpace(req.Query))
	case "fetch":
		return "web.fetch " + strconv.Quote(strings.TrimSpace(req.URL))
	default:
		if method != "" {
			return "web." + method
		}
		return "web"
	}
}

func summarizeFilesystemAction(req action.FilesystemPayload) string {
	parts := []string{"filesystem"}
	if method := strings.TrimSpace(req.Method); method != "" {
		parts = append(parts, method)
	}
	if len(req.Paths) > 1 {
		parts = append(parts, strings.Join(req.Paths, ","))
	} else if path := strings.TrimSpace(req.Path); path != "" {
		parts = append(parts, path)
	} else if len(req.Paths) == 1 {
		parts = append(parts, strings.TrimSpace(req.Paths[0]))
	}
	if strings.EqualFold(strings.TrimSpace(req.Method), "search") && len(req.Contents) > 0 {
		parts = append(parts, truncateSummary(strings.Join(req.Contents, " | "), 32))
	}
	return strings.Join(parts, " ")
}

func summarizeTerminalAction(req action.TerminalPayload) string {
	if strings.EqualFold(strings.TrimSpace(req.Method), "exec") {
		parts := make([]string, 0, 4+len(req.Args))
		if terminalType := strings.TrimSpace(req.TerminalType); terminalType != "" {
			parts = append(parts, terminalType)
		}
		if cmd := strings.TrimSpace(req.Cmd); cmd != "" {
			parts = append(parts, quoteShellToken(cmd))
		}
		for _, arg := range req.Args {
			arg = strings.TrimSpace(arg)
			if arg == "" {
				continue
			}
			parts = append(parts, quoteShellToken(arg))
		}
		if len(parts) == 0 {
			return "terminal exec"
		}
		if cwd := strings.TrimSpace(req.CWD); cwd != "" {
			return fmt.Sprintf("terminal exec %s @ %s", strings.Join(parts, " "), cwd)
		}
		return "terminal exec " + strings.Join(parts, " ")
	}
	content := strings.TrimSpace(req.Content)
	if req.PID > 0 {
		if content != "" {
			return fmt.Sprintf("terminal pid=%d %s", req.PID, content)
		}
		return fmt.Sprintf("terminal pid=%d", req.PID)
	}
	if terminalType := strings.TrimSpace(req.TerminalType); terminalType != "" {
		if content != "" {
			return fmt.Sprintf("terminal %s %s", terminalType, content)
		}
		return "terminal " + terminalType
	}
	return "terminal"
}

func quoteShellToken(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"'`") {
		return s
	}
	return strconv.Quote(s)
}

func summarizeApplyPatchAction(req action.ApplyPatchPayload) string {
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return "apply_patch"
	}
	files := make([]string, 0, 4)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "*** Update File: "):
			files = append(files, strings.TrimSpace(strings.TrimPrefix(line, "*** Update File: ")))
		case strings.HasPrefix(line, "*** Add File: "):
			files = append(files, strings.TrimSpace(strings.TrimPrefix(line, "*** Add File: ")))
		case strings.HasPrefix(line, "*** Delete File: "):
			files = append(files, strings.TrimSpace(strings.TrimPrefix(line, "*** Delete File: ")))
		}
	}
	if len(files) == 0 {
		return "apply_patch"
	}
	if len(files) == 1 {
		return "apply_patch " + truncateSummary(files[0], 64)
	}
	return fmt.Sprintf("apply_patch %d files: %s", len(files), truncateSummary(strings.Join(files, ", "), 64))
}

func summarizeSessionAction(current session.ID, a action.SessionPayload) string {
	method := strings.TrimSpace(a.Method)
	switch method {
	case "add_child":
		summary := truncateSummary(strings.TrimSpace(a.Summary), 64)
		if summary == "" {
			return "session add_child"
		}
		return "session add_child " + summary
	case "patch":
		target := a.SessionID
		if target == 0 {
			target = uint64(current)
		}
		keys := sessionPayloadKeys(a)
		if len(keys) == 0 {
			return fmt.Sprintf("session update %d", target)
		}
		return fmt.Sprintf("session update %d [%s]", target, strings.Join(keys, ", "))
	case "delete":
		return fmt.Sprintf("session delete %d", a.SessionID)
	default:
		return "session"
	}
}

func summarizeSayAction(a action.SayPayload) string {
	msg := strings.TrimSpace(a.Message)
	if a.TargetSessionID != 0 {
		if msg == "" {
			return fmt.Sprintf("say -> session %d", a.TargetSessionID)
		}
		return fmt.Sprintf("say -> session %d: %s", a.TargetSessionID, truncateSummary(msg, 72))
	}
	if msg == "" {
		return "say"
	}
	return "say: " + truncateSummary(msg, 72)
}

func summarizeReason(prefix, reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return prefix
	}
	return prefix + ": " + truncateSummary(reason, 72)
}

func sessionPayloadKeys(a action.SessionPayload) []string {
	keys := make([]string, 0, 6)
	if strings.TrimSpace(a.Summary) != "" {
		keys = append(keys, "summary")
	}
	if strings.TrimSpace(a.Acceptance) != "" {
		keys = append(keys, "acceptance")
	}
	if strings.TrimSpace(a.Priority) != "" {
		keys = append(keys, "priority")
	}
	if len(a.Deps) > 0 {
		keys = append(keys, "deps")
	}
	if a.Scope != nil {
		keys = append(keys, "scope")
	}
	if a.Splittable != nil {
		keys = append(keys, "splittable")
	}
	if len(a.Notes) > 0 {
		keys = append(keys, "notes")
	}
	sort.Strings(keys)
	return keys
}

func truncateSummary(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if max <= 0 || len(s) <= max {
		return s
	}
	if max <= 1 {
		return s[:max]
	}
	return s[:max-1] + "..."
}
