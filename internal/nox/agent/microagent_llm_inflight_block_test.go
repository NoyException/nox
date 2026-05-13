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

func TestAgent_LLMInFlight_BlocksUntilLLMResponse(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("continue")}})}

	select {
	case call := <-requester.ch:
		if call.sid != 1 || len(assemblePromptMessages(a.overview(), call.sid, call.req)) == 0 {
			t.Fatalf("expected initial llm request, got %+v", call)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.llmInFlight && a.blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected llmInFlight to act as blocking source, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
}

func TestAgent_LLMInFlight_IsOnlyClearedByLLMResponse(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("continue")}})}
	a.Mailbox() <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{ActionID: 1, Tool: "terminal", Reason: "approved"})}
	time.Sleep(100 * time.Millisecond)
	if !a.llmInFlight || !a.blocked {
		t.Fatalf("expected non-LLM events not to clear llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
	}

	calls := requester.Calls()
	if len(calls) == 0 || strings.TrimSpace(calls[0].req.RequestID) == "" {
		t.Fatalf("expected recorded llm request id, got %#v", calls)
	}
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(calls[0].req.RequestID, reply("<working_memory>\nuncertainty resolved; continue the planned delete now and verify the outcome next turn.\n</working_memory>\n<status>\n<state>working</state>\n<summary>resumed after llm response</summary>\n</status>\n<speech>the response removed the temporary uncertainty, so execution can continue immediately with the next planned step</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")))}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.local.SelfStatus.Target == "resumed after llm response" && len(requester.Calls()) >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected llm response to settle the old in-flight request and allow the next one, got blocked=%v llmInFlight=%v calls=%d status=%q", a.blocked, a.llmInFlight, len(requester.Calls()), a.local.SelfStatus.Target)
}

func TestAgent_LLMResultReady_IgnoresMismatchedRequestID(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}
	if strings.TrimSpace(call.req.RequestID) == "" {
		t.Fatalf("expected non-empty request id, got %+v", call.req)
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest("agent:1:session:1:req:999", reply("<working_memory>\nwrong response\n</working_memory>\n<status>\n<state>working</state>\n<summary>wrong</summary>\n</status>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")))}
	time.Sleep(100 * time.Millisecond)
	if !a.llmInFlight {
		t.Fatalf("mismatched request id should be ignored, got llmInFlight=%v", a.llmInFlight)
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, reply("<working_memory>\ncorrect response\n</working_memory>\n<status>\n<state>working</state>\n<summary>correct</summary>\n</status>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")))}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.local.SelfStatus.Target == "correct" && len(requester.Calls()) >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected matching request id to settle the old request and continue, got llmInFlight=%v calls=%d status=%q", a.llmInFlight, len(requester.Calls()), a.local.SelfStatus.Target)
}

func TestAgent_LLMResultReady_EmptyResponseDoesNotAdvanceTurnAndRetries(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var first llmRequestCall
	select {
	case first = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(first.req.RequestID, " \n\t\r\n "))}

	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(requester.Calls()) >= 2 && a.local.CurrentTurn == 0 {
			if a.local.SelfStatus.Target == "LLM returned empty response; retrying" && len(a.local.TurnBundles) == 1 && a.local.TurnBundles[0].Reply == nil {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected empty llm response to avoid advancing turn and trigger retry, got turn=%d bundles=%#v calls=%d status=%q parse_errors=%#v", a.local.CurrentTurn, a.local.TurnBundles, len(requester.Calls()), a.local.SelfStatus.Target, a.local.LLMParseErrors)
}

func TestAgent_LLMInFlight_StacksWithOtherBlockingSources(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, autoCompleteReplyScripts(t, a, nil, nil))

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var first llmRequestCall
	select {
	case first = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(first.req.RequestID, reply("<working_memory>\nawait the parent choice; once it arrives, continue from the selected branch.\n</working_memory>\n<status>\n<state>request_decision</state>\n<summary>need parent choice</summary>\n</status>\n<speech>the next step depends on a parent decision between multiple valid paths, so the agent should block after the response</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")))}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.statusBlocked && a.blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.statusBlocked || !a.blocked {
		t.Fatalf("expected status blocking after llm response, got blocked=%v statusBlocked=%v", a.blocked, a.statusBlocked)
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("continue")}})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.llmInFlight {
			break
		}
		select {
		case <-requester.ch:
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !a.llmInFlight || !a.blocked {
		t.Fatalf("expected follow-up LLM request to restore llmInFlight blocking, got blocked=%v llmInFlight=%v", a.blocked, a.llmInFlight)
	}
}

