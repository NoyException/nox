package actionlog

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

type Entry struct {
	TS      time.Time
	TaskID  task.TaskID
	AgentID uint64
	Kind    llmreply.ActionKind
	Text    string
}

type Source interface {
	SubscribeActions(buffer int) (<-chan Entry, func())
}

func Summarize(ts time.Time, tid task.TaskID, aid uint64, act llmreply.Action) Entry {
	entry := Entry{TS: ts, TaskID: tid, AgentID: aid}
	if act == nil {
		entry.Kind = llmreply.ActionKind("unknown")
		entry.Text = "nil action"
		return entry
	}
	entry.Kind = act.Kind()

	switch a := act.(type) {
	case llmreply.ToolAction:
		entry.Text = summarizeToolRequest(a.Request)
	case llmreply.PatchAction:
		entry.Text = summarizePatchAction(tid, a)
	case llmreply.SayAction:
		entry.Text = summarizeSayAction(a)
	case llmreply.FinishAction:
		entry.Text = summarizeReason("finish", a.Reason)
	case llmreply.SpawnAction:
		entry.Text = fmt.Sprintf("spawn task %d", a.TaskID)
	case llmreply.LLMRequestAction:
		entry.Text = summarizeLLMAction(a)
	case llmreply.StatusUpdateAction:
		entry.Text = summarizeStatusAction(a)
	case llmreply.StopAction:
		entry.Text = summarizeReason("stop", a.Reason)
	case llmreply.KillAction:
		entry.Text = summarizeReason("kill", a.Reason)
	default:
		entry.Text = strings.TrimSpace(string(act.Kind()))
	}
	return entry
}

func summarizeToolRequest(req llmreply.ToolRequest) string {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "<unknown>"
	}
	parts := []string{name}
	if method, ok := req.Input["method"].(string); ok && strings.TrimSpace(method) != "" {
		parts = append(parts, strings.TrimSpace(method))
	}
	if path, ok := req.Input["path"].(string); ok && strings.TrimSpace(path) != "" {
		parts = append(parts, strings.TrimSpace(path))
	}
	if target, ok := req.Input["target"].(string); ok && strings.TrimSpace(target) != "" {
		parts = append(parts, strings.TrimSpace(target))
	}
	return strings.Join(parts, " ")
}

func summarizePatchAction(current task.TaskID, a llmreply.PatchAction) string {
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

func summarizeSayAction(a llmreply.SayAction) string {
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

func summarizeLLMAction(a llmreply.LLMRequestAction) string {
	parts := []string{"request"}
	if s := strings.TrimSpace(a.Provider); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(a.Model); s != "" {
		parts = append(parts, s)
	}
	if n := len(a.Messages); n > 0 {
		parts = append(parts, fmt.Sprintf("msgs=%d", n))
	}
	return strings.Join(parts, " ")
}

func summarizeStatusAction(a llmreply.StatusUpdateAction) string {
	parts := []string{string(a.Status.State)}
	if s := strings.TrimSpace(a.Status.Summary); s != "" {
		parts = append(parts, truncateSummary(s, 72))
	}
	if a.Blocked {
		parts = append(parts, "(blocked)")
	}
	return strings.Join(parts, " ")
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
	return s[:max-1] + "…"
}

var _ = llmreply.Status{}
