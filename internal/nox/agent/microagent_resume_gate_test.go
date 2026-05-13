package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	toolstatus "github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestAgent_WorkingScriptResumeDoesNotBeatQueuedActionEventsOrApprovalBlocking(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "root"})
	requester := newRecordingLLMRequester(16)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, func(act action.Action) {
		if act.Kind != action.KindScript {
			return
		}
		a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			Kind:     string(action.KindSession),
			ActionID: 1,
			Name:     "session",
			Status:   "completed",
			Summary:  "session deleted",
		})}
		a.Mailbox() <- event.Event{Type: event.TypePermissionRequested, Payload: event.MustMarshalPayload(event.PermissionRequestedPayload{
			ActionID: 2,
			Tool:     "code.apply_patch",
			Reason:   "write access denied by scope",
			Target:   "user",
		})}
	}))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\napply the regular update, then wait for the patch permission.\n</working_memory>\n<status>\n<state>working</state>\n<summary>mixed actions</summary>\n</status>\n<speech>regular session update can complete now, while the file edit must wait for permission</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)\ncode.apply_patch(content=r\"\"\"*** Begin Patch\n*** Update File: foo.txt\n@@\n-old\n+new\n*** End Patch\"\"\")")))}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.approvalBlocked && a.blocked && hasActionEventSummary(a.local.FlattenActionEvents(), ActionEventKindResult, "session deleted") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.approvalBlocked || !a.blocked {
		t.Fatalf("expected approval blocking after script permission request, got blocked=%v approvalBlocked=%v", a.blocked, a.approvalBlocked)
	}
	if !hasActionEventSummary(a.local.FlattenActionEvents(), ActionEventKindResult, "session deleted") {
		t.Fatalf("expected normal action result event to land before next llm, got %#v", a.local.FlattenActionEvents())
	}

	time.Sleep(150 * time.Millisecond)
	if got := len(requester.Calls()); got != 1 {
		t.Fatalf("expected queued approval blocking to prevent immediate follow-up llm, got %d calls", got)
	}
}

func TestAgent_WorkingScriptImmediatelyResumesLLMWhenUnblocked(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "root"})
	requester := newRecordingLLMRequester(16)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	start := time.Now()
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\nkeep moving without waiting for supervisor input.\n</working_memory>\n<status>\n<state>working</state>\n<summary>continue autonomous execution</summary>\n</status>\n<speech>the next direct step is already clear, so execution should continue immediately</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>\nprint(\"step complete\")")))}

	select {
	case <-requester.ch:
		if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
			t.Fatalf("expected immediate follow-up llm request after unblocked working script, got %v", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected immediate follow-up llm request")
	}
}

func TestAgent_WorkingReplyWithoutScriptImmediatelyResumesLLM(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "root"})
	requester := newRecordingLLMRequester(16)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	start := time.Now()
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\nkeep moving with the next reasoning step.\n</working_memory>\n<status>\n<state>working</state>\n<summary>continue autonomous execution</summary>\n</status>\n<speech>the next reasoning step is already clear, so continue immediately</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>")))}

	select {
	case <-requester.ch:
		if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
			t.Fatalf("expected immediate follow-up llm request after unblocked working reply, got %v", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected immediate follow-up llm request")
	}
}

func TestAgent_WorkingScriptFailureImmediatelyResumesLLM(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "root"})
	requester := newRecordingLLMRequester(16)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	emittedActions := make(chan action.Action, 8)
	go a.RunWithEmit(ctx, func(act action.Action) {
		emittedActions <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, reply("<working_memory>\ntry the script, and if it fails keep reasoning immediately.\n</working_memory>\n<status>\n<state>working</state>\n<summary>keep moving</summary>\n</status>\n<speech>attempt the script, then continue reasoning if it fails</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>\nprint(\"step\")")))}

	var emitted action.Action
	select {
	case emitted = <-emittedActions:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("expected script action emission")
	}
	if emitted.Kind != action.KindScript || emitted.Script == nil {
		t.Fatalf("expected script action, got %#v", emitted)
	}

	meta := parseGeneratedReplyScriptMeta(t, emitted.Script.Source)
	start := time.Now()
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:    string(action.KindScript),
		Name:    "starlark",
		Status:  string(toolstatus.StatusErrored),
		Summary: "starlark script errored",
		Output: map[string]any{
			"nox": meta,
		},
	})}

	select {
	case <-requester.ch:
		if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
			t.Fatalf("expected immediate follow-up llm request after script failure, got %v", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected immediate follow-up llm request after script failure")
	}
}

func hasActionEventSummary(items []ActionEventEntry, kind ActionEventKind, needle string) bool {
	for _, item := range items {
		if item.EventKind == kind && strings.Contains(item.Summary, needle) {
			return true
		}
	}
	return false
}
