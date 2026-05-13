package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type detachedUpdateOverviewProvider struct {
	staticOverviewProvider
	state       session.DetachedActionState
	rendered    session.DetachedActionRender
	calls       int
	cancelCalls []uint64
}

func (p *detachedUpdateOverviewProvider) UpdateDetachedAction(_ context.Context, _ uint64, _ map[string]any) (session.DetachedActionState, session.DetachedActionRender, error) {
	p.calls++
	return p.state, p.rendered, nil
}

func (p *detachedUpdateOverviewProvider) CancelDetachedAction(_ context.Context, actionID uint64, _ map[string]any) error {
	p.cancelCalls = append(p.cancelCalls, actionID)
	return nil
}

func TestAgent_ActionProgress_TracksLiveAttachedActionInPendingSet(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.RunWithEmit(ctx, func(act action.Action) {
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
		ExecutionMode: string(action.ExecutionAsync),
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
		if _, ok := a.pendingActionIDs[1]; ok {
			if len(a.local.FlattenActionEvents()) != 0 {
				t.Fatalf("running action should not be stored in action history, got events=%#v", a.local.FlattenActionEvents())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected running attached action in pendingActionIDs, got %#v", a.pendingActionIDs)
}

func TestAgent_Stop_KeepsPendingAttachedActionsRunning(t *testing.T) {
	provider := &detachedUpdateOverviewProvider{}
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeActionStart, Payload: event.MustMarshalPayload(event.ActionStartPayload{
		ActionID:      11,
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
	})}
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      11,
		Status:        string(tool.StatusRunning),
		RenderKey:     "terminal:11",
		Summary:       "terminal pid=11 running",
		Display:       "[received] < (no output yet)\n[status] still running",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 11,
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := a.pendingActionIDs[11]; ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := a.pendingActionIDs[11]; !ok {
		t.Fatalf("expected running attached action before stop, pending=%#v", a.pendingActionIDs)
	}

	a.Mailbox() <- event.Event{Type: event.TypeStopRequested, Payload: event.MustMarshalPayload(event.StopRequestedPayload{Reason: "pause"})}

	time.Sleep(150 * time.Millisecond)
	if len(provider.cancelCalls) != 0 {
		t.Fatalf("expected stop not to cancel attached actions, cancelCalls=%v", provider.cancelCalls)
	}
	if _, ok := a.pendingActionIDs[11]; !ok {
		t.Fatalf("expected stop to keep running attached action live, pending=%#v", a.pendingActionIDs)
	}
}

func TestAgent_Interrupt_CancelsPendingAttachedActionsAndWaitsForSafepoint(t *testing.T) {
	provider := &detachedUpdateOverviewProvider{}
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeActionStart, Payload: event.MustMarshalPayload(event.ActionStartPayload{
		ActionID:      11,
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
	})}
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      11,
		Status:        string(tool.StatusRunning),
		RenderKey:     "terminal:11",
		Summary:       "terminal pid=11 running",
		Display:       "[received] < (no output yet)\n[status] still running",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 11,
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := a.pendingActionIDs[11]; ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := a.pendingActionIDs[11]; !ok {
		t.Fatalf("expected running attached action before interrupt, pending=%#v", a.pendingActionIDs)
	}

	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}

	deadline = time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(provider.cancelCalls) == 1 && provider.cancelCalls[0] == 11 && a.local.SelfStatus.State == llmreply.StateIdle && a.statusBlocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected interrupt to request cancellation and move into interrupted idle state, cancelCalls=%v blocked=%v statusBlocked=%v pending=%v", provider.cancelCalls, a.blocked, a.statusBlocked, a.pendingActionIDs)
}

func TestAgent_ActionProgress_StoresInstantSummaryIntoLocalContextEvents(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:     string(action.KindSay),
		Name:     "say",
		ActionID: 1,
		Status:   "completed",
		Summary:  "say delivered to session 2",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		for _, item := range a.local.FlattenActionEvents() {
			if item.ActionID == 1 && item.EventKind == ActionEventKindResult && strings.Contains(item.Summary, "say delivered to session 2") && a.local.ActionUpdatedTurns[1] == 0 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected completed action event in local context, got %#v", a.local.FlattenActionEvents())
}

func TestAgent_ActionProgress_ErroredResultStoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.RunWithEmit(ctx, func(act action.Action) {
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

func TestAgent_ActionProgress_ScriptWithPlanOutputStillKeepsScriptDisplayHistory(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	a.local.CurrentTurn = 1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:     string(action.KindScript),
		Name:     "starlark",
		ActionID: 7,
		Status:   "completed",
		Summary:  "starlark script completed with 1 log line(s)",
		Display:  "created plan",
		Output: map[string]any{
			"plan": map[string]any{
				"items": []any{
					map[string]any{"step": "1111", "status": "Pending"},
					map[string]any{"step": "2222", "status": "Pending"},
				},
			},
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.PlanState.Items) == 2 {
			for _, item := range a.local.FlattenActionEvents() {
				if item.ActionID == 7 && item.EventKind == ActionEventKindResult && item.Display == "created plan" {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected script display to be preserved alongside plan update, plan=%#v events=%#v", a.local.PlanState, a.local.FlattenActionEvents())
}

func TestAgent_ActionTimeout_StoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.RunWithEmit(ctx, func(act action.Action) {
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

func TestAgent_ActionStartForTrackedAsync_DoesNotBlockNextLLMAfterReplyScriptSettles(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, func(act action.Action) {
		if act.Kind != action.KindScript {
			return
		}
		a.Mailbox() <- event.Event{Type: event.TypeActionStart, Payload: event.MustMarshalPayload(event.ActionStartPayload{
			Kind:          string(action.KindTerminal),
			ActionID:      1,
			Name:          "terminal",
			ExecutionMode: string(action.ExecutionAsync),
			Visibility:    string(action.VisibilityAttached),
			ClosePolicy:   string(action.ClosePolicyManual),
		})}
	}))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{
		Parts: []content.Part{content.TextPart("start working")},
	})}

	select {
	case <-requester.ch:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("expected first llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(
		"agent:1:session:1:req:1",
		reply(""+
			"<working_memory>\nlaunch terminal and wait for its first visible state.\n</working_memory>\n"+
			"<status>\n<state>working</state>\n<summary>start terminal</summary>\n</status>\n"+
			"<next_wake>0</next_wake>\n"+
			"<cancel>none</cancel>\n"+
			"term.run(content=\"echo ready\", terminal_type=\"powershell.exe\")"),
	))}

	time.Sleep(300 * time.Millisecond)
	if calls := requester.Calls(); len(calls) < 2 {
		t.Fatalf("llm requests before first action progress = %d, want at least 2 once reply-script wait is cleared", len(calls))
	}
	if a.awaitingReplyScriptResult {
		t.Fatal("expected tracked tool action start not to re-enter reply-script wait")
	}
	if a.blocked && !a.llmInFlight {
		t.Fatalf("expected any remaining block after tracked tool action start to come only from the next llm request, blocked=%v llmInFlight=%v status=%+v", a.blocked, a.llmInFlight, a.local.SelfStatus)
	}

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		ActionID:      1,
		Name:          "terminal",
		Status:        string(tool.StatusRunning),
		Summary:       "terminal pid=7 running",
		RenderKey:     "terminal:7",
		Display:       "[received] < (no output yet)\n[status] still running",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 7,
		},
	})}

	select {
	case <-requester.ch:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("expected follow-up llm request after first action progress")
	}
}

