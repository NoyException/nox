package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

type PendingApproval struct {
	TaskID   task.TaskID
	ActionID uint64
	Target   string
	Tool     string
	Reason   string
	Action   string
	Input    map[string]any
	Scope    task.Scope
}

type ActionSnapshot struct {
	TaskID        task.TaskID
	ActionID      uint64
	Kind          string
	Name          string
	Status        string
	Summary       string
	RenderKey     string
	Display       string
	Output        map[string]any
	ExecutionMode string
	Visibility    string
	ClosePolicy   string
}

type LLMCallSnapshot struct {
	TaskID       task.TaskID
	AgentID      uint64
	RequestID    string
	Provider     string
	Model        string
	Messages     []llm.Message
	ResponseText string
	FinishReason string
	PromptTokens int
	OutputTokens int
	TotalTokens  int
	PromptSize   int
	ResponseSize int
	Raw          string
	FailedReason string
}

// Projection is a UI-focused read model built purely from events.
// It doesn't depend on runtime internals, so it's replay/tail friendly.
//
// Thread-safety: all methods are safe for concurrent use.
type Projection struct {
	mu sync.RWMutex

	graph             *task.Graph
	agentStatusByTask map[task.TaskID]llmreply.Status

	// ring buffers
	events []event.Event

	maxEvents int

	selectedTask         task.TaskID
	pendingUserApprovals map[uint64]PendingApproval
	actionSnapshots      map[string]ActionSnapshot
	llmCalls             map[string]LLMCallSnapshot

	// Dedup guard: when tailers reconnect or files are re-read, we may see the
	// same historical events again. Since event logs are append-only and seq is
	// monotonic, drop anything we've already applied.
	lastSeq event.Seq
}

func NewProjection(maxEvents, _ int) *Projection {
	if maxEvents <= 0 {
		maxEvents = 200
	}
	return &Projection{
		graph:                task.NewGraph(),
		agentStatusByTask:    map[task.TaskID]llmreply.Status{},
		maxEvents:            maxEvents,
		pendingUserApprovals: map[uint64]PendingApproval{},
		actionSnapshots:      map[string]ActionSnapshot{},
		llmCalls:             map[string]LLMCallSnapshot{},
	}
}

