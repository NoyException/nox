package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

type detachedUpdateOverviewProvider struct {
	staticOverviewProvider
	state    tool.State
	rendered action.Rendered
	calls    int
}

func (p *detachedUpdateOverviewProvider) UpdateDetachedAction(_ context.Context, _ uint64, _ map[string]any) (tool.State, action.Rendered, error) {
	p.calls++
	return p.state, p.rendered, nil
}

func TestAgent_ActionProgress_StoresDetachedSnapshotIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      1,
		Status:        "running",
		RenderKey:     "terminal:7",
		Summary:       "terminal pid=7 running",
		Display:       "[received] < (no output yet)\n[status] still running",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 7,
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		snap, ok := a.local.ActionSnapshots["terminal:7"]
		if ok && snap.ActionID == 1 && snap.Status == "running" {
			if len(a.local.ActionEvents) != 0 {
				t.Fatalf("running snapshot should not be stored in action history, got events=%#v", a.local.ActionEvents)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected action snapshot in local context, got %#v", a.local.ActionSnapshots)
}

func TestAgent_ActionProgress_AttachedCompletedStoredIntoLocalContextResults(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(act action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindFilesystem),
		Name:          "filesystem",
		ActionID:      1,
		Status:        "completed",
		RenderKey:     "file:go.mod",
		Summary:       "filesystem.read_range \"go.mod\" lines 1-2",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
		ClosePolicy:   string(action.ClosePolicyManual),
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.ActionSnapshots) == 0 {
			for _, item := range a.local.ActionEvents {
				if item.ActionID == 1 && item.EventKind == ActionEventKindResult && strings.Contains(item.Summary, "filesystem.read_range") {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected attached completed action to move into action events, got snapshots=%#v events=%#v", a.local.ActionSnapshots, a.local.ActionEvents)
}

func TestAgent_ActionProgress_StoresInstantSummaryIntoLocalContextEvents(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:     string(action.KindSay),
		Name:     "say",
		ActionID: 1,
		Status:   "completed",
		Summary:  "say delivered to task 2",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		for _, item := range a.local.ActionEvents {
			if item.ActionID == 1 && item.EventKind == ActionEventKindResult && strings.Contains(item.Summary, "say delivered to task 2") && a.local.ActionUpdatedTurns[1] == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected completed action event in local context, got %#v", a.local.ActionEvents)
}

func TestAgent_ActionProgress_ErroredResultStoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:     string(action.KindTerminal),
		Name:     "terminal",
		ActionID: 1,
		Status:   "errored",
		Summary:  "terminal session pid=999 not found",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		for _, item := range a.local.ActionEvents {
			if item.ActionID == 1 && item.EventKind == ActionEventKindError && strings.Contains(item.Summary, "terminal session pid=999 not found") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected errored action_progress event in local context, got %#v", a.local.ActionEvents)
}

func TestAgent_ActionTimeout_StoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionTimeout, Payload: event.MustMarshalPayload(event.ActionTimeoutPayload{
		ActionID: 1,
		Kind:     string(action.KindTerminal),
		Name:     "terminal",
		Reason:   "terminal.pid must be a positive integer",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		for _, item := range a.local.ActionEvents {
			if item.ActionID == 1 && item.EventKind == ActionEventKindError && strings.Contains(item.Summary, "terminal timed out") && strings.Contains(item.Summary, "positive integer") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected action_timeout event in local context, got %#v", a.local.ActionEvents)
}

func TestAgent_ActionStartForTrackedGraceAsync_BlocksNextLLMUntilFirstProgress(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgentWithTools(1, 1, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(act action.Action) {
		if act.Kind != action.KindTerminal {
			return
		}
		a.Mailbox() <- event.Event{Type: event.TypeActionStart, Payload: event.MustMarshalPayload(event.ActionStartPayload{
			Kind:          string(action.KindTerminal),
			ActionID:      1,
			Name:          "terminal",
			ExecutionMode: string(action.ExecutionGraceAsync),
			Visibility:    string(action.VisibilityAttached),
			ClosePolicy:   string(action.ClosePolicyManual),
		})}
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{
		Message: "start working",
	})}

	select {
	case <-requester.ch:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("expected first llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		RequestID: "agent:1:task:1:req:1",
		Text: "" +
			"<working_memory>\nlaunch terminal and wait for its first visible state.\n</working_memory>\n" +
			"<status>\nstate: working\nsummary: start terminal\n</status>\n" +
			"<next_wake>0</next_wake>\n" +
			"<detach>none</detach>\n" +
			"```terminal\n" +
			"terminal_type: powershell.exe\n" +
			"content: |\n" +
			"|echo ready\n" +
			"```\n",
	})}

	time.Sleep(300 * time.Millisecond)
	if calls := requester.Calls(); len(calls) != 1 {
		t.Fatalf("llm requests before first action progress = %d, want 1", len(calls))
	}
	if !a.actionBlocked {
		t.Fatal("expected tracked action start to block the agent")
	}

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		ActionID:      1,
		Name:          "terminal",
		Status:        string(tool.StatusRunning),
		Summary:       "terminal pid=7 running",
		RenderKey:     "terminal:7",
		Display:       "[received] < (no output yet)\n[status] still running",
		ExecutionMode: string(action.ExecutionGraceAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 7,
		},
	})}

	select {
	case <-requester.ch:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("expected second llm request after first action progress unblocked the agent")
	}
}

func TestAgent_LLMResultReady_DetachingKeepsActionHistory(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.ActionEvents = []ActionEventEntry{
		{ActionID: 1, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindResult, Summary: "old result", Turn: 0, Seq: 1},
		{ActionID: 2, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindResult, Summary: "keep result", Turn: 0, Seq: 2},
		{ActionID: 3, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindError, Summary: "old error", Turn: 0, Seq: 3},
		{ActionID: 4, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindError, Summary: "keep error", Turn: 0, Seq: 4},
	}
	a.local.NextActionEventSeq = 4
	a.local.ActionUpdatedTurns = map[uint64]uint64{1: 0, 2: 0, 3: 0, 4: 0}
	a.local.ReasoningMem = llmreply.ReasoningMem{}
	a.lastLLMRequestUnix = 1710000100
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "" +
			"<working_memory>\n关键整理已完成；下一轮如果没有新输入则保持空闲，不必重新处理旧日志。\n</working_memory>\n" +
			"<status>\nstate: idle\nsummary: 已完成关键整理。\nspeech: 已完成关键整理并确认仅需保留最新日志供后续参考，因此清理旧日志并进入空闲等待下一步输入。\n</status>\n" +
			"<next_wake>1s</next_wake>\n" +
			"<detach>A1, A3</detach>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ActionEvents) == 4 && len(a.local.ReasoningMem.Entries) == 1 {
			entry := a.local.ReasoningMem.Entries[0]
			var kept1, kept2, kept3, kept4 bool
			for _, item := range a.local.ActionEvents {
				if item.ActionID == 1 && item.EventKind == ActionEventKindResult {
					kept1 = true
				}
				if item.ActionID == 2 && item.EventKind == ActionEventKindResult {
					kept2 = true
				}
				if item.ActionID == 3 && item.EventKind == ActionEventKindError {
					kept3 = true
				}
				if item.ActionID == 4 && item.EventKind == ActionEventKindError {
					kept4 = true
				}
			}
			if kept1 && kept2 && kept3 && kept4 &&
				entry.UnixTime == 1710000100 &&
				entry.LLMReply != nil &&
				entry.LLMReply.Status.Speech != "" &&
				a.local.CurrentTurn == 1 &&
				len(a.local.ActionUpdatedTurns) == 4 &&
				a.local.ActionUpdatedTurns[1] == 0 &&
				a.local.ActionUpdatedTurns[2] == 0 &&
				a.local.ActionUpdatedTurns[3] == 0 &&
				a.local.ActionUpdatedTurns[4] == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected detach to keep action history intact, got events=%#v mem=%#v", a.local.ActionEvents, a.local.ReasoningMem)
}

func TestAgent_LLMResultReady_StoresAcceptedAssistantReply(t *testing.T) {
	a := NewAgent(1, 1)
	a.lastLLMRequestUnix = 1710000200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "<working_memory>\nkeep the verified facts and continue from the new filesystem result next turn.\n</working_memory>\n<status>\nstate: idle\nsummary: waiting after storing memory\nspeech: waiting after the new filesystem result was incorporated\n</status>\n<next_wake>1s</next_wake>\n<detach>none</detach>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.ReasoningMem.Entries) == 1 {
			entry := a.local.ReasoningMem.Entries[0]
			if entry.UnixTime == 1710000200 &&
				strings.Contains(entry.AssistantReply, "new filesystem result next turn") &&
				entry.LLMReply != nil &&
				strings.Contains(entry.LLMReply.Status.Speech, "new filesystem result was incorporated") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected accepted assistant reply to be stored, got %#v", a.local.ReasoningMem.Entries)
}

func TestAgent_LLMResultReady_DetachRemovesAttachedSnapshotFromCurrentState(t *testing.T) {
	provider := &detachedUpdateOverviewProvider{}
	a := NewAgentWithTools(1, 1, provider)
	a.local.ActionEvents = []ActionEventEntry{
		{
			ActionID:   7,
			Kind:       string(action.KindTerminal),
			Name:       "terminal",
			Visibility: string(action.VisibilityAttached),
			EventKind:  ActionEventKindSnapshot,
			Status:     "running",
			Summary:    "terminal still running",
			Display:    "[sent] > dir\n[status] still running",
			Turn:       0,
			Seq:        1,
		},
	}
	a.local.ActionSnapshots = map[string]ActionSnapshot{
		"terminal:7": {
			ActionID:      7,
			Kind:          string(action.KindTerminal),
			Name:          "terminal",
			Status:        "running",
			RenderKey:     "terminal:7",
			Display:       "[sent] > dir\n[status] still running",
			Visibility:    string(action.VisibilityAttached),
			ExecutionMode: string(action.ExecutionGraceAsync),
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "<working_memory>\nthe running terminal no longer needs to stay pinned in current state.\n</working_memory>\n<status>\nstate: idle\nsummary: detached old action snapshot\nspeech: the running terminal can fall back into history now; keep the history, just stop pinning the snapshot in current state.\n</status>\n<next_wake>1s</next_wake>\n<detach>A7</detach>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.ActionSnapshots) == 0 && len(a.local.ActionEvents) == 1 {
			if _, detached := a.local.DetachedActionIDs[7]; detached {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected attached snapshot to be detached from current state only, got snapshots=%#v events=%#v detached=%#v", a.local.ActionSnapshots, a.local.ActionEvents, a.local.DetachedActionIDs)
}

func TestAgent_ActionProgress_DetachedSnapshotStaysOutOfCurrentUntilCompletion(t *testing.T) {
	provider := &detachedUpdateOverviewProvider{}
	a := NewAgentWithTools(1, 1, provider)
	a.local.ActionSnapshots = map[string]ActionSnapshot{
		"terminal:7": {
			ActionID:      7,
			Kind:          string(action.KindTerminal),
			Name:          "terminal",
			Status:        "running",
			RenderKey:     "terminal:7",
			Display:       "[sent] > dir\n[status] still running",
			Visibility:    string(action.VisibilityAttached),
			ExecutionMode: string(action.ExecutionAsync),
		},
	}
	a.local.DetachedActionIDs = map[uint64]struct{}{7: {}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      7,
		Status:        string(tool.StatusRunning),
		RenderKey:     "terminal:7",
		Summary:       "terminal still running",
		Display:       "[sent] > dir\n[received] < still going\n[status] still running",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionAsync),
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.ActionSnapshots) == 0 && len(a.local.ActionEvents) == 0 {
			if _, ok := a.local.DetachedActionIDs[7]; ok {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected detached running update to stay out of both current state and history, got snapshots=%#v events=%#v detached=%#v", a.local.ActionSnapshots, a.local.ActionEvents, a.local.DetachedActionIDs)
}

func TestAgent_BuildLLMRequest_RefreshesDetachedSnapshotsBeforePrompt(t *testing.T) {
	overview := &task.Overview{Graph: task.NewGraph(), AgentStatuses: map[task.TaskID]llmreply.Status{}}
	_ = overview.Graph.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "focus"})
	provider := &detachedUpdateOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{overview: overview},
		state: tool.State{
			ActionID:  7,
			Name:      "terminal",
			RenderKey: "terminal:7",
			Status:    tool.StatusRunning,
			Summary:   "terminal pid=7 running",
		},
		rendered: action.Rendered{
			ActionID:  7,
			RenderKey: "terminal:7",
			Summary:   "terminal pid=7 last output: ready",
			Display:   "[sent] > echo ready\n[received] < ready\n[status] still running",
			Output: map[string]any{
				"display":    "[sent] > echo ready\n[received] < ready\n[status] still running",
				"last_input": "echo ready",
			},
		},
	}
	a := NewAgentWithTools(1, 1, provider)
	a.local.ActionSnapshots = map[string]ActionSnapshot{
		"terminal:7": {
			ActionID:      7,
			Kind:          string(action.KindTerminal),
			Name:          "terminal",
			Status:        "running",
			RenderKey:     "terminal:7",
			Display:       "[received] < (no output yet)\n[status] still running",
			Visibility:    string(action.VisibilityAttached),
			ExecutionMode: string(action.ExecutionGraceAsync),
		},
	}

	req := a.buildLLMRequest(context.Background())
	if provider.calls != 1 {
		t.Fatalf("UpdateDetachedAction calls = %d want 1", provider.calls)
	}
	if len(req.Messages) < 2 {
		t.Fatalf("expected prompt messages, got %#v", req.Messages)
	}
	found := false
	for _, msg := range req.Messages {
		if msg.Role != "developer" {
			continue
		}
		if strings.Contains(msg.Content, "### Current Action Snapshots") &&
			strings.Contains(msg.Content, "A7 unfinished snapshot: terminal; status=`running`; last_input=`just updated`") &&
			strings.Contains(msg.Content, "[sent] > echo ready") &&
			strings.Contains(msg.Content, "[received] < ready") &&
			strings.Contains(msg.Content, "ready") &&
			!strings.Contains(msg.Content, "(no output yet)") {
			found = true
		}
		if strings.Contains(msg.Content, "### Current Action Snapshots") && strings.Contains(msg.Content, "terminal pid=7 last output: ready") {
			t.Fatalf("current action snapshots first line should stay compact, got:\n%s", msg.Content)
		}
	}
	if !found {
		t.Fatalf("prompt should include refreshed detached render, got %#v", req.Messages)
	}
}

func TestAgent_BuildLLMRequest_CompletedTerminalSnapshotMovesIntoActionEvents(t *testing.T) {
	overview := &task.Overview{Graph: task.NewGraph(), AgentStatuses: map[task.TaskID]llmreply.Status{}}
	_ = overview.Graph.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "focus"})
	provider := &detachedUpdateOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{overview: overview},
		state: tool.State{
			ActionID:  7,
			Name:      "terminal",
			RenderKey: "terminal:7",
			Status:    tool.StatusCompleted,
			Summary:   "terminal pid=7 completed",
			Snapshot: map[string]any{
				"pid":          7,
				"running":      false,
				"exited":       true,
				"recent_lines": []string{"[sent] > go test ./...", "[received] < ok"},
			},
		},
		rendered: action.Rendered{
			ActionID:  7,
			RenderKey: "terminal:7",
			Summary:   "terminal pid=7 completed",
			Display:   "[sent] > go test ./...\n[received] < ok\n[status] completed",
			Output: map[string]any{
				"display": "[sent] > go test ./...\n[received] < ok\n[status] completed",
			},
		},
	}
	a := NewAgentWithTools(1, 1, provider)
	a.local.ActionSnapshots = map[string]ActionSnapshot{
		"terminal:7": {
			ActionID:      7,
			Kind:          string(action.KindTerminal),
			Name:          "terminal",
			Status:        "running",
			RenderKey:     "terminal:7",
			Display:       "[received] < (no output yet)\n[status] still running",
			Visibility:    string(action.VisibilityAttached),
			ExecutionMode: string(action.ExecutionGraceAsync),
		},
	}

	_ = a.buildLLMRequest(context.Background())
	if len(a.local.ActionSnapshots) != 0 {
		t.Fatalf("expected completed terminal snapshot to be removed from current snapshots, got %#v", a.local.ActionSnapshots)
	}
	for _, item := range a.local.ActionEvents {
		if item.ActionID == 7 && item.EventKind == ActionEventKindResult && strings.Contains(item.Display, "[status] completed") {
			return
		}
	}
	t.Fatalf("expected completed terminal to move into action events, got %#v", a.local.ActionEvents)
}

func TestAgent_ActionProgress_TerminalReusePIDMarksOlderResultStale(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.ActionEvents = []ActionEventEntry{
		{
			ActionID:   7,
			Kind:       string(action.KindTerminal),
			Name:       "terminal",
			Visibility: string(action.VisibilityAttached),
			EventKind:  ActionEventKindResult,
			Status:     "completed",
			Summary:    "terminal pid=123 completed",
			Display:    "[sent] > go test ./...\n[received] < ok\n[status] completed",
			Output: map[string]any{
				"pid": 123,
			},
			Turn: 1,
			Seq:  1,
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      8,
		Status:        string(tool.StatusRunning),
		RenderKey:     "terminal:123",
		Summary:       "terminal pid=123 running",
		Display:       "[sent] > go test ./pkg/...\n[received] < (no output yet)\n[status] still running",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 123,
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.ActionEvents) == 1 && a.local.ActionEvents[0].Stale {
			if strings.TrimSpace(a.local.ActionEvents[0].Display) == "(stale)" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected reused terminal pid to stale older result, got %#v", a.local.ActionEvents)
}
