package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"github.com/nox/internal/nox/tool"
	"go.uber.org/zap"
)

type AgentID uint64

// MicroAgent is an actor bound to exactly one task.
// It receives events via Mailbox() and emits actions via a callback.
//
// ECS direction: Agent is primarily data + a cheap event-react loop.
// Prompt/messages for LLM are assembled by Runtime.
type MicroAgent interface {
	ID() AgentID
	TaskID() task.TaskID
	Mailbox() chan<- event.Event
	Run(ctx context.Context, emit func(llmreply.Action))
}

// Agent is the unified MicroAgent implementation.
//
// It runs a cheap loop by default (reacting to events, maintaining tiny local state).
// Runtime owns prompt generation + LLM scheduling; reasoning results are delivered back as events.
type Agent struct {
	id     AgentID
	taskID task.TaskID
	mb     chan event.Event

	tools     *tool.Registry
	actionSet *ActionSet

	// ---- agent loop state (long-lived) ----
	blocked         bool
	statusBlocked   bool
	approvalBlocked bool
	llmInFlight     bool
	pendingPreempt  bool
	wakeDeadline    time.Time
	blockedWakeFor  time.Duration

	// Buffered parent SAY/user prompts. Cleared only when we actually issue an LLMRequestAction.
	pendingUserSay []string

	// Latest task graph snapshot delivered by runtime.
	lastSnapshot *task.Graph

	// Timestamp of the latest LLM request issued by this agent; used when recording
	// structured reply memory so the reply inherits the request start time.
	lastLLMRequestUnix int64

	// Local-only state.
	local LocalContext
}

// NewAgent creates a unified agent.
func NewAgent(id AgentID, taskID task.TaskID) *Agent {
	return NewAgentWithTools(id, taskID, nil)
}

// NewAgentWithTools wires the tool registry for prompt rendering.
// Passing nil keeps the agent functional but with a reduced prompt.
func NewAgentWithTools(id AgentID, taskID task.TaskID, tools *tool.Registry) *Agent {
	return &Agent{
		id:            id,
		taskID:        taskID,
		mb:            make(chan event.Event, 64),
		tools:         tools,
		actionSet:     NewActionSetDefault(tools),
		blocked:       true,
		statusBlocked: true,
		local: LocalContext{
			ChildStatus: map[string]llmreply.Status{},
			SelfStatus:  llmreply.Status{State: llmreply.StateIdle, Summary: "Agent initialized and idle"},
		},
	}
}

func (a *Agent) ID() AgentID                 { return a.id }
func (a *Agent) TaskID() task.TaskID         { return a.taskID }
func (a *Agent) Mailbox() chan<- event.Event { return a.mb }

func (a *Agent) LocalContextSnapshot() LocalContext {
	return cloneLocalContext(a.local)
}

func (a *Agent) flushUserPrompt() string {
	if len(a.pendingUserSay) == 0 {
		return ""
	}
	// Join with blank line to keep turns readable.
	msg := strings.TrimSpace(strings.Join(a.pendingUserSay, "\n\n"))
	a.pendingUserSay = nil
	return msg
}

func (a *Agent) buildLLMAction() llmreply.LLMRequestAction {
	// Assemble the real system prompt, including LocalContext (tool deltas/results, parse errors, etc.).
	sys := BuildSystemPrompt(a.lastSnapshot, a.taskID, a.local, a.actionSet, a.tools)
	user := a.flushUserPrompt()
	a.local.LLMParseErrors = nil
	a.lastLLMRequestUnix = time.Now().UnixMilli()

	msgs := make([]llmreply.LLMMessage, 0, 2)
	if strings.TrimSpace(sys) != "" {
		msgs = append(msgs, llmreply.LLMMessage{Role: "system", Content: sys})
	}
	if strings.TrimSpace(user) != "" {
		msgs = append(msgs, llmreply.LLMMessage{Role: "user", Content: user})
	}
	return llmreply.LLMRequestAction{Messages: msgs}
}