func (p *Projection) Apply(evt event.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Dedupe: ignore events older than or equal to what we've already applied.
	// Seq starts at 1 in runtime and is stable during replay.
	if evt.Seq != 0 && evt.Seq <= p.lastSeq {
		return
	}
	if evt.Seq != 0 {
		p.lastSeq = evt.Seq
	}

	p.events = appendRing(p.events, evt, p.maxEvents)

	switch evt.Type {
	case event.TypeTaskCreated:
		var pl struct {
			Task task.Task `json:"task"`
		}
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if pl.Task.ID == 0 && evt.TaskID != nil {
			pl.Task.ID = task.TaskID(*evt.TaskID)
		}
		_ = p.graph.Add(&pl.Task)

		// Maintain parent/child links best-effort.
		if pl.Task.Parent != nil {
			if parent, ok := p.graph.Tasks[*pl.Task.Parent]; ok {
				parent.Children = appendUnique(parent.Children, pl.Task.ID)
			}
		}
		for _, cid := range pl.Task.Children {
			if child, ok := p.graph.Tasks[cid]; ok {
				pid := pl.Task.ID
				child.Parent = &pid
			}
		}

	case event.TypeTaskStatusChanged:
		if evt.TaskID == nil {
			return
		}
		t, ok := p.graph.Get(task.TaskID(*evt.TaskID))
		if !ok {
			return
		}
		var pl event.TaskStatusChangedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		t.Status = task.Status(pl.To)
		// Clear any projected agent state whenever task lifecycle leaves running.
		if t.Status != task.StatusRunning {
			delete(p.agentStatusByTask, t.ID)
		}
	case event.TypeAgentSpawned:
		if evt.TaskID == nil {
			return
		}
		// Reset stale status from any previous agent lifecycle for the same task.
		delete(p.agentStatusByTask, task.TaskID(*evt.TaskID))
	case event.TypeAgentExit:
		if evt.TaskID == nil {
			return
		}
		delete(p.agentStatusByTask, task.TaskID(*evt.TaskID))
	case event.TypeTaskApprovalBlocked:
		if evt.TaskID == nil {
			return
		}
		if _, ok := p.graph.Get(task.TaskID(*evt.TaskID)); !ok {
			return
		}

	case event.TypeTaskApprovalUnblocked:
		if evt.TaskID == nil {
			return
		}
		if _, ok := p.graph.Get(task.TaskID(*evt.TaskID)); !ok {
			return
		}

	case event.TypePatchApplied:
		if evt.TaskID == nil {
			return
		}
		var pl struct {
			Patch task.Patch `json:"patch"`
		}
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		_ = p.graph.PatchTask(task.TaskID(*evt.TaskID), pl.Patch)

		// NOTE: current task.Patch doesn't include parent/children, so nothing extra to link here.
	case event.TypeUserApprovalRequested:
		var pl event.UserApprovalRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if pl.ActionID == 0 {
			return
		}
		var tid task.TaskID
		if evt.TaskID != nil {
			tid = task.TaskID(*evt.TaskID)
		}
		p.pendingUserApprovals[pl.ActionID] = PendingApproval{
			TaskID:   tid,
			ActionID: pl.ActionID,
			Target:   "user",
			Tool:     strings.TrimSpace(pl.Tool),
			Reason:   strings.TrimSpace(pl.Reason),
			Action:   summarizeApprovalInput(strings.TrimSpace(pl.Tool), pl.Input),
			Input:    cloneMap(pl.Input),
		}
	case event.TypeUserApprovalGranted:
		var pl event.UserApprovalGrantedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypeUserApprovalRejected:
		var pl event.UserApprovalRejectedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypePermissionRequested:
		var pl event.PermissionRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if pl.ActionID == 0 {
			return
		}
		var tid task.TaskID
		if evt.TaskID != nil {
			tid = task.TaskID(*evt.TaskID)
		}
		target := strings.TrimSpace(pl.Target)
		if target == "" {
			target = "supervisor"
		}
		p.pendingUserApprovals[pl.ActionID] = PendingApproval{
			TaskID:   tid,
			ActionID: pl.ActionID,
			Target:   target,
			Tool:     strings.TrimSpace(pl.Tool),
			Reason:   strings.TrimSpace(pl.Reason),
			Action:   summarizeApprovalInput(strings.TrimSpace(pl.Tool), pl.Input),
			Input:    cloneMap(pl.Input),
			Scope:    decodeRequestedScope(pl.RequestedScope),
		}
	case event.TypePermissionGranted:
		var pl event.PermissionGrantedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypePermissionRejected:
		var pl event.PermissionRejectedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		delete(p.pendingUserApprovals, pl.ActionID)
	case event.TypeStatusUpdated:
		if evt.TaskID == nil {
			return
		}
		st, ok := statusFromEvent(evt)
		if !ok || st.State == "" {
			return
		}
		p.agentStatusByTask[task.TaskID(*evt.TaskID)] = st
	case event.TypeLLMRequested:
		var pl event.LLMRequestedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		if strings.TrimSpace(pl.RequestID) == "" {
			return
		}
		var tid task.TaskID
		if evt.TaskID != nil {
			tid = task.TaskID(*evt.TaskID)
		}
		var aid uint64
		if evt.AgentID != nil {
			aid = *evt.AgentID
		}
		msgs := decodeLLMMessages(pl.Messages)
		p.llmCalls[pl.RequestID] = LLMCallSnapshot{
			TaskID:     tid,
			AgentID:    aid,
			RequestID:  strings.TrimSpace(pl.RequestID),
			Provider:   strings.TrimSpace(pl.Provider),
			Model:      strings.TrimSpace(pl.Model),
			Messages:   msgs,
			PromptSize: totalLLMMessageSize(msgs),
		}
	case event.TypeLLMResponded:
		var pl event.LLMRespondedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		call := p.llmCalls[strings.TrimSpace(pl.RequestID)]
		call.RequestID = strings.TrimSpace(pl.RequestID)
		if call.TaskID == 0 && evt.TaskID != nil {
			call.TaskID = task.TaskID(*evt.TaskID)
		}
		if call.AgentID == 0 && evt.AgentID != nil {
			call.AgentID = *evt.AgentID
		}
		if call.Provider == "" {
			call.Provider = strings.TrimSpace(pl.Provider)
		}
		call.Model = strings.TrimSpace(pl.Model)
		call.ResponseText = pl.Text
		call.FinishReason = strings.TrimSpace(pl.FinishReason)
		call.PromptTokens = pl.PromptTokens
		call.OutputTokens = pl.OutputTokens
		call.TotalTokens = pl.TotalTokens
		call.ResponseSize = len(pl.Text)
		call.Raw = strings.TrimSpace(string(pl.Raw))
		p.llmCalls[call.RequestID] = call
	case event.TypeLLMFailed:
		var pl event.LLMFailedPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		call := p.llmCalls[strings.TrimSpace(pl.RequestID)]
		call.RequestID = strings.TrimSpace(pl.RequestID)
		if call.TaskID == 0 && evt.TaskID != nil {
			call.TaskID = task.TaskID(*evt.TaskID)
		}
		if call.AgentID == 0 && evt.AgentID != nil {
			call.AgentID = *evt.AgentID
		}
		if call.Provider == "" {
			call.Provider = strings.TrimSpace(pl.Provider)
		}
		if call.Model == "" {
			call.Model = strings.TrimSpace(pl.Model)
		}
		call.FailedReason = strings.TrimSpace(pl.Reason)
		p.llmCalls[call.RequestID] = call
	case event.TypeActionProgress:
		var pl event.ActionProgressPayload
		if err := json.Unmarshal(evt.Payload, &pl); err != nil {
			return
		}
		key := strings.TrimSpace(pl.RenderKey)
		if key == "" {
			key = formatUint64Key(pl.ActionID)
		}
		if key == "" {
			return
		}
		if strings.TrimSpace(pl.Visibility) != "" {
			if !strings.EqualFold(strings.TrimSpace(pl.Visibility), "attached") || !strings.EqualFold(strings.TrimSpace(pl.Status), "running") {
				delete(p.actionSnapshots, key)
				return
			}
		} else if strings.TrimSpace(pl.Kind) != string(action.KindFilesystem) && strings.TrimSpace(pl.Kind) != string(action.KindTerminal) {
			delete(p.actionSnapshots, key)
			return
		} else if !strings.EqualFold(strings.TrimSpace(pl.Status), "running") {
			delete(p.actionSnapshots, key)
			return
		}
		var tid task.TaskID
		if evt.TaskID != nil {
			tid = task.TaskID(*evt.TaskID)
		}
		p.actionSnapshots[key] = ActionSnapshot{
			TaskID:        tid,
			ActionID:      pl.ActionID,
			Kind:          strings.TrimSpace(pl.Kind),
			Name:          strings.TrimSpace(pl.Name),
			Status:        strings.TrimSpace(pl.Status),
			Summary:       strings.TrimSpace(pl.Summary),
			RenderKey:     strings.TrimSpace(pl.RenderKey),
			Display:       strings.TrimSpace(pl.Display),
			Output:        cloneMap(pl.Output),
			ExecutionMode: strings.TrimSpace(pl.ExecutionMode),
			Visibility:    strings.TrimSpace(pl.Visibility),
			ClosePolicy:   strings.TrimSpace(pl.ClosePolicy),
		}
	}
}