func TestAgent_LLMFailed_TimeoutAbortsAndEmptySayRecovers(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}
	beforeFailure := a.local.SelfStatus

	a.Mailbox() <- event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(event.LLMFailedPayload{
		RequestID: requester.Calls()[0].req.RequestID,
		Provider:  "openai",
		Model:     "gpt-4o-mini",
		Reason:    "context deadline exceeded",
		Retryable: true,
	})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && a.blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.llmInFlight || !a.blocked || a.local.SelfStatus != beforeFailure {
		t.Fatalf("expected timeout to clear llmInFlight while preserving semantic status, got blocked=%v llmInFlight=%v status=%+v want=%+v", a.blocked, a.llmInFlight, a.local.SelfStatus, beforeFailure)
	}

	before := len(a.local.TurnBundles)
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("")}})}

	deadline = time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.local.SelfStatus.State == llmreply.StateWorking {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.local.SelfStatus.State != llmreply.StateWorking {
		t.Fatalf("expected empty SAY to recover idle-blocked agent to working, got %q", a.local.SelfStatus.State)
	}
	if len(a.local.TurnBundles) != before {
		t.Fatalf("expected empty SAY not to append dialogue history, got before=%d after=%d", before, len(a.local.TurnBundles))
	}
}

func TestAgent_QueuedUserMessagesStayFIFOAfterTimeoutRecovery(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}
	beforeFailure := a.local.SelfStatus

	a.Mailbox() <- event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(event.LLMFailedPayload{
		RequestID: requester.Calls()[0].req.RequestID,
		Provider:  "openai",
		Model:     "gpt-4o-mini",
		Reason:    "context deadline exceeded",
		Retryable: true,
	})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && a.blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.llmInFlight || !a.blocked || a.local.SelfStatus != beforeFailure {
		t.Fatalf("expected timeout to leave agent blocked without mutating semantic status, got blocked=%v llmInFlight=%v status=%+v want=%+v", a.blocked, a.llmInFlight, a.local.SelfStatus, beforeFailure)
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("pending first")}})}
	a.Mailbox() <- event.Event{Type: event.TypeContinueRequested, Payload: event.MustMarshalPayload(event.ContinueRequestedPayload{})}
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("pending second")}})}

	deadline = time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.local.SelfStatus.State == llmreply.StateWorking && len(a.local.TurnBundles) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	var got []string
	for _, bundle := range a.local.TurnBundles {
		for _, msg := range bundle.UserMessages {
			got = append(got, msg.Summary())
		}
	}
	want := []string{"first", "pending first", "pending second"}
	if len(got) != len(want) {
		t.Fatalf("user message count=%d want=%d bundles=%#v", len(got), len(want), a.local.TurnBundles)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("user message order=%#v want=%#v bundles=%#v", got, want, a.local.TurnBundles)
		}
	}
	pendingAdjacent := false
	for i := 0; i+1 < len(got); i++ {
		if got[i] == "pending first" && got[i+1] == "pending second" {
			pendingAdjacent = true
			break
		}
	}
	if !pendingAdjacent {
		t.Fatalf("expected queued pending messages to stay adjacent after recovery, got=%#v bundles=%#v current_turn=%d", got, a.local.TurnBundles, a.local.CurrentTurn)
	}
}

func TestAgent_ContinueWhileRunning_IsIgnored(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeContinueRequested, Payload: event.MustMarshalPayload(event.ContinueRequestedPayload{})}
	time.Sleep(100 * time.Millisecond)

	if a.pendingContinueDelivery {
		t.Fatal("expected continue while running to be ignored")
	}
	if !a.llmInFlight {
		t.Fatal("expected original llm request to remain in flight")
	}
}