func (a *Agent) hasDirectUserApprovalAction(acts []llmreply.Action) bool {
	if a.tools == nil {
		return false
	}
	for _, act := range acts {
		toolAct, ok := act.(llmreply.ToolAction)
		if !ok {
			continue
		}
		exec, ok := a.tools.Get(toolAct.Request.Name)
		if !ok {
			continue
		}
		spec := exec.Spec()
		if spec.Approval.Required && strings.EqualFold(spec.Approval.Target, "user") {
			return true
		}
	}
	return false
}

func cloneLocalContext(in LocalContext) LocalContext {
	out := in
	out.ToolDeltas = append([]string(nil), in.ToolDeltas...)
	out.ToolResults = append([]string(nil), in.ToolResults...)
	if len(in.ReasoningMem.Entries) > 0 {
		out.ReasoningMem.Entries = make([]llmreply.ReasoningMemEntry, len(in.ReasoningMem.Entries))
		copy(out.ReasoningMem.Entries, in.ReasoningMem.Entries)
		for i := range out.ReasoningMem.Entries {
			if in.ReasoningMem.Entries[i].LLMReply != nil {
				reply := *in.ReasoningMem.Entries[i].LLMReply
				out.ReasoningMem.Entries[i].LLMReply = &reply
			}
		}
	}
	out.LLMParseErrors = append([]string(nil), in.LLMParseErrors...)
	if in.ChildStatus != nil {
		out.ChildStatus = make(map[string]llmreply.Status, len(in.ChildStatus))
		for k, v := range in.ChildStatus {
			out.ChildStatus[k] = v
		}
	}
	return out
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

func formatToolResultSummary(p event.ToolResultPayload) string {
	toolName := strings.TrimSpace(p.Tool)
	summary := strings.TrimSpace(p.Summary)
	if p.OK {
		return summary
	}
	if summary != "" {
		if toolName != "" {
			return fmt.Sprintf("%s failed: %s", toolName, summary)
		}
		return "tool failed: " + summary
	}
	if toolName != "" {
		return fmt.Sprintf("%s failed", toolName)
	}
	return "tool failed"
}

func formatToolFailedSummary(p event.ToolFailedPayload) string {
	toolName := strings.TrimSpace(p.Tool)
	reason := strings.TrimSpace(p.Reason)
	if toolName == "" {
		if reason == "" {
			return "tool failed"
		}
		return "tool failed: " + reason
	}
	if reason == "" {
		return fmt.Sprintf("%s failed", toolName)
	}
	return fmt.Sprintf("%s failed: %s", toolName, reason)
}

func (a *Agent) Run(ctx context.Context, emit func(llmreply.Action)) {
	// Agent-owned wake timer (downstream of LLM <next_wake>).
	var wakeTimer *time.Timer
	var wakeC <-chan time.Time
	resetWake := func(d time.Duration) {
		d = ClampWake(d)
		a.wakeDeadline = time.Time{}
		a.blockedWakeFor = 0
		if wakeTimer == nil {
			wakeTimer = time.NewTimer(d)
			wakeC = wakeTimer.C
		} else {
			if !wakeTimer.Stop() {
				// Drain if needed.
				select {
				case <-wakeTimer.C:
				default:
				}
			}
			wakeTimer.Reset(d)
			wakeC = wakeTimer.C
		}
		if d > 0 {
			a.wakeDeadline = time.Now().Add(d)
		}
	}
	pauseWake := func() {
		if wakeTimer == nil {
			return
		}
		if !wakeTimer.Stop() {
			select {
			case <-wakeTimer.C:
			default:
			}
		}
		if !a.wakeDeadline.IsZero() {
			remaining := time.Until(a.wakeDeadline)
			if remaining < 0 {
				remaining = 0
			}
			a.blockedWakeFor = remaining
		}
		wakeC = nil
		a.wakeDeadline = time.Time{}
	}
	resumeWake := func() {
		if a.blockedWakeFor == 0 {
			return
		}
		remaining := a.blockedWakeFor
		a.blockedWakeFor = 0
		resetWake(remaining)
	}
	setWakeMin := func(limit time.Duration) {
		limit = ClampWake(limit)
		if a.blocked {
			if a.blockedWakeFor <= 0 || limit < a.blockedWakeFor {
				a.blockedWakeFor = limit
			}
			return
		}
		remaining := limit
		if !a.wakeDeadline.IsZero() {
			remaining = time.Until(a.wakeDeadline)
			if remaining < 0 {
				remaining = 0
			}
			if limit > 0 && remaining > limit {
				remaining = limit
			}
		}
		resetWake(remaining)
	}
	scheduleWake := func(d time.Duration) {
		d = ClampWake(d)
		if !a.blocked {
			resetWake(d)
			return
		}
		if d <= 0 {
			return
		}
		if a.blockedWakeFor <= 0 {
			a.blockedWakeFor = d
			return
		}
		a.blockedWakeFor += d
		if a.blockedWakeFor > 30*time.Second {
			a.blockedWakeFor = 30 * time.Second
		}
	}
	stopWake := func() {
		if wakeTimer == nil {
			return
		}
		if !wakeTimer.Stop() {
			select {
			case <-wakeTimer.C:
			default:
			}
		}
		wakeC = nil
		a.wakeDeadline = time.Time{}
		a.blockedWakeFor = 0
	}
	refreshBlocked := func() {
		blocked := a.statusBlocked || a.approvalBlocked || a.llmInFlight
		if a.blocked == blocked {
			return
		}
		a.blocked = blocked
		if blocked {
			pauseWake()
			return
		}
		resumeWake()
	}
	setStatusBlocked := func(v bool) {
		a.statusBlocked = v
		refreshBlocked()
	}
	setApprovalBlocked := func(v bool) {
		a.approvalBlocked = v
		refreshBlocked()
	}
	setLLMInFlight := func(v bool) {
		a.llmInFlight = v
		refreshBlocked()
	}
	schedulePendingPreempt := func() {
		if !a.pendingPreempt || a.blocked {
			return
		}
		a.pendingPreempt = false
		setWakeMin(250 * time.Millisecond)
	}

	// First tick wakes soon so the agent can request its first snapshot/LLM.
	resetWake(250 * time.Millisecond)

	for {
		select {
		case <-ctx.Done():
			stopWake()
			emit(llmreply.FinishAction{Reason: "context canceled"})
			return

		case <-wakeC:
			if a.blocked {
				a.pendingPreempt = true
				continue
			}
			if a.lastSnapshot == nil || a.taskID == 0 {
				a.pendingPreempt = true
				setWakeMin(250 * time.Millisecond)
				continue
			}
			a.pendingPreempt = false
			setLLMInFlight(true)
			emit(a.buildLLMAction())
			continue

		case e := <-a.mb:
			preempt := false
			switch e.Type {
			case event.TypeAgentDiagnosticRequested:
				var p event.AgentDiagnosticRequestedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					requestID := p.RequestID
					a.logDiagnosticSnapshot(requestID)
				}
				continue
			case event.TypeSayRequested:
				var p event.SayRequestedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					if msg := strings.TrimSpace(p.Message); msg != "" {
						a.pendingUserSay = append(a.pendingUserSay, msg)
						a.local.ReasoningMem.AppendUserSay(msg, time.Now().UnixMilli())
						setStatusBlocked(false)
						preempt = true
					}
				}

			case event.TypeUserApprovalGranted, event.TypeUserApprovalRejected, event.TypePermissionGranted, event.TypePermissionRejected:
				setApprovalBlocked(false)
				preempt = true

			case event.TypeStatusUpdated:
				var p event.StatusUpdatedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					if a.local.ChildStatus == nil {
						a.local.ChildStatus = map[string]llmreply.Status{}
					}
					childNeedsAttention := false
					for k, v := range p.ChildStatus {
						if strings.TrimSpace(k) == "" {
							continue
						}
						a.local.ChildStatus[k] = v
						if v.State != llmreply.StateWorking {
							childNeedsAttention = true
						}
					}
					preempt = childNeedsAttention
				}

			case event.TypeTaskSnapshot:
				var p event.TaskSnapshotPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					var g task.Graph
					if b, err := json.Marshal(p.Graph); err == nil {
						_ = json.Unmarshal(b, &g)
						a.lastSnapshot = &g
					}
				}

			case event.TypeToolLogDelta:
				var p struct {
					Delta string `json:"delta"`
				}
				if err := json.Unmarshal(e.Payload, &p); err == nil && p.Delta != "" {
					a.local.ToolDeltas = llmreply.AppendNumberedLog(a.local.ToolDeltas, llmreply.LocalLogKindToolDelta, p.Delta)
					preempt = true
				}

			case event.TypeToolResult:
				var p event.ToolResultPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					if summary := strings.TrimSpace(formatToolResultSummary(p)); summary != "" {
						a.local.ToolResults = llmreply.AppendNumberedLog(a.local.ToolResults, llmreply.LocalLogKindToolResult, summary)
						preempt = true
					}
				}

			case event.TypeToolFailed:
				var p event.ToolFailedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					if summary := strings.TrimSpace(formatToolFailedSummary(p)); summary != "" {
						a.local.ToolResults = llmreply.AppendNumberedLog(a.local.ToolResults, llmreply.LocalLogKindToolResult, summary)
						preempt = true
					}
				}

			case event.TypeLLMResultReady:
				var p event.LLMResultReadyPayload
				if err := json.Unmarshal(e.Payload, &p); err != nil {
					zap.L().Error("Failed to parse LLMResultReady payload", zap.Error(err), zap.ByteString("payload", e.Payload))
					continue
				}
				setLLMInFlight(false)
				reply := llmreply.ParseLLMReply(p.Text)
				a.local.SelfStatus = reply.Status
				a.local.ReasoningMem.AppendLLMReply(reply, a.lastLLMRequestUnix)
				scheduleWake(reply.NextWake)
				if len(reply.DropIDs) > 0 {
					removable := make(map[string]struct{}, len(reply.DropIDs))
					for _, id := range reply.DropIDs {
						removable[id] = struct{}{}
					}
					a.local.ToolDeltas = llmreply.PruneNumberedLogs(a.local.ToolDeltas, removable)
					a.local.ToolResults = llmreply.PruneNumberedLogs(a.local.ToolResults, removable)
				}
				a.local.LLMParseErrors = reply.ParseErrors
				if len(reply.ParseErrors) > 0 {
					setWakeMin(250 * time.Millisecond)
					t := 250 * time.Duration(math.Pow(2, float64(len(reply.ParseErrors)-1))) * time.Millisecond
					setWakeMin(t)
					continue
				}

				statusBlocks := a.local.SelfStatus.State == llmreply.StateIdle || a.local.SelfStatus.State == llmreply.StateRequestDecision
				approvalBlocks := a.hasDirectUserApprovalAction(reply.Actions)
				setStatusBlocked(statusBlocks)
				setApprovalBlocked(approvalBlocks)
				if a.blocked {
					emit(llmreply.StatusUpdateAction{Status: a.local.SelfStatus, Blocked: true})
				} else {
					emit(llmreply.StatusUpdateAction{Status: a.local.SelfStatus})
					schedulePendingPreempt()
				}
				for _, act := range reply.Actions {
					emit(act)
				}
			}

			if preempt {
				a.pendingPreempt = true
				setWakeMin(250 * time.Millisecond)
			}
			schedulePendingPreempt()
		}
	}
}