func (p *Projection) ApplyIfNew(evt event.Event) bool {
	if evt.Seq != 0 {
		p.mu.RLock()
		dup := evt.Seq <= p.lastSeq
		p.mu.RUnlock()
		if dup {
			return false
		}
	}
	p.Apply(evt)
	return true
}

func (p *Projection) EventToCmdLogEntries(evt event.Event) []CmdLogEntry {
	tid := task.TaskID(0)
	if evt.TaskID != nil {
		tid = task.TaskID(*evt.TaskID)
	}

	switch evt.Type {
	case event.TypeSayDelivered:
		var pld event.SayRequestedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		msg := strings.TrimSpace(pld.Message)
		if msg == "" {
			return nil
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogReply, Tid: tid, Text: "User: " + msg}}
	case event.TypeAgentSpoke:
		var pld event.AgentSpokePayload
		_ = json.Unmarshal(evt.Payload, &pld)
		speech := strings.TrimSpace(pld.Speech)
		if speech == "" {
			return nil
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogReply, Tid: tid, Text: "Agent: " + speech}}
	case event.TypeLLMResponded:
		var pld event.LLMRespondedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		call := p.SnapshotLLMCall(strings.TrimSpace(pld.RequestID))
		if call.RequestID == "" {
			return nil
		}
		text := ""
		if call.TotalTokens > 0 {
			text += fmt.Sprintf("tokens=%d", call.TotalTokens)
		} else {
			text += fmt.Sprintf("size=%fKB", float32(call.PromptSize+call.ResponseSize)/1024)
		}
		return []CmdLogEntry{{
			TS:     evt.TS,
			Kind:   CmdLogLLM,
			Key:    "llm:" + call.RequestID,
			Tid:    call.TaskID,
			Text:   text,
			Detail: formatLLMCallMeta(call),
			Prompt: formatLLMPrompt(call.Messages),
			Reply:  formatLLMReplyForDisplay(call.ResponseText),
		}}
	case event.TypeLLMFailed:
		var pld event.LLMFailedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "llm failed"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	case event.TypePermissionDenied:
		var pld event.PermissionDeniedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "permission denied"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	case event.TypePatchRejected:
		var pld event.PatchRejectedPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "patch rejected"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	case event.TypeActionProgress:
		var pld event.ActionProgressPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		if pld.Status != "errored" && pld.Status != "timed_out" && pld.Status != "cancelled" {
			return nil
		}
		detail := strings.TrimSpace(pld.Summary)
		reason := detail
		if reason == "" {
			reason = "action " + strings.TrimSpace(pld.Status)
		}
		if name := strings.TrimSpace(pld.Name); name != "" {
			if detail != "" {
				reason = name + ": " + firstNonEmptyLine(detail)
			} else {
				reason = name + ": " + reason
			}
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason, Detail: detail}}
	case event.TypeActionTimeout:
		var pld event.ActionTimeoutPayload
		_ = json.Unmarshal(evt.Payload, &pld)
		reason := strings.TrimSpace(pld.Reason)
		if reason == "" {
			reason = "action timed out"
		}
		if name := strings.TrimSpace(pld.Name); name != "" {
			reason = name + ": " + reason
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	}
	return nil
}