func disabledTestAgent_LLMResultReady_StopOnNonRunningIDsKeepsActionHistory(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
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
	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, got, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(
		reply("" +
			"<working_memory>\n关键整理已完成；下一轮如果没有新输入则保持空闲，不必重新处理旧日志。\n</working_memory>\n" +
			"<status>\n<state>idle</state>\n<summary>completed key cleanup</summary>\n</status>\n<speech>Completed key cleanup and confirmed only the latest logs need to remain for follow-up, so the old logs are removed and the agent is now waiting idle for the next input.</speech>\n" +
			"<next_wake>1s</next_wake>\n" +
			"<cancel>A1, A3</cancel>"),
	))}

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
				bundle.Reply != nil &&
				strings.TrimSpace(bundle.Reply.Status.Speech) != "" &&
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
	a := NewAgent(1, 1, nil, AgentOptions{})
	a.lastLLMRequestUnix = 1710000200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\nkeep the verified facts and continue from the new filesystem result next turn.\n</working_memory>\n<status>\n<state>idle</state>\n<summary>waiting after storing memory</summary>\n</status>\n<speech>waiting after the new filesystem result was incorporated</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")))}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) == 1 {
			entry := a.local.TurnBundles[0]
			if entry.Reply != nil &&
				entry.Reply.Status.State == llmreply.StateIdle &&
				strings.Contains(entry.Reply.Status.Speech, "new filesystem result was incorporated") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected accepted assistant reply to be stored, got %#v", a.local.TurnBundles)
}

