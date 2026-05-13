package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestAgent_SayAndOverview_DoNotCrash(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(1)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("hello from parent")}})}

	select {
	case call := <-requester.ch:
		if call.sid != 1 {
			t.Fatalf("unexpected llm request routing: %+v", call)
		}
		if len(assemblePromptMessages(&session.Overview{Graph: g}, call.sid, call.req)) == 0 {
			t.Fatalf("expected llm request messages, got %+v", call.req)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}
}

func TestAgent_Wake_WaitsWithoutIncomingPrompt(t *testing.T) {
	a := NewAgent(1, session.ID(1), nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	select {
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_StaysIdleUntilSay(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(1)
	a := NewAgent(1, session.ID(1), newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(_ action.Action) {})

	select {
	case call := <-requester.ch:
		t.Fatalf("expected no llm request while startup remains idle, got %+v", call)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestAgent_Wake_RequestsLLMAfterOverviewAndSay(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(1)
	a := NewAgent(1, session.ID(1), newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(_ action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("continue")}})}

	select {
	case call := <-requester.ch:
		if call.sid != 1 {
			t.Fatalf("unexpected llm request routing: %+v", call)
		}
		if len(assemblePromptMessages(&session.Overview{Graph: g}, call.sid, call.req)) == 0 {
			t.Fatalf("expected llm request messages, got %+v", call.req)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}
}

func TestAgent_BuildLLMRequest_OrdersInflightUserSayAfterPreviousAssistantTurn(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})
	requester := newRecordingLLMRequester(2)
	a := NewAgent(1, session.ID(1), newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(_ action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var first llmRequestCall
	select {
	case first = <-requester.ch:
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for first llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("follow-up after in-flight request")}})}
	time.Sleep(100 * time.Millisecond)
	if len(requester.Calls()) != 1 {
		t.Fatalf("follow-up say during in-flight should not issue a second llm request yet, got %d calls", len(requester.Calls()))
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(first.req.RequestID, reply("<working_memory>\ncontinue from the previous start message.\n</working_memory>\n<status>\n<state>idle</state>\n<summary>processed first request</summary>\n</status>\n<speech>first request handled</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>")))}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) >= 2 && a.local.TurnBundles[0].Reply != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(a.local.TurnBundles) < 2 || a.local.TurnBundles[0].Reply == nil {
		t.Fatalf("expected stored turn bundle history after first reply, got %#v", a.local.TurnBundles)
	}
	req := a.buildLLMRequest(context.Background())
	msgs := assemblePromptMessages(a.overview(), a.sessionID, req)

	assistantIdx := -1
	userIdx := -1
	for i, msg := range msgs {
		if msg.Role == "assistant" && strings.Contains(msg.PlainText(), "first request handled") {
			assistantIdx = i
		}
		if msg.Role == "user" && msg.PlainText() == "follow-up after in-flight request" {
			userIdx = i
		}
	}
	if assistantIdx == -1 || userIdx == -1 {
		t.Fatalf("expected next request to contain previous assistant reply and follow-up user say, got %#v", msgs)
	}
	if assistantIdx >= userIdx {
		t.Fatalf("expected in-flight user say to appear after previous assistant reply, got assistantIdx=%d userIdx=%d messages=%#v", assistantIdx, userIdx, msgs)
	}
}