func (p *Projection) SnapshotLLMCall(requestID string) LLMCallSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	call, ok := p.llmCalls[strings.TrimSpace(requestID)]
	if !ok {
		return LLMCallSnapshot{}
	}
	call.Messages = append([]llm.Message(nil), call.Messages...)
	return call
}

func (p *Projection) SelectTask(tid task.TaskID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.selectedTask = tid
}

func (p *Projection) SelectedTask() task.TaskID {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.selectedTask
}

func (p *Projection) SnapshotTasks() []*task.Task {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]*task.Task, 0, len(p.graph.Tasks))
	for _, t := range p.graph.Tasks {
		cp := *t
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (p *Projection) SnapshotAgentStatus(taskID task.TaskID) llmreply.Status {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.agentStatusByTask[taskID]
}

func (p *Projection) SnapshotEvents() []event.Event {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]event.Event, len(p.events))
	copy(out, p.events)
	return out
}

func (p *Projection) SnapshotActionSnapshots() []ActionSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()

	keys := make([]string, 0, len(p.actionSnapshots))
	for key := range p.actionSnapshots {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]ActionSnapshot, 0, len(keys))
	for _, key := range keys {
		item := p.actionSnapshots[key]
		item.Output = cloneMap(item.Output)
		out = append(out, item)
	}
	return out
}

