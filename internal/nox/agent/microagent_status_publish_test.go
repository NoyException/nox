package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type countingOverviewProvider struct {
	staticOverviewProvider
	calls       int
	speechCalls int
	infoCalls   int
	lastSpeech  string
	lastInfo    string
}

func (p *countingOverviewProvider) UpdateAgentStatus(sid session.ID, status llmreply.AgentStatus, blocked bool, safePoint bool) error {
	p.calls++
	return p.staticOverviewProvider.UpdateAgentStatus(sid, status, blocked, safePoint)
}

func (p *countingOverviewProvider) EmitAgentSpeech(_ session.ID, speech string) error {
	p.speechCalls++
	p.lastSpeech = speech
	return nil
}

func (p *countingOverviewProvider) EmitSessionInfo(_ session.ID, text string) error {
	p.infoCalls++
	p.lastInfo = text
	return nil
}

func TestAgent_PublishStatus_DedupesUnchangedStatus(t *testing.T) {
	provider := &countingOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{
			overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}},
		},
	}
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})

	a.publishStatus(true)
	if provider.calls != 0 {
		t.Fatalf("initial unchanged status should not republish, got %d calls", provider.calls)
	}

	a.local.SelfStatus = llmreply.AgentStatus{State: llmreply.StateWorking, Target: "working", Speech: "started"}
	a.recomputeControlStateLocked()
	a.publishStatus(false)
	a.publishStatus(false)

	if provider.calls != 1 {
		t.Fatalf("unchanged status should publish once, got %d calls", provider.calls)
	}
}

func TestAgent_PublishSpeech_UsesSeparateEmitter(t *testing.T) {
	provider := &countingOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{
			overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}},
		},
	}
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})
	a.publishSpeech("hello")
	if provider.speechCalls != 1 {
		t.Fatalf("speech calls=%d want 1", provider.speechCalls)
	}
	if provider.lastSpeech != "hello" {
		t.Fatalf("speech=%q", provider.lastSpeech)
	}
}

func TestAgent_TryParkNowForExit_FailsFastWhenLocalStateIsBusy(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	a.localMu.Lock()
	defer a.localMu.Unlock()

	start := time.Now()
	if a.TryParkNowForExit() {
		t.Fatal("expected TryParkNowForExit to fail while local state lock is held")
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("TryParkNowForExit blocked for %v", elapsed)
	}
}

func TestAgent_Run_EmitsActionsOutsideLocalLock(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	emitted := make(chan bool, 1)
	go a.RunWithEmit(ctx, func(act action.Action) {
		if act.Kind != action.KindScript {
			return
		}
		locked := a.localMu.TryLock()
		if locked {
			a.localMu.Unlock()
		}
		emitted <- locked
	})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayload(reply("<working_memory>\nrun script\n</working_memory>\n<status>\n<state>working</state>\n<summary>emit script</summary>\n</status>\n<speech>\nstarting script\n</speech>\n<next_wake>0</next_wake>\n<cancel>none</cancel>\nprint(\"hello\")")))}

	select {
	case unlocked := <-emitted:
		if !unlocked {
			t.Fatal("expected emit to run after localMu was released")
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for emitted action")
	}
}

func TestAgent_ParkedAgent_IsNotResumedBySayUntilRuntimeUnparks(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	if !a.TryParkNowForExit() {
		t.Fatal("expected initial idle agent to park immediately")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("resume work")}})}

	select {
	case call := <-requester.ch:
		t.Fatalf("parked agent should not request llm before runtime unpark, got %+v", call)
	case <-time.After(120 * time.Millisecond):
	}

	a.UnparkAfterExitAbort()

	select {
	case call := <-requester.ch:
		msgs := assemblePromptMessages(a.overview(), call.sid, call.req)
		if len(msgs) == 0 {
			t.Fatalf("expected resumed llm request to include prompt messages, got %+v", call.req)
		}
		if got := strings.TrimSpace(msgs[len(msgs)-1].PlainText()); got == "" {
			t.Fatalf("expected resumed llm request to include prompt messages, got %+v", call.req)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected queued SAY to resume only after runtime unpark")
	}
}

func TestAgent_LogDiagnosticSnapshot_PublishesReadableDiagnosticWithProvider(t *testing.T) {
	provider := &countingOverviewProvider{
		staticOverviewProvider: staticOverviewProvider{
			overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}},
		},
	}
	if err := provider.overview.Graph.Add(&session.Session{
		ID:       1,
		Status:   session.StatusRunning,
		Summary:  "t",
		Provider: "openai",
		Model:    "gpt-4o-mini",
	}); err != nil {
		t.Fatalf("add session: %v", err)
	}
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(provider), AgentOptions{})
	a.logDiagnosticSnapshot("req-1")
	if provider.infoCalls != 1 {
		t.Fatalf("info calls=%d want 1", provider.infoCalls)
	}
	for _, want := range []string{
		"diagnostic: agent check",
		"request_id: req-1",
		"provider: openai",
		"model: gpt-4o-mini",
		"blocked: true",
	} {
		if !strings.Contains(provider.lastInfo, want) {
			t.Fatalf("diagnostic info missing %q:\n%s", want, provider.lastInfo)
		}
	}
}