func TestAgent_AbortedRecovery_DoesNotRedeliverEarlierPendingSay(t *testing.T) {
	requester := newRecordingLLMRequester(8)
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

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.deliveredCount("first") == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(event.LLMFailedPayload{
		RequestID: requester.Calls()[0].req.RequestID,
		Provider:  "openai",
		Model:     "gpt-4o-mini",
		Reason:    "context deadline exceeded",
		Retryable: true,
	})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && a.blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("second")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected recovery llm request")
	}

	deadline = time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.deliveredCount("second") == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := provider.deliveredCount("first"); got != 1 {
		t.Fatalf("first delivered count=%d want 1, delivered=%#v", got, provider.delivered)
	}
	if got := provider.deliveredCount("second"); got != 1 {
		t.Fatalf("second delivered count=%d want 1, delivered=%#v", got, provider.delivered)
	}
}

func TestAgent_InputBlockedRecovery_AlsoDeliversQueuedPendingSay(t *testing.T) {
	requester := newRecordingLLMRequester(8)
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

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("first")}})}
	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(event.LLMFailedPayload{
		RequestID: requester.Calls()[0].req.RequestID,
		Provider:  "openai",
		Model:     "gpt-4o-mini",
		Reason:    "context deadline exceeded",
		Retryable: true,
	})}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && a.blocked && a.statusBlocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	a.localMu.Lock()
	a.local.TurnBundles = append(a.local.TurnBundles, TurnBundle{
		Turn:         a.local.CurrentTurn + 1,
		UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("second")}}},
	})
	a.localMu.Unlock()
	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("resume")}})}

	select {
	case <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected recovery llm request")
	}

	deadline = time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.continueDeliveredCount() == 0 && provider.deliveredCount("second") == 1 && provider.deliveredCount("resume") == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected explicit input plus queued say delivery, continues=%d delivered=%#v", provider.continueDeliveredCount(), provider.delivered)
}

func TestAgent_Stop_AllowsInflightLLMResponseAndBlocksNextAutomaticRequest(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	got := make(chan action.Action, 4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeStopRequested, Payload: event.MustMarshalPayload(event.StopRequestedPayload{Reason: "pause"})}
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, reply("<working_memory>\nfinish the current reasoning turn, then pause for user input before the next one.\n</working_memory>\n<status>\n<state>working</state>\n<summary>current step done</summary>\n</status>\n<speech>finished the current reasoning turn and should now stay paused</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")))}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && a.local.SelfStatus.State == llmreply.StateWorking && a.local.SelfStatus.Target == "current step done" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.statusBlocked || a.local.SelfStatus.State != llmreply.StateWorking || a.local.SelfStatus.Target != "current step done" {
		t.Fatalf("expected stop to block the next llm request while preserving semantic status, got blocked=%v statusBlocked=%v state=%q target=%q", a.blocked, a.statusBlocked, a.local.SelfStatus.State, a.local.SelfStatus.Target)
	}
	if len(requester.Calls()) != 1 {
		t.Fatalf("expected stop to prevent follow-up llm request, calls=%d", len(requester.Calls()))
	}
	if len(a.local.TurnBundles) != 1 || a.local.TurnBundles[0].Reply == nil {
		t.Fatalf("expected stop to retain the accepted llm reply, got bundles=%#v", a.local.TurnBundles)
	}
	select {
	case act := <-got:
		t.Fatalf("expected no script emission for reply without script, got %+v", act)
	default:
	}
}

func TestAgent_Stop_ImmediatelyBlocksWhenNoLLMIsInFlight(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeStopRequested, Payload: event.MustMarshalPayload(event.StopRequestedPayload{Reason: "pause"})}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && a.local.SelfStatus.State == llmreply.StateIdle && a.local.SelfStatus.Target == "Agent initialized and idle" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.statusBlocked || a.local.SelfStatus.State != llmreply.StateIdle || a.local.SelfStatus.Target != "Agent initialized and idle" {
		t.Fatalf("expected stop without in-flight work to pause immediately while preserving semantic status, got blocked=%v statusBlocked=%v state=%q target=%q", a.blocked, a.statusBlocked, a.local.SelfStatus.State, a.local.SelfStatus.Target)
	}
	if len(requester.Calls()) != 0 {
		t.Fatalf("expected stop without user input not to request llm, calls=%d", len(requester.Calls()))
	}
}