func (p *Projection) SnapshotTasksTreeLines() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()

	// Build child index from tasks. Prefer explicit Children, fallback to Parent links.
	children := map[task.TaskID][]task.TaskID{}
	parents := map[task.TaskID]*task.TaskID{}
	for id, t := range p.graph.Tasks {
		if t.Parent != nil {
			pid := *t.Parent
			parents[id] = &pid
			children[pid] = appendUnique(children[pid], id)
		}
		for _, c := range t.Children {
			children[id] = appendUnique(children[id], c)
		}
	}
	for pid := range children {
		sort.Slice(children[pid], func(i, j int) bool { return children[pid][i] < children[pid][j] })
	}

	// Roots are tasks with nil Parent (semantic tree roots). If nothing is rooted, fall back to sorted IDs.
	var roots []task.TaskID
	for id, t := range p.graph.Tasks {
		if t.Parent == nil {
			roots = append(roots, id)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	if len(roots) == 0 {
		for id := range p.graph.Tasks {
			roots = append(roots, id)
		}
		sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	}

	// DFS render with cycle guard.
	var out []string
	seen := map[task.TaskID]bool{}
	overview := task.Overview{Graph: p.graph, AgentStatuses: p.agentStatusByTask}
	renderLabel := func(t *task.Task) string {
		status := overview.DisplayStatus(t.ID)
		color := "[white]"
		// Map displayed status to TUI color.
		switch status {
		case "working":
			color = "[yellow]"
		case "idle":
			color = "[blue]"
		case "request_decision":
			color = "[magenta]"
		case "finished":
			color = "[green]"
		case "aborted":
			color = "[red]"
		case "pending":
			color = "[white]"
		}
		return fmt.Sprintf("%d %s(%s)[-] %s", t.ID, color, status, t.Summary)
	}
	var walk func(id task.TaskID, prefix string, isLast bool, isRoot bool)
	walk = func(id task.TaskID, prefix string, isLast bool, isRoot bool) {
		if seen[id] {
			return
		}
		seen[id] = true
		t, ok := p.graph.Tasks[id]
		if !ok {
			return
		}

		line := renderLabel(t)
		if !isRoot {
			branch := "├── "
			if isLast {
				branch = "└── "
			}
			line = prefix + branch + line
		}
		out = append(out, line)

		childPrefix := prefix
		if !isRoot {
			if isLast {
				childPrefix += "    "
			} else {
				childPrefix += "│   "
			}
		}
		for i, cid := range children[id] {
			walk(cid, childPrefix, i == len(children[id])-1, false)
		}
	}
	for _, r := range roots {
		walk(r, "", true, true)
	}

	// Include any disconnected nodes.
	var rest []task.TaskID
	for id := range p.graph.Tasks {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	for _, id := range rest {
		walk(id, "", true, true)
	}

	_ = parents // reserved for future (breadcrumbs)
	return out
}

func (p *Projection) SnapshotPendingApprovals() []PendingApproval {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.pendingUserApprovals) == 0 {
		return nil
	}
	out := make([]PendingApproval, 0, len(p.pendingUserApprovals))
	for _, item := range p.pendingUserApprovals {
		cp := item
		cp.Input = cloneMap(item.Input)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TaskID != out[j].TaskID {
			return out[i].TaskID < out[j].TaskID
		}
		return out[i].ActionID < out[j].ActionID
	})
	return out
}

func FormatEventOneLine(evt event.Event) string {
	ts := evt.TS
	if ts.IsZero() {
		ts = time.Now()
	}
	tid := "-"
	if evt.TaskID != nil {
		tid = fmt.Sprintf("%d", *evt.TaskID)
	}
	aid := "-"
	if evt.AgentID != nil {
		aid = fmt.Sprintf("%d", *evt.AgentID)
	}
	msg := payloadMessageSnippet(evt)
	if msg != "" {
		msg = " | " + msg
	}
	return fmt.Sprintf("%s  %-18s t=%s a=%s%s", ts.Format("15:04:05"), evt.Type, tid, aid, msg)
}

