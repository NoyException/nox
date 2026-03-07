package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

func (a *Agent) buildLLMAction() llmreply.Action {
	// Assemble the real system prompt, including LocalContext action logs and parse errors.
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
	return llmreply.NewLLMRequestAction(llmreply.LLMPayload{Messages: msgs})
}

func (a *Agent) hasDirectUserApprovalAction(acts []llmreply.Action) bool {
	if a.tools == nil {
		return false
	}
	for _, act := range acts {
		if act.Kind != llmreply.KindTool || act.Tool == nil {
			continue
		}
		exec, ok := a.tools.Get(act.Tool.Name)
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
	out.ActionDeltas = append([]string(nil), in.ActionDeltas...)
	out.ActionResults = append([]string(nil), in.ActionResults...)
	out.ActionErrors = append([]string(nil), in.ActionErrors...)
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

func formatActionResultSummary(p event.ActionResultPayload) string {
	name := strings.TrimSpace(p.Name)
	summary := strings.TrimSpace(p.Summary)
	if summary != "" {
		return summary
	}
	if name != "" {
		return fmt.Sprintf("%s succeeded", name)
	}
	return "action succeeded"
}

func formatActionFailedSummary(p event.ActionFailedPayload) string {
	name := strings.TrimSpace(p.Name)
	reason := strings.TrimSpace(p.Reason)
	if name == "" {
		if reason == "" {
			return "action failed"
		}
		return "action failed: " + reason
	}
	if reason == "" {
		return fmt.Sprintf("%s failed", name)
	}
	return fmt.Sprintf("%s failed: %s", name, reason)
}

func (a *Agent) refreshActionSetFromSnapshot() {
	base := NewActionSetDefault(a.tools)
	if a.lastSnapshot != nil {
		if t, ok := a.lastSnapshot.Get(a.taskID); ok && !t.Splittable {
			base.Deny(ActionID{Kind: llmreply.KindPatch, Name: "patch"})
			base.Deny(ActionID{Kind: llmreply.KindAddChild, Name: "add_child"})
			base.Deny(ActionID{Kind: llmreply.KindSay, Name: "say"})
			base.Deny(ActionID{Kind: llmreply.KindStop, Name: "stop"})
			base.Deny(ActionID{Kind: llmreply.KindKill, Name: "kill"})
		}
	}
	a.actionSet = base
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
			emit(llmreply.NewFinishAction("context canceled"))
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
						a.refreshActionSetFromSnapshot()
					}
				}

			case event.TypeActionLogDelta:
				var p event.ActionLogDeltaPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil && p.Delta != "" {
					a.local.ActionDeltas = llmreply.AppendNumberedLog(a.local.ActionDeltas, llmreply.LocalLogKindToolDelta, p.Delta)
					preempt = true
				}

			case event.TypeActionResult:
				var p event.ActionResultPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					if summary := strings.TrimSpace(formatActionResultSummary(p)); summary != "" {
						a.local.ActionResults = llmreply.AppendNumberedLog(a.local.ActionResults, llmreply.LocalLogKindToolResult, summary)
						preempt = true
					}
				}

			case event.TypeActionFailed:
				var p event.ActionFailedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil {
					if summary := strings.TrimSpace(formatActionFailedSummary(p)); summary != "" {
						a.local.ActionErrors = llmreply.AppendNumberedLog(a.local.ActionErrors, llmreply.LocalLogKindToolError, summary)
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
					a.local.ActionDeltas = llmreply.PruneNumberedLogs(a.local.ActionDeltas, removable)
					a.local.ActionResults = llmreply.PruneNumberedLogs(a.local.ActionResults, removable)
					a.local.ActionErrors = llmreply.PruneNumberedLogs(a.local.ActionErrors, removable)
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
					emit(llmreply.NewStatusUpdateAction(a.local.SelfStatus, true))
				} else {
					emit(llmreply.NewStatusUpdateAction(a.local.SelfStatus, false))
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
