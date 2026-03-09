package log

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/task"
)

type Entry struct {
	TS      time.Time
	TaskID  task.TaskID
	AgentID uint64
	Kind    action.ActionKind
	Text    string
}

type Source interface {
	SubscribeActions(buffer int) (<-chan Entry, func())
}

func Summarize(ts time.Time, tid task.TaskID, aid uint64, act action.Action) Entry {
	entry := Entry{TS: ts, TaskID: tid, AgentID: aid}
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
	case action.KindTerminal:
		if act.Terminal != nil {
			entry.Text = summarizeTerminalAction(*act.Terminal)
			break
		}
	case action.KindPatch:
		if act.Patch != nil {
			entry.Text = summarizePatchAction(tid, *act.Patch)
			break
		}
	case action.KindSay:
		if act.Say != nil {
			entry.Text = summarizeSayAction(*act.Say)
			break
		}
	case action.KindFinish:
		if act.Finish != nil {
			entry.Text = summarizeReason("finish", act.Finish.Reason)
			break
		}
	case action.KindStop:
		if act.Stop != nil {
			entry.Text = summarizeReason(fmt.Sprintf("stop %d", act.Stop.TargetTaskID), act.Stop.Reason)
			break
		}
	case action.KindKill:
		if act.Kill != nil {
			entry.Text = summarizeReason(fmt.Sprintf("kill %d", act.Kill.TargetTaskID), act.Kill.Reason)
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

func summarizeFilesystemAction(req action.FilesystemPayload) string {
	parts := []string{"filesystem"}
	if method := strings.TrimSpace(req.Method); method != "" {
		parts = append(parts, method)
	}
	if path := strings.TrimSpace(req.Path); path != "" {
		parts = append(parts, path)
	}
	return strings.Join(parts, " ")
}

func summarizeTerminalAction(req action.TerminalPayload) string {
	content := truncateSummary(strings.TrimSpace(req.Content), 32)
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

func summarizePatchAction(current task.TaskID, a action.PatchPayload) string {
	target := a.TaskID
	if target == 0 {
		target = uint64(current)
	}
	keys := patchKeys(a.Patch)
	if len(keys) == 0 {
		return fmt.Sprintf("patch task %d", target)
	}
	return fmt.Sprintf("patch task %d [%s]", target, strings.Join(keys, ", "))
}

func summarizeSayAction(a action.SayPayload) string {
	msg := strings.TrimSpace(a.Message)
	if a.TargetTaskID != 0 {
		if msg == "" {
			return fmt.Sprintf("say -> task %d", a.TargetTaskID)
		}
		return fmt.Sprintf("say -> task %d: %s", a.TargetTaskID, truncateSummary(msg, 72))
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

func patchKeys(v any) []string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		k = strings.TrimSpace(k)
		if k != "" {
			keys = append(keys, k)
		}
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