func TestAgent_Interrupt_DiscardsMatchingInflightLLMResponse(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	got := make(chan action.Action, 4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}
	beforeInterrupt := a.local.SelfStatus

	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && a.local.SelfStatus == beforeInterrupt {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.statusBlocked || a.local.SelfStatus != beforeInterrupt {
		t.Fatalf("expected interrupt to preserve semantic status while blocking, got blocked=%v statusBlocked=%v status=%+v want=%+v", a.blocked, a.statusBlocked, a.local.SelfStatus, beforeInterrupt)
	}

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, reply("<working_memory>\nlate response should be discarded after interrupt.\n</working_memory>\n<status>\n<state>working</state>\n<summary>late reply</summary>\n</status>\n<speech>late reply should not land</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")))}

	time.Sleep(150 * time.Millisecond)
	select {
	case act := <-got:
		t.Fatalf("expected interrupted agent to discard late llm reply without emitting script, got %+v", act)
	default:
	}
	if len(a.local.TurnBundles) != 1 || a.local.TurnBundles[0].Reply != nil {
		t.Fatalf("expected interrupted agent not to store discarded llm reply, got bundles=%#v", a.local.TurnBundles)
	}
	if a.local.SelfStatus != beforeInterrupt {
		t.Fatalf("late llm reply should not change interrupted semantic status, got %+v want %+v", a.local.SelfStatus, beforeInterrupt)
	}
}