func payloadMessageSnippet(evt event.Event) string {
	switch evt.Type {
	case event.TypeSayRequested, event.TypeSayDelivered:
		var p event.SayRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Message)
	case event.TypeStopRequested, event.TypeStopApplied:
		var p event.StopRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Reason)
	case event.TypeKillRequested, event.TypeKillApplied:
		var p event.KillRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Reason)
	case event.TypeUserApprovalRequested:
		var p event.UserApprovalRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(fmt.Sprintf("%s %d %s", p.Tool, p.ActionID, p.Reason))
	case event.TypeUserApprovalGranted:
		var p event.UserApprovalGrantedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(fmt.Sprintf("%s approved %d %s", p.Tool, p.ActionID, p.Reason))
	case event.TypeUserApprovalRejected:
		var p event.UserApprovalRejectedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(fmt.Sprintf("%s rejected %d %s", p.Tool, p.ActionID, p.Reason))
	case event.TypePermissionRequested:
		var p event.PermissionRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Target + " " + p.Tool + " " + p.Reason)
	case event.TypePermissionRejected:
		var p event.PermissionRejectedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		return strings.TrimSpace(p.Tool + " " + p.Reason)
	case event.TypeStatusUpdated:
		if st, ok := statusFromEvent(evt); ok {
			return strings.TrimSpace(string(st.State) + " " + st.Summary)
		}
	case event.TypeActionProgress:
		var p event.ActionProgressPayload
		_ = json.Unmarshal(evt.Payload, &p)
		parts := make([]string, 0, 4)
		if p.Name != "" {
			parts = append(parts, p.Name)
		}
		if p.ActionID != 0 {
			parts = append(parts, fmt.Sprintf("action_id=%d", p.ActionID))
		}
		if p.Status != "" {
			parts = append(parts, p.Status)
		}
		if p.Summary != "" {
			parts = append(parts, p.Summary)
		}
		if p.RenderKey != "" {
			parts = append(parts, "key="+p.RenderKey)
		}
		return strings.TrimSpace(strings.Join(parts, " "))
	case event.TypeActionStart, event.TypeActionEnd:
		var p event.ActionStartPayload
		_ = json.Unmarshal(evt.Payload, &p)
		if p.Name != "" {
			return p.Name
		}
		var p2 event.ActionEndPayload
		_ = json.Unmarshal(evt.Payload, &p2)
		if p2.Name != "" {
			return p2.Name + " " + p2.Status
		}
	}
	return ""
}

func statusFromEvent(evt event.Event) (llmreply.Status, bool) {
	if evt.Type != event.TypeStatusUpdated {
		return llmreply.Status{}, false
	}
	var p event.StatusUpdatedPayload
	if err := json.Unmarshal(evt.Payload, &p); err != nil {
		return llmreply.Status{}, false
	}
	if p.Status.State == "" {
		return llmreply.Status{}, false
	}
	return p.Status, true
}

func decodeLLMMessages(raws []json.RawMessage) []llm.Message {
	if len(raws) == 0 {
		return nil
	}
	out := make([]llm.Message, 0, len(raws))
	for _, raw := range raws {
		var msg llm.Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if strings.TrimSpace(msg.Role) == "" {
			continue
		}
		out = append(out, msg)
	}
	return out
}

func totalLLMMessageSize(msgs []llm.Message) int {
	total := 0
	for _, msg := range msgs {
		total += len(msg.Role) + len(msg.Content)
	}
	return total
}

func formatLLMPrompt(msgs []llm.Message) string {
	if len(msgs) == 0 {
		return "(empty prompt)"
	}
	var b strings.Builder
	for i, msg := range msgs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("[")
		b.WriteString(strings.TrimSpace(msg.Role))
		b.WriteString("]\n")
		b.WriteString(strings.TrimSpace(msg.Content))
	}
	return b.String()
}