func TestAgent_LLMResultReady_StoresAcceptedAssistantReplyForResponsesJSON(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	a.lastLLMRequestUnix = 1710000200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload("{\n  \"state\": \"idle\",\n  \"target\": \"waiting after storing memory\",\n  \"speak\": \"waiting after the new filesystem result was incorporated\"\n}"))}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) == 1 {
			entry := a.local.TurnBundles[0]
			if entry.Reply != nil &&
				entry.Reply.Status.State == llmreply.StateIdle &&
				strings.Contains(entry.Reply.Status.Speech, "new filesystem result was incorporated") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected accepted assistant JSON reply to be stored, got %#v", a.local.TurnBundles)
}

func TestAgent_LLMResultReady_StoresCanonicalAssistantReplyWithoutTrailingTail(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload("<reply>\n<state>\nidle\n</state>\n<target>\nwaiting\n</target>\n<speak>\nwaiting\n</speak>\n</reply>\ntrailing tail should be dropped"))}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) == 1 {
			entry := a.local.TurnBundles[0]
			if entry.Reply != nil {
				rendered := renderReply(t, llmreply.ProtocolXMLReply, entry.Reply)
				if strings.Contains(rendered, "trailing tail") {
					t.Fatalf("assistant reply kept trailing tail: %q", rendered)
				}
				if !strings.HasSuffix(strings.TrimSpace(rendered), "</reply>") {
					t.Fatalf("assistant reply=%q", rendered)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected canonical assistant reply to be stored, got %#v", a.local.TurnBundles)
}

func TestAgent_LLMResultReady_StoresOnlyFirstReplyFromConcatenatedBoundary(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload("<reply>\n<state>\nidle\n</state>\n<target>\nfirst\n</target>\n<speak>\nfirst reply\n</speak>\n</reply><reply>\n<state>\nidle\n</state>\n<target>\nsecond\n</target>\n<speak>\nsecond reply\n</speak>\n</reply>"))}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) == 1 {
			entry := a.local.TurnBundles[0]
			if entry.Reply != nil {
				rendered := renderReply(t, llmreply.ProtocolXMLReply, entry.Reply)
				if strings.Contains(rendered, "second reply") || strings.Contains(rendered, "<target>\nsecond\n</target>") {
					t.Fatalf("assistant reply kept concatenated second reply: %q", rendered)
				}
				if !strings.Contains(rendered, "first reply") {
					t.Fatalf("assistant reply=%q", rendered)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected first accepted assistant reply to be stored, got %#v", a.local.TurnBundles)
}

func TestAgent_ActionProgress_RunningAttachedActionStaysPendingAndOutOfHistory(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	a.pendingActionIDs[7] = struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})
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
		if _, ok := a.pendingActionIDs[7]; ok && len(a.local.FlattenActionEvents()) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected running update to stay pending and out of history, got pending=%#v events=%#v", a.pendingActionIDs, a.local.FlattenActionEvents())
}

