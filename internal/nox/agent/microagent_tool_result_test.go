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
	state       tool.State
	rendered    action.Rendered
	calls       int
	cancelCalls []uint64
}

func (p *detachedUpdateOverviewProvider) UpdateDetachedAction(_ context.Context, _ uint64, _ map[string]any) (tool.State, action.Rendered, error) {
	p.calls++
	return p.state, p.rendered, nil
}

func (p *detachedUpdateOverviewProvider) CancelDetachedAction(_ context.Context, actionID uint64, _ map[string]any) error {
	p.cancelCalls = append(p.cancelCalls, actionID)
	return nil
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
			if len(a.local.FlattenActionEvents()) != 0 {
				t.Fatalf("running snapshot should not be stored in action history, got events=%#v", a.local.FlattenActionEvents())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected action snapshot in local context, got %#v", a.local.ActionSnapshots)
}

func TestAgent_ActionProgress_FilesystemPinCompletedStaysAsPinnedSnapshot(t *testing.T) {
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
		Summary:       "filesystem.pin \"go.mod\" lines 1-2",
		Display:       "path: go.mod\ncontent:\n```\n1|module github.com/nox\n2|go 1.25\n```",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"method":        "pin",
			"path":          "go.mod",
			"resolved_path": "D:/Projects/Go/nox/go.mod",
			"lines": []map[string]any{
				{"line": 1, "text": "module github.com/nox"},
				{"line": 2, "text": "go 1.25"},
			},
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if snap, ok := a.local.ActionSnapshots["pinned:D:/Projects/Go/nox/go.mod"]; ok &&
			snap.ActionID == 1 &&
			snap.Status == string(tool.StatusRunning) &&
			strings.Contains(snap.Summary, "pinned snapshot: go.mod") &&
			len(a.local.FlattenActionEvents()) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected filesystem pin completion to stay as pinned snapshot, got snapshots=%#v events=%#v", a.local.ActionSnapshots, a.local.FlattenActionEvents())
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
		for _, item := range a.local.FlattenActionEvents() {
			if item.ActionID == 1 && item.EventKind == ActionEventKindResult && strings.Contains(item.Summary, "say delivered to task 2") && a.local.ActionUpdatedTurns[1] == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected completed action event in local context, got %#v", a.local.FlattenActionEvents())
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
		for _, item := range a.local.FlattenActionEvents() {
			if item.ActionID == 1 && item.EventKind == ActionEventKindResult && item.Status == "errored" && strings.Contains(item.Summary, "terminal session pid=999 not found") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected errored action_progress event in local context, got %#v", a.local.FlattenActionEvents())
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
		for _, item := range a.local.FlattenActionEvents() {
			if item.ActionID == 1 && item.EventKind == ActionEventKindResult && item.Status == "timed_out" && strings.Contains(item.Summary, "terminal timed out") && strings.Contains(item.Summary, "positive integer") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected action_timeout event in local context, got %#v", a.local.FlattenActionEvents())
}

func TestAgent_ActionStartForTrackedGraceAsync_BlocksNextLLMUntilFirstProgress(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgentWithTools(1, 1, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(act action.Action) {
		if act.Kind != action.KindScript {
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
		Text: reply("" +
			"<working_memory>\nlaunch terminal and wait for its first visible state.\n</working_memory>\n" +
			"<status>\n<state>working</state>\n<summary>start terminal</summary>\n</status>\n" +
			"<next_wake>0</next_wake>\n" +
			"<cancel>none</cancel>\n" +
			"term.run(content=\"echo ready\", terminal_type=\"powershell.exe\")"),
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

func TestAgent_LLMResultReady_StopOnNonRunningIDsKeepsActionHistory(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.TurnBundles = []TurnBundle{{
		Turn: 1,
		ActionEvents: []ActionEventEntry{
			{ActionID: 1, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindResult, Summary: "old result", Turn: 1, Seq: 1},
			{ActionID: 2, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindResult, Summary: "keep result", Turn: 1, Seq: 2},
			{ActionID: 3, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindResult, Status: "errored", Summary: "old error", Turn: 1, Seq: 3},
			{ActionID: 4, Visibility: string(action.VisibilityAttached), EventKind: ActionEventKindResult, Status: "errored", Summary: "keep error", Turn: 1, Seq: 4},
		},
	}}
	a.local.NextHistorySeq = 4
	a.local.ActionUpdatedTurns = map[uint64]uint64{1: 0, 2: 0, 3: 0, 4: 0}
	a.lastLLMRequestUnix = 1710000100
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: reply("" +
			"<working_memory>\n关键整理已完成；下一轮如果没有新输入则保持空闲，不必重新处理旧日志。\n</working_memory>\n" +
			"<status>\n<state>idle</state>\n<summary>completed key cleanup</summary>\n</status>\n<speech>Completed key cleanup and confirmed only the latest logs need to remain for follow-up, so the old logs are removed and the agent is now waiting idle for the next input.</speech>\n" +
			"<next_wake>1s</next_wake>\n" +
			"<cancel>A1, A3</cancel>"),
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		events := a.local.FlattenActionEvents()
		if len(events) == 4 && len(a.local.TurnBundles) >= 1 {
			bundle := a.local.TurnBundles[len(a.local.TurnBundles)-1]
			var kept1, kept2, kept3, kept4 bool
			for _, item := range events {
				if item.ActionID == 1 && item.EventKind == ActionEventKindResult {
					kept1 = true
				}
				if item.ActionID == 2 && item.EventKind == ActionEventKindResult {
					kept2 = true
				}
				if item.ActionID == 3 && item.EventKind == ActionEventKindResult && item.Status == "errored" {
					kept3 = true
				}
				if item.ActionID == 4 && item.EventKind == ActionEventKindResult && item.Status == "errored" {
					kept4 = true
				}
			}
			if kept1 && kept2 && kept3 && kept4 &&
				strings.TrimSpace(bundle.AssistantReply) != "" &&
				strings.TrimSpace(bundle.AssistantSpeech) != "" &&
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

	t.Fatalf("expected stop on non-running ids to keep action history intact, got events=%#v bundles=%#v", a.local.FlattenActionEvents(), a.local.TurnBundles)
}

func TestAgent_LLMResultReady_StoresAcceptedAssistantReply(t *testing.T) {
	a := NewAgent(1, 1)
	a.lastLLMRequestUnix = 1710000200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: reply("<working_memory>\nkeep the verified facts and continue from the new filesystem result next turn.\n</working_memory>\n<status>\n<state>idle</state>\n<summary>waiting after storing memory</summary>\n</status>\n<speech>waiting after the new filesystem result was incorporated</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) == 1 {
			entry := a.local.TurnBundles[0]
			if strings.Contains(entry.AssistantReply, "new filesystem result next turn") &&
				strings.Contains(entry.AssistantSpeech, "new filesystem result was incorporated") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected accepted assistant reply to be stored, got %#v", a.local.TurnBundles)
}

func TestAgent_LLMResultReady_StopCancelsRunningAttachedSnapshot(t *testing.T) {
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
			ExecutionMode: string(action.ExecutionGraceAsync),
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: reply("<working_memory>\nthe running terminal should be cancelled now.\n</working_memory>\n<status>\n<state>idle</state>\n<summary>stopped running tracked action</summary>\n</status>\n<speech>the running terminal is no longer needed, so cancel it now.</speech>\n<next_wake>1s</next_wake>\n<cancel>A7</cancel>"),
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	injectedCancelResult := false
	for time.Now().Before(deadline) {
		if !injectedCancelResult && len(provider.cancelCalls) == 1 && provider.cancelCalls[0] == 7 {
			injectedCancelResult = true
			a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
				Kind:          string(action.KindTerminal),
				Name:          "terminal",
				ActionID:      7,
				Status:        string(tool.StatusCancelled),
				RenderKey:     "terminal:7",
				Summary:       "terminal pid=7 cancelled",
				Display:       "[sent] > dir\n[status] cancelled",
				Visibility:    string(action.VisibilityAttached),
				ExecutionMode: string(action.ExecutionGraceAsync),
				ClosePolicy:   string(action.ClosePolicyManual),
				Output: map[string]any{
					"pid": 7,
				},
			})}
			a.Mailbox() <- event.Event{Type: event.TypeActionEnd, Payload: event.MustMarshalPayload(event.ActionEndPayload{
				Kind:     string(action.KindTerminal),
				Name:     "terminal",
				ActionID: 7,
				Status:   "cancelled",
			})}
		}
		if len(a.local.ActionSnapshots) == 0 {
			for _, item := range a.local.FlattenActionEvents() {
				if item.ActionID == 7 && item.EventKind == ActionEventKindResult && item.Status == "cancelled" {
					if len(provider.cancelCalls) == 1 && provider.cancelCalls[0] == 7 {
						return
					}
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected stop to cancel and remove the running attached snapshot, got snapshots=%#v events=%#v cancelCalls=%#v", a.local.ActionSnapshots, a.local.FlattenActionEvents(), provider.cancelCalls)
}

func TestAgent_LLMResultReady_StopCancelsPinnedSnapshot(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.ActionSnapshots = map[string]ActionSnapshot{
		"pinned:D:/tmp/note.txt": {
			ActionID:   21,
			Kind:       string(action.KindFilesystem),
			Name:       "pin",
			Status:     string(tool.StatusRunning),
			Summary:    "pinned snapshot: note.txt; lines=`1`",
			Display:    "1|line1",
			Visibility: string(action.VisibilityAttached),
			RenderKey:  "pinned:D:/tmp/note.txt",
			Output: map[string]any{
				"method": "pin",
				"path":   "note.txt",
				"lines": []map[string]any{
					{"line": 1, "text": "line1"},
				},
			},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: reply("<working_memory>\nthe pinned snapshot is no longer needed.\n</working_memory>\n<status>\n<state>idle</state>\n<summary>removed pinned snapshot</summary>\n</status>\n<speech>the pinned file snapshot is no longer needed, so remove it now.</speech>\n<next_wake>1s</next_wake>\n<cancel>A21</cancel>"),
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.ActionSnapshots) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected cancel to remove pinned snapshot, got %#v", a.local.ActionSnapshots)
}

func TestAgent_ActionProgress_RunningSnapshotStaysInCurrentAndOutOfHistory(t *testing.T) {
	a := NewAgent(1, 1)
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
		if snap, ok := a.local.ActionSnapshots["terminal:7"]; ok && snap.Status == string(tool.StatusRunning) && len(a.local.FlattenActionEvents()) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected running update to stay in current state and out of history, got snapshots=%#v events=%#v", a.local.ActionSnapshots, a.local.FlattenActionEvents())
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
			Summary:   "terminal pid=7 running",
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
		if strings.Contains(msg.Content, "### Running Work Snapshots") &&
			strings.Contains(msg.Content, "A7 unfinished snapshot: terminal; status=`running`; last_input=`just updated`") &&
			strings.Contains(msg.Content, "[sent] > echo ready") &&
			strings.Contains(msg.Content, "[received] < ready") &&
			strings.Contains(msg.Content, "ready") &&
			!strings.Contains(msg.Content, "(no output yet)") {
			found = true
		}
		if strings.Contains(msg.Content, "### Running Work Snapshots") && strings.Contains(msg.Content, "terminal pid=7 last output: ready") {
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
	for _, item := range a.local.FlattenActionEvents() {
		if item.ActionID == 7 && item.EventKind == ActionEventKindResult && strings.Contains(item.Display, "[status] completed") {
			return
		}
	}
	t.Fatalf("expected completed terminal to move into action events, got %#v", a.local.FlattenActionEvents())
}

func TestAgent_ActionProgress_TerminalReusePIDMarksOlderResultStale(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.TurnBundles = []TurnBundle{{
		Turn: 1,
		ActionEvents: []ActionEventEntry{{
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
		}},
	}}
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
		events := a.local.FlattenActionEvents()
		if len(events) == 1 && events[0].Stale {
			if strings.TrimSpace(events[0].Display) == "(stale)" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected reused terminal pid to stale older result, got %#v", a.local.FlattenActionEvents())
}