func formatLLMCallMeta(call LLMCallSnapshot) string {
	var b strings.Builder
	b.WriteString("task_id: ")
	b.WriteString(strconv.FormatUint(uint64(call.TaskID), 10))
	if strings.TrimSpace(call.RequestID) != "" {
		b.WriteString("\nrequest_id: ")
		b.WriteString(strings.TrimSpace(call.RequestID))
	}
	if strings.TrimSpace(call.Provider) != "" || strings.TrimSpace(call.Model) != "" {
		b.WriteString("\nmodel: ")
		if strings.TrimSpace(call.Provider) != "" {
			b.WriteString(strings.TrimSpace(call.Provider))
			if strings.TrimSpace(call.Model) != "" {
				b.WriteString("/")
			}
		}
		b.WriteString(strings.TrimSpace(call.Model))
	}
	if call.TotalTokens > 0 {
		b.WriteString("\ntotal_tokens: ")
		b.WriteString(strconv.Itoa(call.TotalTokens))
	}
	if call.PromptTokens > 0 {
		b.WriteString("\nprompt_tokens: ")
		b.WriteString(strconv.Itoa(call.PromptTokens))
	}
	if call.OutputTokens > 0 {
		b.WriteString("\noutput_tokens: ")
		b.WriteString(strconv.Itoa(call.OutputTokens))
	}
	if call.TotalTokens == 0 {
		b.WriteString("\nsize: ")
		b.WriteString(fmt.Sprintf("%.2fKB", float32(call.PromptSize+call.ResponseSize)/1024))
	}
	if strings.TrimSpace(call.FinishReason) != "" {
		b.WriteString("\nfinish_reason: ")
		b.WriteString(strings.TrimSpace(call.FinishReason))
	}
	if strings.TrimSpace(call.FailedReason) != "" {
		b.WriteString("\nfailed_reason: ")
		b.WriteString(strings.TrimSpace(call.FailedReason))
	}
	return b.String()
}

func firstNonEmptyLine(text string) string {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func formatLLMReplyForDisplay(text string) string {
	accepted, tail := llmreply.SplitFirstEnvelopeAndTail(text)
	accepted = strings.TrimSpace(accepted)
	tail = strings.TrimSpace(tail)
	switch {
	case accepted == "" && tail == "":
		return ""
	case tail == "":
		return accepted
	case accepted == "":
		return "[red]Ignored tail (not parsed, not executed, not stored in LocalContext):[-]\n" + tail
	default:
		return accepted + "\n\n[red]Ignored tail (not parsed, not executed, not stored in LocalContext):[-]\n[red]" + tail + "[-]"
	}
}

func appendRing[T any](buf []T, v T, max int) []T {
	if max <= 0 {
		return buf
	}
	if len(buf) < max {
		return append(buf, v)
	}
	copy(buf[0:], buf[1:])
	buf[len(buf)-1] = v
	return buf
}

func appendUnique(xs []task.TaskID, v task.TaskID) []task.TaskID {
	for _, x := range xs {
		if x == v {
			return xs
		}
	}
	return append(xs, v)
}

func cloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func decodeRequestedScope(raw any) task.Scope {
	if raw == nil {
		return task.Scope{}
	}
	var scope task.Scope
	data, err := json.Marshal(raw)
	if err != nil {
		return task.Scope{}
	}
	if err := json.Unmarshal(data, &scope); err != nil {
		return task.Scope{}
	}
	return scope
}

func summarizeApprovalInput(toolName string, input map[string]any) string {
	toolName = strings.TrimSpace(strings.ToLower(toolName))
	switch toolName {
	case "terminal":
		pid, _ := numberToIntLike(input["pid"])
		text, _ := input["content"].(string)
		text = compactSnippet(text, 140)
		if pid > 0 && text != "" {
			return fmt.Sprintf("execute in pid=%d: %s", pid, strconv.Quote(text))
		}
		if pid > 0 {
			return fmt.Sprintf("execute in pid=%d", pid)
		}
		terminalType, _ := input["terminal_type"].(string)
		terminalType = strings.TrimSpace(terminalType)
		if terminalType != "" && text != "" {
			return fmt.Sprintf("new %s: %s", terminalType, strconv.Quote(text))
		}
		if terminalType != "" {
			return "new terminal " + terminalType
		}
		if text != "" {
			return strconv.Quote(text)
		}
		return "terminal execution"
	case "filesystem":
		method, _ := input["method"].(string)
		path, _ := input["path"].(string)
		method = strings.TrimSpace(method)
		path = strings.TrimSpace(path)
		if method != "" && path != "" {
			return method + " " + path
		}
		if method != "" {
			return method
		}
	}
	if len(input) == 0 {
		return ""
	}
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, compactSnippet(fmt.Sprint(input[k]), 48)))
	}
	return strings.Join(parts, ", ")
}

func compactSnippet(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if max <= 0 || len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func numberToIntLike(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case uint64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func formatUint64Key(id uint64) string {
	if id == 0 {
		return ""
	}
	return fmt.Sprintf("%d", id)
}