func TestAgent_Stop_BlocksFollowUpAfterCurrentReplyScriptCompletes(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	got := make(chan action.Action, 4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	a.Mailbox() <- event.Event{Type: event.TypeStopRequested, Payload: event.MustMarshalPayload(event.StopRequestedPayload{Reason: "pause"})}
	replyText := reply("<working_memory>\nfinish this script and then pause before the next llm turn.\n</working_memory>\n<status>\n<state>working</state>\n<summary>accepted reply</summary>\n</status>\n<speech>accepted reply speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, replyText))}

	var emitted action.Action
	select {
	case emitted = <-got:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected accepted llm reply to emit a script before pausing")
	}
	if emitted.Kind != action.KindScript || emitted.Script == nil {
		t.Fatalf("expected emitted script action, got %+v", emitted)
	}

	meta := parseGeneratedReplyScriptMeta(t, emitted.Script.Source)
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:    string(action.KindScript),
		Name:    "starlark",
		Status:  "completed",
		Summary: "starlark script completed",
		Output: map[string]any{
			"nox": meta,
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && a.local.SelfStatus.State == llmreply.StateWorking && a.local.SelfStatus.Target == "accepted reply" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.blocked || !a.statusBlocked || a.local.SelfStatus.State != llmreply.StateWorking || a.local.SelfStatus.Target != "accepted reply" {
		t.Fatalf("expected stop to block after the reply script completed while preserving semantic status, got blocked=%v statusBlocked=%v state=%q target=%q", a.blocked, a.statusBlocked, a.local.SelfStatus.State, a.local.SelfStatus.Target)
	}
	if len(requester.Calls()) != 1 {
		t.Fatalf("expected stop to prevent the follow-up llm request after script completion, calls=%d", len(requester.Calls()))
	}
	if len(a.local.TurnBundles) != 1 || a.local.TurnBundles[0].Reply == nil {
		t.Fatalf("expected stop to keep the accepted reply after the script finished, got bundles=%#v", a.local.TurnBundles)
	}
}

func TestAgent_ReplyScriptWait_BlocksBetweenLLMReplyAndScriptCompletion(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	got := make(chan action.Action, 4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	replyText := reply("<working_memory>\nrun the script first, then decide the next llm step from its result.\n</working_memory>\n<status>\n<state>working</state>\n<summary>waiting on script result</summary>\n</status>\n<speech>script must finish before the next llm turn can start</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, replyText))}

	select {
	case emitted := <-got:
		if emitted.Kind != action.KindScript || emitted.Script == nil {
			t.Fatalf("expected emitted script action, got %+v", emitted)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected accepted llm reply to emit a script")
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.llmInFlight && a.awaitingReplyScriptResult && a.blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.llmInFlight || !a.awaitingReplyScriptResult || !a.blocked {
		t.Fatalf("expected reply script wait to remain blocked after llm settled, got blocked=%v llmInFlight=%v awaitingReplyScriptResult=%v", a.blocked, a.llmInFlight, a.awaitingReplyScriptResult)
	}
	if a.isSafePointLocked() {
		t.Fatal("expected waiting on reply script result not to count as safe point")
	}
	if len(requester.Calls()) != 1 {
		t.Fatalf("expected no follow-up llm request before script completion, calls=%d", len(requester.Calls()))
	}
}

func TestAgent_ReplyScriptWait_ClearsOnScriptActionEnd(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	got := make(chan action.Action, 4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var first llmRequestCall
	select {
	case first = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	replyText := reply("<working_memory>\nrun the script and then continue with another llm turn.\n</working_memory>\n<status>\n<state>working</state>\n<summary>waiting on script end</summary>\n</status>\n<speech>script end should unblock the next llm turn</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(first.req.RequestID, replyText))}

	select {
	case <-got:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected accepted llm reply to emit a script")
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.awaitingReplyScriptResult {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !a.awaitingReplyScriptResult {
		t.Fatal("expected reply script wait to become active before action end")
	}

	a.Mailbox() <- event.Event{Type: event.TypeActionEnd, Payload: event.MustMarshalPayload(event.ActionEndPayload{
		Kind:     string(action.KindScript),
		ActionID: 1,
		Name:     "starlark",
		Status:   "completed",
	})}

	deadline = time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !a.awaitingReplyScriptResult && len(requester.Calls()) >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected script action end to clear reply-script blocking and trigger next llm request, awaitingReplyScriptResult=%v blocked=%v calls=%d", a.awaitingReplyScriptResult, a.blocked, len(requester.Calls()))
}

func TestAgent_Interrupt_RollsBackAcceptedReplyAndIgnoresLateScriptCompletion(t *testing.T) {
	requester := newRecordingLLMRequester(8)
	got := make(chan action.Action, 4)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("start")}})}
	var call llmRequestCall
	select {
	case call = <-requester.ch:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected initial llm request")
	}

	replyText := reply("<working_memory>\nthis accepted reply should be rolled back on interrupt.\n</working_memory>\n<status>\n<state>working</state>\n<summary>accepted reply</summary>\n</status>\n<speech>accepted reply speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nsession.delete(session_id=1)")
	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(readyPayloadRequest(call.req.RequestID, replyText))}

	var emitted action.Action
	select {
	case emitted = <-got:
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected accepted llm reply to emit a script before stop")
	}
	if emitted.Kind != action.KindScript || emitted.Script == nil {
		t.Fatalf("expected emitted script action, got %+v", emitted)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(a.local.TurnBundles) == 1 && a.local.TurnBundles[0].Reply != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(a.local.TurnBundles) != 1 || a.local.TurnBundles[0].Reply == nil {
		t.Fatalf("expected accepted reply to be stored before stop, got bundles=%#v", a.local.TurnBundles)
	}

	a.Mailbox() <- event.Event{Type: event.TypeInterruptRequested, Payload: event.MustMarshalPayload(event.InterruptRequestedPayload{Reason: "pause"})}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if a.blocked && a.statusBlocked && a.local.SelfStatus.State == llmreply.StateWorking && a.local.SelfStatus.Target == "accepted reply" && a.local.TurnBundles[0].Reply == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.local.TurnBundles[0].Reply != nil {
		t.Fatalf("expected interrupt to roll back stored assistant reply, got bundle=%#v", a.local.TurnBundles[0])
	}

	meta := parseGeneratedReplyScriptMeta(t, emitted.Script.Source)
	a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:    string(action.KindScript),
		Name:    "starlark",
		Status:  "completed",
		Summary: "starlark script completed",
		Output: map[string]any{
			"nox": meta,
		},
	})}

	time.Sleep(150 * time.Millisecond)
	if a.local.SelfStatus.State != llmreply.StateWorking || a.local.SelfStatus.Target != "accepted reply" {
		t.Fatalf("late script completion from discarded reply should not change interrupted semantic status, got state=%q target=%q", a.local.SelfStatus.State, a.local.SelfStatus.Target)
	}
	if a.local.TurnBundles[0].Reply != nil {
		t.Fatalf("late script completion from discarded reply should not restore assistant reply, got bundle=%#v", a.local.TurnBundles[0])
	}
}
