package agent

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"go.uber.org/zap"
)

func (a *Agent) buildDiagnosticSnapshot(requestID string) event.AgentDiagnosticSnapshotPayload {
	wakeRemaining := time.Duration(0)
	wakePaused := false
	hasWake := false
	if a.blockedWakeFor > 0 {
		wakeRemaining = a.blockedWakeFor
		wakePaused = true
		hasWake = true
	} else if !a.wakeDeadline.IsZero() {
		wakeRemaining = time.Until(a.wakeDeadline)
		if wakeRemaining < 0 {
			wakeRemaining = 0
		}
		hasWake = true
	}
	return event.AgentDiagnosticSnapshotPayload{
		RequestID:        requestID,
		Blocked:          a.blocked,
		StatusBlocked:    a.statusBlocked,
		ApprovalBlocked:  a.approvalBlocked,
		LLMInFlight:      a.llmInFlight,
		HasWakeScheduled: hasWake,
		WakeIsPaused:     wakePaused,
		WakeRemainingMS:  int64(wakeRemaining / time.Millisecond),
		LocalContext:     cloneLocalContext(a.local),
	}
}

func formatDiagnosticLocalContext(local any) []string {
	if local == nil {
		return nil
	}
	b, err := json.Marshal(local)
	if err != nil {
		return []string{fmt.Sprintf("local_context: %v", local)}
	}
	var ctx struct {
		TaskID         uint64                     `json:"task_id,omitempty"`
		TaskSummary    string                     `json:"task_summary,omitempty"`
		TaskAcceptance string                     `json:"task_acceptance,omitempty"`
		ParentTaskID   uint64                     `json:"parent_task_id,omitempty"`
		ParentSummary  string                     `json:"parent_summary,omitempty"`
		UserMessages   []string                   `json:"user_messages,omitempty"`
		StatusState    string                     `json:"status_state,omitempty"`
		StatusSummary  string                     `json:"status_summary,omitempty"`
		SelfStatus     llmreply.Status            `json:"self_status,omitempty"`
		ChildStatus    map[string]llmreply.Status `json:"child_status,omitempty"`
		LLMParseErrors []string                   `json:"llm_parse_errors,omitempty"`
	}
	if err := json.Unmarshal(b, &ctx); err != nil {
		return []string{fmt.Sprintf("local_context: %s", string(b))}
	}

	var lines []string
	if ctx.TaskID != 0 || strings.TrimSpace(ctx.TaskSummary) != "" {
		line := fmt.Sprintf("task: %d", ctx.TaskID)
		if s := strings.TrimSpace(ctx.TaskSummary); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	}
	if s := strings.TrimSpace(ctx.TaskAcceptance); s != "" {
		lines = append(lines, "acceptance: "+s)
	}
	if ctx.ParentTaskID != 0 || strings.TrimSpace(ctx.ParentSummary) != "" {
		line := fmt.Sprintf("parent: %d", ctx.ParentTaskID)
		if s := strings.TrimSpace(ctx.ParentSummary); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	}
	if ctx.SelfStatus.State != "" || strings.TrimSpace(ctx.SelfStatus.Summary) != "" {
		line := "self: " + string(ctx.SelfStatus.State)
		if s := strings.TrimSpace(ctx.SelfStatus.Summary); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	} else if strings.TrimSpace(ctx.StatusState) != "" || strings.TrimSpace(ctx.StatusSummary) != "" {
		line := "self: " + strings.TrimSpace(ctx.StatusState)
		if s := strings.TrimSpace(ctx.StatusSummary); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	}
	if len(ctx.UserMessages) > 0 {
		for i, msg := range ctx.UserMessages {
			msg = strings.TrimSpace(msg)
			if msg == "" {
				continue
			}
			lines = append(lines, fmt.Sprintf("user_message[%d]: %s", i+1, msg))
		}
	}
	if len(ctx.ChildStatus) > 0 {
		keys := make([]string, 0, len(ctx.ChildStatus))
		for k := range ctx.ChildStatus {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			st := ctx.ChildStatus[k]
			line := fmt.Sprintf("child[%s]: %s", k, st.State)
			if s := strings.TrimSpace(st.Summary); s != "" {
				line += " - " + s
			}
			lines = append(lines, line)
		}
	}
	if len(ctx.LLMParseErrors) > 0 {
		for _, msg := range ctx.LLMParseErrors {
			msg = strings.TrimSpace(msg)
			if msg == "" {
				continue
			}
			lines = append(lines, "llm_parse_error: "+msg)
		}
	}
	return lines
}

func formatDiagnosticSnapshot(taskID task.TaskID, agentID AgentID, snap event.AgentDiagnosticSnapshotPayload) string {
	flags := []string{
		fmt.Sprintf("blocked=%t", snap.Blocked),
		fmt.Sprintf("status_blocked=%t", snap.StatusBlocked),
		fmt.Sprintf("approval_blocked=%t", snap.ApprovalBlocked),
		fmt.Sprintf("llm_in_flight=%t", snap.LLMInFlight),
		fmt.Sprintf("wake_scheduled=%t", snap.HasWakeScheduled),
	}
	if snap.HasWakeScheduled {
		flags = append(flags,
			fmt.Sprintf("wake_paused=%t", snap.WakeIsPaused),
			fmt.Sprintf("wake_remaining=%dms", snap.WakeRemainingMS),
		)
	}

	lines := []string{
		fmt.Sprintf("request_id=%s task=%d agent=%d", snap.RequestID, taskID, agentID),
		"state: " + strings.Join(flags, ", "),
	}
	lines = append(lines, formatDiagnosticLocalContext(snap.LocalContext)...)
	return strings.Join(lines, "\n")
}

func (a *Agent) logDiagnosticSnapshot(requestID string) {
	snap := a.buildDiagnosticSnapshot(requestID)
	message := formatDiagnosticSnapshot(a.taskID, a.id, snap)
	zFields := []zap.Field{
		zap.String("request_id", snap.RequestID),
		zap.Uint64("task_id", uint64(a.taskID)),
		zap.Uint64("agent_id", uint64(a.id)),
		zap.Bool("blocked", snap.Blocked),
		zap.Bool("status_blocked", snap.StatusBlocked),
		zap.Bool("approval_blocked", snap.ApprovalBlocked),
		zap.Bool("llm_in_flight", snap.LLMInFlight),
		zap.Bool("has_wake_scheduled", snap.HasWakeScheduled),
		zap.Bool("wake_is_paused", snap.WakeIsPaused),
		zap.Int64("wake_remaining_ms", snap.WakeRemainingMS),
	}
	if len(strings.TrimSpace(message)) != 0 {
		zFields = append(zFields, zap.String("diagnostic", message))
	}
	zap.L().Info("agent diagnostic\n"+message, zFields...)
}
