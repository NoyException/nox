package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
	"go.uber.org/zap"
)

type diagnosticSessionProvider interface {
	DiagnosticProviderModel(sid session.ID) (string, string)
}

func diagnosticProviderModel(a *Agent) (string, string) {
	if a == nil || a.overviewProvider == nil {
		return "", ""
	}
	if provider, ok := a.overviewProvider.(diagnosticSessionProvider); ok {
		return provider.DiagnosticProviderModel(a.sessionID)
	}
	overview := a.overview()
	if overview == nil || overview.Graph == nil {
		return "", ""
	}
	t, ok := overview.Graph.Get(a.sessionID)
	if !ok || t == nil {
		return "", ""
	}
	return strings.TrimSpace(t.Provider), strings.TrimSpace(t.Model)
}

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
		SessionID       uint64          `json:"session_id,omitempty"`
		SessionSummary  string          `json:"session_summary,omitempty"`
		ParentSessionID uint64          `json:"parent_session_id,omitempty"`
		ParentSummary   string          `json:"parent_summary,omitempty"`
		UserMessages    []string        `json:"user_messages,omitempty"`
		StatusState     string          `json:"status_state,omitempty"`
		StatusTarget    string          `json:"status_target,omitempty"`
		SelfStatus      llmreply.Status `json:"self_status,omitempty"`
		LLMParseErrors  []string        `json:"llm_parse_errors,omitempty"`
	}
	if err := json.Unmarshal(b, &ctx); err != nil {
		return []string{fmt.Sprintf("local_context: %s", string(b))}
	}

	var lines []string
	if ctx.SessionID != 0 || strings.TrimSpace(ctx.SessionSummary) != "" {
		line := fmt.Sprintf("session: %d", ctx.SessionID)
		if s := strings.TrimSpace(ctx.SessionSummary); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	}
	if ctx.ParentSessionID != 0 || strings.TrimSpace(ctx.ParentSummary) != "" {
		line := fmt.Sprintf("parent: %d", ctx.ParentSessionID)
		if s := strings.TrimSpace(ctx.ParentSummary); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	}
	if ctx.SelfStatus.State != "" || strings.TrimSpace(ctx.SelfStatus.Target) != "" {
		line := "self: " + string(ctx.SelfStatus.State)
		if s := strings.TrimSpace(ctx.SelfStatus.Target); s != "" {
			line += " - " + s
		}
		lines = append(lines, line)
	} else if strings.TrimSpace(ctx.StatusState) != "" || strings.TrimSpace(ctx.StatusTarget) != "" {
		line := "self: " + strings.TrimSpace(ctx.StatusState)
		if s := strings.TrimSpace(ctx.StatusTarget); s != "" {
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

func formatDiagnosticSnapshot(sid session.ID, agentID AgentID, provider string, model string, snap event.AgentDiagnosticSnapshotPayload) string {
	lines := []string{
		"diagnostic: agent check",
		fmt.Sprintf("request_id: %s", snap.RequestID),
		fmt.Sprintf("session: %d", sid),
		fmt.Sprintf("agent: %d", agentID),
		fmt.Sprintf("provider: %s", provider),
		fmt.Sprintf("model: %s", model),
		fmt.Sprintf("blocked: %t", snap.Blocked),
		fmt.Sprintf("status_blocked: %t", snap.StatusBlocked),
		fmt.Sprintf("approval_blocked: %t", snap.ApprovalBlocked),
		fmt.Sprintf("llm_in_flight: %t", snap.LLMInFlight),
		fmt.Sprintf("wake_scheduled: %t", snap.HasWakeScheduled),
	}
	if snap.HasWakeScheduled {
		lines = append(lines,
			fmt.Sprintf("wake_paused: %t", snap.WakeIsPaused),
			fmt.Sprintf("wake_remaining_ms: %d", snap.WakeRemainingMS),
		)
	}
	lines = append(lines, formatDiagnosticLocalContext(snap.LocalContext)...)
	return strings.Join(lines, "\n")
}

func formatDiagnosticSnapshotLegacy(sid session.ID, agentID AgentID, snap event.AgentDiagnosticSnapshotPayload) string {
	return formatDiagnosticSnapshot(sid, agentID, "", "", snap)
}

func (a *Agent) logDiagnosticSnapshot(requestID string) {
	snap := a.buildDiagnosticSnapshot(requestID)
	provider, model := diagnosticProviderModel(a)
	message := formatDiagnosticSnapshot(a.sessionID, a.id, provider, model, snap)
	zFields := []zap.Field{
		zap.String("request_id", snap.RequestID),
		zap.Uint64("session_id", uint64(a.sessionID)),
		zap.Uint64("agent_id", uint64(a.id)),
		zap.String("provider", provider),
		zap.String("model", model),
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
	if publisher, ok := a.overviewProvider.(infoPublisher); ok {
		_ = publisher.EmitSessionInfo(a.sessionID, message)
	}
}
