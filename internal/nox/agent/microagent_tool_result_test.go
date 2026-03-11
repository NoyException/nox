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
	closed   []uint64
}

func (p *detachedUpdateOverviewProvider) UpdateDetachedAction(_ context.Context, _ uint64, _ map[string]any) (tool.State, action.Rendered, error) {
	p.calls++
	return p.state, p.rendered, nil
}

func (p *detachedUpdateOverviewProvider) CloseDetachedAction(_ context.Context, actionID uint64, _ map[string]any) error {
	p.closed = append(p.closed, actionID)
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
		Kind:      string(action.KindFilesystem),
		Name:      "filesystem",
		ActionID:  1,
		Status:    "completed",
		RenderKey: "file:go.mod",
		Summary:   "filesystem.read_range \"go.mod\" lines 1-2",
		Output: map[string]any{
			"method": "read_range",
			"path":   "go.mod",
			"lines": []map[string]any{
				{"line": 1, "text": "module github.com/nox"},
				{"line": 2, "text": "go 1.25"},
			},
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		snap, ok := a.local.DetachedActions["file:go.mod"]
		if ok && snap.ActionID == 1 && snap.Status == "completed" {
			if len(a.local.ActionResults) != 0 {
				t.Fatalf("detached completed action should stay in snapshots, got results=%#v", a.local.ActionResults)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected detached action snapshot in local context, got %#v", a.local.DetachedActions)
}

func TestAgent_ActionProgress_StoresInstantSummaryIntoLocalContextResults(t *testing.T) {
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
		if len(a.local.ActionResults) > 0 {
			summary := a.local.ActionResults[len(a.local.ActionResults)-1]
			if strings.Contains(summary, "A1: say delivered to task 2") && a.local.ActionUpdatedTurns[1] == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected completed action summary in local context, got %#v", a.local.ActionResults)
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
		if len(a.local.ActionErrors) > 0 {
			summary := a.local.ActionErrors[len(a.local.ActionErrors)-1]
			if strings.Contains(summary, "A1: terminal session pid=999 not found") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected errored action_progress summary in local context errors, got %#v", a.local.ActionErrors)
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
		if len(a.local.ActionErrors) > 0 {
			summary := a.local.ActionErrors[len(a.local.ActionErrors)-1]
			if strings.Contains(summary, "A1: terminal timed out") && strings.Contains(summary, "positive integer") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected action_timeout summary in local context errors, got %#v", a.local.ActionErrors)
}

func TestAgent_LLMResultReady_ClosesObsoleteActionLogs(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.ActionResults = []string{"A1: old result", "A2: keep result"}
	a.local.ActionErrors = []string{"A3: old error", "A4: keep error"}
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
			"<close>A1, A3</close>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ActionResults) == 1 && len(a.local.ActionErrors) == 1 && len(a.local.ReasoningMem.Entries) == 1 {
			entry := a.local.ReasoningMem.Entries[0]
			if a.local.ActionResults[0] == "A2: keep result" && a.local.ActionErrors[0] == "A4: keep error" && entry.UnixTime == 1710000100 && entry.LLMReply != nil && entry.LLMReply.Status.Speech != "" && a.local.CurrentTurn == 1 && len(a.local.ActionUpdatedTurns) == 2 && a.local.ActionUpdatedTurns[2] == 0 && a.local.ActionUpdatedTurns[4] == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected obsolete numbered logs to be pruned; got results=%#v errors=%#v mem=%#v", a.local.ActionResults, a.local.ActionErrors, a.local.ReasoningMem)
}

func TestAgent_LLMResultReady_StoresAcceptedAssistantReply(t *testing.T) {
	a := NewAgent(1, 1)
	a.lastLLMRequestUnix = 1710000200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "<working_memory>\nkeep the verified facts and continue from the new filesystem result next turn.\n</working_memory>\n<status>\nstate: idle\nsummary: waiting after storing memory\nspeech: waiting after the new filesystem result was incorporated\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>\n",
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

func TestAgent_LLMResultReady_CloseRemovesDetachedSnapshotAndReleasesResources(t *testing.T) {
	provider := &detachedUpdateOverviewProvider{}
	a := NewAgentWithTools(1, 1, provider)
	a.local.DetachedActions = map[string]DetachedActionSnapshot{
		"terminal:7": {
			ActionID:  7,
			Kind:      string(action.KindTerminal),
			Name:      "terminal",
			Status:    "running",
			RenderKey: "terminal:7",
			Display:   "terminal_type: powershell.exe\npid: 7\ncontent:\n```\n$ dir\n```",
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "<working_memory>\nthe detached terminal is obsolete; close it now and keep future attention on newer snapshots only.\n</working_memory>\n<status>\nstate: idle\nsummary: closed old detached action\nspeech: the detached terminal is no longer needed for future reasoning, so it should be closed and removed now.\n</status>\n<next_wake>1s</next_wake>\n<close>A7</close>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.DetachedActions) == 0 && len(provider.closed) == 1 && provider.closed[0] == 7 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected detached snapshot removed and close called, got snapshots=%#v closed=%#v", a.local.DetachedActions, provider.closed)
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
			Display:   "terminal_type: powershell.exe\npid: 7\ncontent:\n```\n$ echo ready\nready\n```",
			Output:    map[string]any{"display": "terminal_type: powershell.exe\npid: 7\ncontent:\n```\n$ echo ready\nready\n```"},
		},
	}
	a := NewAgentWithTools(1, 1, provider)
	a.local.DetachedActions = map[string]DetachedActionSnapshot{
		"terminal:7": {
			ActionID:  7,
			Kind:      string(action.KindTerminal),
			Name:      "terminal",
			Status:    "running",
			RenderKey: "terminal:7",
			Display:   "terminal_type: powershell.exe\npid: 7\ncontent:\n```\n(no output yet)\n```",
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
		if strings.Contains(msg.Content, "### Current Detached Actions") &&
			strings.Contains(msg.Content, "A7: terminal; status=`running`") &&
			strings.Contains(msg.Content, "$ echo ready") &&
			strings.Contains(msg.Content, "ready") &&
			!strings.Contains(msg.Content, "(no output yet)") {
			found = true
		}
		if strings.Contains(msg.Content, "### Current Detached Actions") && strings.Contains(msg.Content, "terminal pid=7 last output: ready") {
			t.Fatalf("current detached actions first line should stay compact, got:\n%s", msg.Content)
		}
	}
	if !found {
		t.Fatalf("prompt should include refreshed detached render, got %#v", req.Messages)
	}
}