func TestAgent_ActionProgress_CompletedAttachedActionLeavesPendingSet(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})
	a.Mailbox() <- event.Event{Type: event.TypeActionStart, Payload: event.MustMarshalPayload(event.ActionStartPayload{
		ActionID:      7,
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
	})}
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      7,
		Status:        string(tool.StatusRunning),
		RenderKey:     "terminal:7",
		Summary:       "terminal pid=7 running",
		Display:       "[received] < still running\n[status] still running",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 7,
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := a.pendingActionIDs[7]; ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := a.pendingActionIDs[7]; !ok {
		t.Fatalf("expected running attached action to be tracked before completion, pending=%#v", a.pendingActionIDs)
	}

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      7,
		Status:        string(tool.StatusCompleted),
		RenderKey:     "terminal:7",
		Summary:       "terminal pid=7 completed",
		Display:       "[received] < ok\n[status] completed",
		ExecutionMode: string(action.ExecutionAsync),
		Visibility:    string(action.VisibilityAttached),
		ClosePolicy:   string(action.ClosePolicyManual),
		Output: map[string]any{
			"pid": 7,
		},
	})}

	deadline = time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := a.pendingActionIDs[7]; ok {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		for _, item := range a.local.FlattenActionEvents() {
			if item.ActionID == 7 && item.EventKind == ActionEventKindResult && item.Status == string(tool.StatusCompleted) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected completed attached action to leave pending set and enter history, pending=%#v events=%#v", a.pendingActionIDs, a.local.FlattenActionEvents())
}

func TestAgent_BuildLLMRequest_CompletedPendingTerminalMovesIntoActionEvents(t *testing.T) {
	overview := &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}
	_ = overview.Graph.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})
	provider := &detachedUpdateOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{overview: overview},
		state: session.DetachedActionState{
			ActionID:  7,
			Name:      "terminal",
			RenderKey: "terminal:7",
			Status:    string(tool.StatusCompleted),
			Summary:   "terminal pid=7 completed",
			Snapshot: map[string]any{
				"pid":          7,
				"running":      false,
				"exited":       true,
				"recent_lines": []string{"[sent] > go test ./...", "[received] < ok"},
			},
		},
		rendered: session.DetachedActionRender{
			ActionID:  7,
			RenderKey: "terminal:7",
			Summary:   "terminal pid=7 completed",
			Display:   "[sent] > go test ./...\n[received] < ok\n[status] completed",
			Output: map[string]any{
				"display": "[sent] > go test ./...\n[received] < ok\n[status] completed",
			},
		},
	}
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})
	a.pendingActionIDs[7] = struct{}{}
	a.local.ActionPolicies = map[uint64]ActionPolicySnapshot{
		7: {
			ExecutionMode: string(action.ExecutionAsync),
			Visibility:    string(action.VisibilityAttached),
			ClosePolicy:   string(action.ClosePolicyManual),
		},
	}

	_ = a.buildLLMRequest(context.Background())
	if len(a.pendingActionIDs) != 0 {
		t.Fatalf("expected completed terminal to be removed from pending live actions, got %#v", a.pendingActionIDs)
	}
	for _, item := range a.local.FlattenActionEvents() {
		if item.ActionID == 7 && item.EventKind == ActionEventKindResult && strings.Contains(item.Display, "[status] completed") {
			return
		}
	}
	t.Fatalf("expected completed terminal to move into action events, got %#v", a.local.FlattenActionEvents())
}

func TestAgent_ActionProgress_TerminalReusePIDMarksOlderResultStale(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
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

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      8,
		Status:        string(tool.StatusRunning),
		RenderKey:     "terminal:123",
		Summary:       "terminal pid=123 running",
		Display:       "[sent] > go test ./pkg/...\n[received] < (no output yet)\n[status] still running",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionAsync),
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
