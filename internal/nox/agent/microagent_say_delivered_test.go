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
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestAgent_SayDelivered_EmittedWhenPendingUserMessageEntersLLMRequest(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	provider := &recordingOverviewProvider{
		overview: &session.Overview{
			Graph:         session.NewGraph(),
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		},
	}
	_ = provider.overview.Graph.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})

	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("hello pending")}}),
	}

	select {
	case call := <-requester.ch:
		if len(assemblePromptMessages(provider.Overview(), call.sid, call.req)) == 0 {
			t.Fatalf("expected llm request messages, got %+v", call.req)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected llm request")
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.hasDelivered("hello pending") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected delivered message to be published when request was built, got %#v", provider.delivered)
}

func TestAgent_RequestDecisionDiscardsAllPendingSayMessages(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	provider := &recordingOverviewProvider{
		overview: &session.Overview{
			Graph:         session.NewGraph(),
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		},
	}
	_ = provider.overview.Graph.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})

	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}}),
	}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}
	calls := requester.Calls()
	if len(calls) == 0 || strings.TrimSpace(calls[0].req.RequestID) == "" {
		t.Fatalf("expected initial request id, got %#v", calls)
	}

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("pending first")}}),
	}
	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("pending second")}}),
	}
	a.Mailbox() <- event.Event{
		Type:    event.TypeLLMResultReady,
		Payload: event.MustMarshalPayload(readyPayloadRequest(calls[0].req.RequestID, "<reply>\n<state>\nrequest_decision\n</state>\n<target>\nneed decision\n</target>\n<speak>\nneed user decision\n</speak>\n</reply>")),
	}

	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.hasDiscarded("pending first") && provider.hasDiscarded("pending second") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if !provider.hasDiscarded("pending first") || !provider.hasDiscarded("pending second") {
		t.Fatalf("expected both pending messages discarded, got %#v", provider.delivered)
	}
	if llmprompt.HasPendingUserMessages(a.local) {
		t.Fatalf("expected all pending user messages cleared, bundles=%#v", a.local.TurnBundles)
	}
}

func TestAgent_Interrupt_DoesNotDiscardDeliveredFutureTurnSay(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	provider := &recordingOverviewProvider{
		overview: &session.Overview{
			Graph:         session.NewGraph(),
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		},
	}
	_ = provider.overview.Graph.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})

	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}}),
	}
	var firstCall llmRequestCall
	select {
	case firstCall = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("next turn")}}),
	}
	a.Mailbox() <- event.Event{
		Type:    event.TypeLLMResultReady,
		Payload: event.MustMarshalPayload(readyPayloadRequest(firstCall.req.RequestID, "<reply>\n<state>\nworking\n</state>\n<target>\ncontinue\n</target>\n</reply>")),
	}

	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected second llm request for queued say")
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.hasDelivered("next turn") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !provider.hasDelivered("next turn") {
		t.Fatalf("expected queued say delivered to second request, got %#v", provider.delivered)
	}

	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}
	time.Sleep(150 * time.Millisecond)

	if provider.hasDiscarded("next turn") {
		t.Fatalf("delivered future-turn say should not be discarded on interrupt, got %#v", provider.delivered)
	}
	if provider.deliveredCount("next turn") != 1 {
		t.Fatalf("expected exactly one delivered event for next turn, got %#v", provider.delivered)
	}
}

type recordingOverviewProvider struct {
	overview  *session.Overview
	delivered []string
	persisted []session.ID
}

func (p *recordingOverviewProvider) Overview() *session.Overview {
	if p.overview == nil {
		p.overview = &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}
	}
	return p.overview
}

func (p *recordingOverviewProvider) UpdateAgentStatus(sid session.ID, status llmreply.AgentStatus, _ bool, _ bool) error {
	overview := p.Overview()
	if overview.AgentStatuses == nil {
		overview.AgentStatuses = map[session.ID]llmreply.AgentStatus{}
	}
	overview.AgentStatuses[sid] = status
	return nil
}

func (p *recordingOverviewProvider) EmitSayDelivered(_ session.ID, message string) error {
	p.delivered = append(p.delivered, message)
	return nil
}

func (p *recordingOverviewProvider) EmitSayDiscarded(_ session.ID, message string, _ string) error {
	p.delivered = append(p.delivered, "__discard__:"+message)
	return nil
}

func (p *recordingOverviewProvider) EmitContinueDelivered(_ session.ID) error {
	p.delivered = append(p.delivered, "__continue__")
	return nil
}

func (p *recordingOverviewProvider) PersistSessionState(sid session.ID) error {
	p.persisted = append(p.persisted, sid)
	return nil
}

func (p *recordingOverviewProvider) deliveredCount(message string) int {
	count := 0
	for _, item := range p.delivered {
		if item == message {
			count++
		}
	}
	return count
}

func (p *recordingOverviewProvider) continueDeliveredCount() int {
	return p.deliveredCount("__continue__")
}

func (p *recordingOverviewProvider) hasDelivered(message string) bool {
	for _, item := range p.delivered {
		if item == message {
			return true
		}
	}
	return false
}

func (p *recordingOverviewProvider) hasDiscarded(message string) bool {
	for _, item := range p.delivered {
		if item == "__discard__:"+message {
			return true
		}
	}
	return false
}

func (p *recordingOverviewProvider) persistCount(sid session.ID) int {
	count := 0
	for _, item := range p.persisted {
		if item == sid {
			count++
		}
	}
	return count
}

func TestAgent_QueuedPendingSayRequestsPersistence(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	provider := &recordingOverviewProvider{
		overview: &session.Overview{
			Graph:         session.NewGraph(),
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		},
	}
	_ = provider.overview.Graph.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})

	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}}),
	}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("queued while inflight")}}),
	}

	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.persistCount(1) > 0 && llmprompt.HasPendingUserMessages(a.local) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected queued pending say to request persistence, persisted=%v bundles=%#v", provider.persisted, a.local.TurnBundles)
}

func TestAgent_CompletedActionProgressRequestsPersistence(t *testing.T) {
	provider := &recordingOverviewProvider{
		overview: &session.Overview{
			Graph:         session.NewGraph(),
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		},
	}
	_ = provider.overview.Graph.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "t"})

	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{
		Type: event.TypeActionProgress,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			Kind:     string(action.KindScript),
			ActionID: 7,
			Status:   string(tool.StatusCompleted),
			Summary:  "script done",
		}),
	}

	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.persistCount(1) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected completed action progress to request persistence, persisted=%v", provider.persisted)
}
