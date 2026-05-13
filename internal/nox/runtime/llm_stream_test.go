package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

func promptRequestWithUserText(text string) session.LLMRequest {
	return session.LLMRequest{
		Prompt: &promptstate.Request{
			LocalContext: promptstate.LocalContext{
				TurnBundles: []promptstate.TurnBundle{{
					Turn:         1,
					UserMessages: []promptstate.TurnUserMessage{{Parts: []content.Part{content.TextPart(text)}}},
				}},
			},
		},
	}
}

func TestRequestLLMAsync_UsesStreamingAndEmitsDeltas(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		stream: &scriptedLLMStream{steps: []scriptedLLMStep{
			{delay: 10 * time.Millisecond, text: "hello "},
			{delay: 10 * time.Millisecond, text: "world"},
		}},
	}
	rt, logPath := newStreamRuntimeForTest(t, client, true)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "stream session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid := agent.AgentID(41)
	mailbox := make(chan event.Event, 4)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, tid, session.LLMRequest{
		RequestID: "req-stream-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	})

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMResultReady {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMResultReady)
		}
		var payload event.LLMResultReadyPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("unmarshal llm_result_ready: %v", err)
		}
		if payload.Text != "hello world" {
			t.Fatalf("result text = %q, want %q", payload.Text, "hello world")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_result_ready")
	}

	if client.StreamCalls() != 1 {
		t.Fatalf("stream calls = %d, want 1", client.StreamCalls())
	}
	if client.CompleteCalls() != 0 {
		t.Fatalf("complete calls = %d, want 0", client.CompleteCalls())
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var (
		requested event.LLMRequestedPayload
		responded event.LLMRespondedPayload
		deltas    []event.LLMDeltaPayload
	)
	for _, evt := range evts {
		switch evt.Type {
		case event.TypeLLMRequested:
			if err := json.Unmarshal(evt.Payload, &requested); err != nil {
				t.Fatalf("unmarshal llm_requested: %v", err)
			}
		case event.TypeLLMDelta:
			var payload event.LLMDeltaPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				t.Fatalf("unmarshal llm_delta: %v", err)
			}
			deltas = append(deltas, payload)
		case event.TypeLLMResponded:
			if err := json.Unmarshal(evt.Payload, &responded); err != nil {
				t.Fatalf("unmarshal llm_responded: %v", err)
			}
		}
	}
	if !requested.Stream {
		t.Fatal("expected llm_requested to record stream=true")
	}
	if len(deltas) != 2 {
		t.Fatalf("llm delta count = %d, want 2", len(deltas))
	}
	if deltas[0].Delta != "hello " || deltas[1].Delta != "world" {
		t.Fatalf("unexpected deltas: %#v", deltas)
	}
	if responded.Text != "hello world" {
		t.Fatalf("responded text = %q, want %q", responded.Text, "hello world")
	}
}

func TestRequestLLMAsync_RetriesNetworkErrorAndEmitsSessionInfo(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		completeErrors: []error{
			errors.New("connection reset by peer"),
			errors.New("tls handshake timeout"),
		},
	}
	rt, logPath := newStreamRuntimeForTest(t, client, false)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "retry session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid := agent.AgentID(42)
	mailbox := make(chan event.Event, 8)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, tid, session.LLMRequest{
		RequestID: "req-retry-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	})

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMResultReady {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMResultReady)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_result_ready")
	}

	if client.CompleteCalls() != 3 {
		t.Fatalf("complete calls = %d, want 3", client.CompleteCalls())
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	infoCount := 0
	for _, evt := range evts {
		if evt.Type != event.TypeSessionInfo {
			continue
		}
		var payload event.SessionInfoPayload
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal session_info: %v", err)
		}
		if payload.Text == "" {
			continue
		}
		if payload.Text == "LLM error on attempt 1/3: connection reset by peer; retrying..." ||
			payload.Text == "LLM error on attempt 2/3: tls handshake timeout; retrying..." {
			infoCount++
		}
	}
	if infoCount != 2 {
		t.Fatalf("session info retry notices = %d, want 2", infoCount)
	}
}

func TestRequestLLMAsync_RetriesDeadlineExceeded(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		completeErrors: []error{
			context.DeadlineExceeded,
			context.DeadlineExceeded,
		},
	}
	rt, logPath := newStreamRuntimeForTest(t, client, false)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "deadline retry session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid := agent.AgentID(43)
	mailbox := make(chan event.Event, 8)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, tid, session.LLMRequest{
		RequestID: "req-deadline-retry-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	})

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMResultReady {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMResultReady)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_result_ready")
	}

	if client.CompleteCalls() != 3 {
		t.Fatalf("complete calls = %d, want 3", client.CompleteCalls())
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	infoCount := 0
	for _, evt := range evts {
		if evt.Type != event.TypeSessionInfo {
			continue
		}
		var payload event.SessionInfoPayload
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal session_info: %v", err)
		}
		if payload.Text == "LLM error on attempt 1/3: context deadline exceeded; retrying..." ||
			payload.Text == "LLM error on attempt 2/3: context deadline exceeded; retrying..." {
			infoCount++
		}
	}
	if infoCount != 2 {
		t.Fatalf("deadline retry session info notices = %d, want 2", infoCount)
	}
}

func TestRequestLLMAsync_RetriesUnexpectedEndOfJSONInput(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		completeErrors: []error{
			errors.New("unexpected end of JSON input"),
			errors.New("unexpected end of JSON input"),
		},
	}
	rt, logPath := newStreamRuntimeForTest(t, client, false)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "json retry session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid := agent.AgentID(43)
	mailbox := make(chan event.Event, 8)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, tid, session.LLMRequest{
		RequestID: "req-json-retry-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	})

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMResultReady {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMResultReady)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_result_ready")
	}

	if client.CompleteCalls() != 3 {
		t.Fatalf("complete calls = %d, want 3", client.CompleteCalls())
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	infoCount := 0
	for _, evt := range evts {
		if evt.Type != event.TypeSessionInfo {
			continue
		}
		var payload event.SessionInfoPayload
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal session_info: %v", err)
		}
		if payload.Text == "LLM error on attempt 1/3: unexpected end of JSON input; retrying..." ||
			payload.Text == "LLM error on attempt 2/3: unexpected end of JSON input; retrying..." {
			infoCount++
		}
	}
	if infoCount != 2 {
		t.Fatalf("json retry session info notices = %d, want 2", infoCount)
	}
}

func TestRequestLLMAsync_503FinalFailureMarksSessionAborted(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		completeErrors: []error{
			errors.New("POST \"http://10.214.211.52:5835/v1/chat/completions\": 503 Service Unavailable"),
			errors.New("POST \"http://10.214.211.52:5835/v1/chat/completions\": 503 Service Unavailable"),
			errors.New("POST \"http://10.214.211.52:5835/v1/chat/completions\": 503 Service Unavailable"),
		},
	}
	rt, logPath := newStreamRuntimeForTest(t, client, false)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "503 final failure session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid := agent.AgentID(44)
	mailbox := make(chan event.Event, 8)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, tid, session.LLMRequest{
		RequestID: "req-503-final-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	})

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMFailed {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMFailed)
		}
		var payload event.LLMFailedPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("unmarshal llm_failed: %v", err)
		}
		if !payload.Retryable {
			t.Fatalf("llm_failed retryable = false, want true")
		}
		if !strings.Contains(payload.Reason, "503") {
			t.Fatalf("llm_failed reason = %q, want 503", payload.Reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_failed")
	}

	if client.CompleteCalls() != 3 {
		t.Fatalf("complete calls = %d, want 3", client.CompleteCalls())
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		st, ok := rt.SessionByID(tid)
		if ok && st.Status == session.StatusAborted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	st, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatal("missing session")
	}
	if st.Status != session.StatusAborted {
		t.Fatalf("session status = %s, want %s", st.Status, session.StatusAborted)
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	infoCount := 0
	sawAborted := false
	for _, evt := range evts {
		switch evt.Type {
		case event.TypeSessionInfo:
			var payload event.SessionInfoPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				t.Fatalf("unmarshal session_info: %v", err)
			}
			if payload.Text == "LLM error on attempt 1/3: POST \"http://10.214.211.52:5835/v1/chat/completions\": 503 Service Unavailable; retrying..." ||
				payload.Text == "LLM error on attempt 2/3: POST \"http://10.214.211.52:5835/v1/chat/completions\": 503 Service Unavailable; retrying..." {
				infoCount++
			}
		case event.TypeSessionStatusChanged:
			var payload event.SessionStatusChangedPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				t.Fatalf("unmarshal session_status_changed: %v", err)
			}
			if payload.To == string(session.StatusAborted) {
				sawAborted = true
			}
		}
	}
	if infoCount != 2 {
		t.Fatalf("503 retry session info notices = %d, want 2", infoCount)
	}
	if !sawAborted {
		t.Fatal("expected session_status_changed to aborted after final 503 failure")
	}
}

func TestRequestLLMAsync_UnknownProviderMarksSessionAborted(t *testing.T) {
	client := &recordingLLMClient{providerType: llm.ProviderType("streamtest")}
	rt, logPath := newStreamRuntimeForTest(t, client, false)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "unknown provider failure session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	rt.mu.Lock()
	rt.sessionProviders[tid] = sessionLLMConfig{
		ProviderName: "missing-provider",
		Model:        "stream-model",
	}
	rt.mu.Unlock()

	aid := agent.AgentID(45)
	mailbox := make(chan event.Event, 8)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, tid, session.LLMRequest{
		RequestID: "req-unknown-provider-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	})

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMFailed {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMFailed)
		}
		var payload event.LLMFailedPayload
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			t.Fatalf("unmarshal llm_failed: %v", err)
		}
		if !strings.Contains(payload.Reason, "unknown provider") {
			t.Fatalf("llm_failed reason = %q, want unknown provider", payload.Reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_failed")
	}

	st, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatal("missing session")
	}
	if st.Status != session.StatusAborted {
		t.Fatalf("session status = %s, want %s", st.Status, session.StatusAborted)
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	sawAborted := false
	for _, evt := range evts {
		if evt.Type != event.TypeSessionStatusChanged {
			continue
		}
		var payload event.SessionStatusChangedPayload
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal session_status_changed: %v", err)
		}
		if payload.To == string(session.StatusAborted) {
			sawAborted = true
			break
		}
	}
	if !sawAborted {
		t.Fatal("expected session_status_changed to aborted after unknown provider failure")
	}
}

func TestInterruptSession_CancelsInflightLLMRequestWithoutRetry(t *testing.T) {
	client := &blockingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		started:      make(chan struct{}, 1),
		done:         make(chan error, 1),
	}
	rt, _ := newStreamRuntimeForTest(t, client, false)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "interrupt session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid := agent.AgentID(52)
	mailbox := make(chan event.Event, 8)
	rt.RegisterAgentMailbox(aid, mailbox)
	rt.store.Agents[aid] = sid

	if err := rt.RequestLLM(context.Background(), sid, session.LLMRequest{
		RequestID: "req-interrupt-1",
		Prompt:    promptRequestWithUserText("hello").Prompt,
	}); err != nil {
		t.Fatalf("RequestLLM: %v", err)
	}

	select {
	case <-client.started:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm request to start")
	}

	if err := rt.InterruptSession(context.Background(), sid, "pause"); err != nil {
		t.Fatalf("InterruptSession: %v", err)
	}

	select {
	case err := <-client.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected interrupt to cancel llm context, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm cancellation")
	}

	time.Sleep(150 * time.Millisecond)
	for {
		select {
		case msg := <-mailbox:
			if msg.Type == event.TypeLLMResultReady {
				t.Fatalf("interrupt should not deliver llm_result_ready after cancellation: %+v", msg)
			}
		default:
			if client.CompleteCalls() != 1 {
				t.Fatalf("expected interrupt cancellation not to retry llm request, calls=%d", client.CompleteCalls())
			}
			return
		}
	}
}

func TestCollectLLMStream_UsesIdleTimeoutPerDelta(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		stream: &scriptedLLMStream{steps: []scriptedLLMStep{
			{delay: 20 * time.Millisecond, text: "a"},
			{delay: 20 * time.Millisecond, text: "b"},
			{delay: 20 * time.Millisecond, text: "c"},
		}},
	}
	rt, _ := newStreamRuntimeForTest(t, client, true)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	res, err := rt.collectLLMStream(
		context.Background(),
		agent.AgentID(1),
		session.ID(1),
		client,
		llm.Request{ID: "idle-ok", Provider: client.ProviderType(), Model: "m", Stream: true},
		2*time.Minute,
		true,
		40*time.Millisecond,
		true,
		40*time.Millisecond,
		true,
	)
	if err != nil {
		t.Fatalf("collectLLMStream: %v", err)
	}
	if res.Text != "abc" {
		t.Fatalf("response text = %q, want %q", res.Text, "abc")
	}
}

func TestCollectLLMStream_TimesOutWhenNoDeltaArrives(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		stream: &scriptedLLMStream{steps: []scriptedLLMStep{
			{delay: 10 * time.Millisecond, text: "a"},
			{delay: 80 * time.Millisecond, text: "b"},
		}},
	}
	rt, _ := newStreamRuntimeForTest(t, client, true)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	_, err := rt.collectLLMStream(
		context.Background(),
		agent.AgentID(1),
		session.ID(1),
		client,
		llm.Request{ID: "idle-timeout", Provider: client.ProviderType(), Model: "m", Stream: true},
		2*time.Minute,
		true,
		30*time.Millisecond,
		true,
		30*time.Millisecond,
		true,
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
}

func TestCollectLLMStream_FirstDeltaTimeoutIsSeparateFromIdleTimeout(t *testing.T) {
	client := &recordingLLMClient{
		providerType: llm.ProviderType("streamtest"),
		stream: &scriptedLLMStream{steps: []scriptedLLMStep{
			{delay: 35 * time.Millisecond, text: "a"},
			{delay: 10 * time.Millisecond, text: "b"},
		}},
	}
	rt, _ := newStreamRuntimeForTest(t, client, true)
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	res, err := rt.collectLLMStream(
		context.Background(),
		agent.AgentID(1),
		session.ID(1),
		client,
		llm.Request{ID: "first-delta-ok", Provider: client.ProviderType(), Model: "m", Stream: true},
		2*time.Minute,
		true,
		50*time.Millisecond,
		true,
		20*time.Millisecond,
		true,
	)
	if err != nil {
		t.Fatalf("collectLLMStream: %v", err)
	}
	if res.Text != "ab" {
		t.Fatalf("response text = %q, want %q", res.Text, "ab")
	}
}

func newStreamRuntimeForTest(t *testing.T, client llm.Client, stream bool) (*Runtime, string) {
	t.Helper()

	dir := t.TempDir()
	cfg := noxconfig.DefaultRuntime()
	cfg.Agent.WorkspaceRoot = dir
	cfg.Global.LogPath = filepath.Join(dir, "events.jsonl")
	cfg.Global.LLM.Provider = string(client.ProviderType())
	cfg.Global.LLM.Model = "stream-model"
	cfg.Global.LLM.Stream = stream

	normalized, err := cfg.Normalize()
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}

	reg := llm.NewRegistry()
	if err := reg.Register(cfg.Global.LLM.Provider, client); err != nil {
		t.Fatalf("Register llm client: %v", err)
	}

	rt, err := NewWithConfig(normalized, Deps{
		ToolRegistry: tool.NewRegistry(),
		LLMRegistry:  reg,
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	return rt, normalized.Global.LogPath
}

type recordingLLMClient struct {
	providerType llm.ProviderType
	stream       llm.Stream
	mediaCaps    llm.MediaCapabilities

	mu             sync.Mutex
	streamCalls    int
	completeCalls  int
	completeErrors []error
	requests       []llm.Request
}

func (c *recordingLLMClient) ProviderType() llm.ProviderType {
	return c.providerType
}

func (c *recordingLLMClient) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	c.mu.Lock()
	c.completeCalls++
	callIndex := c.completeCalls
	var err error
	if callIndex <= len(c.completeErrors) {
		err = c.completeErrors[callIndex-1]
	}
	c.requests = append(c.requests, cloneRecordedRequest(req))
	c.mu.Unlock()
	if err != nil {
		return llm.Response{}, err
	}
	return llm.Response{
		ID:       req.ID,
		Provider: c.providerType,
		Model:    req.Model,
		Text:     "complete fallback",
	}, nil
}

func (c *recordingLLMClient) Stream(_ context.Context, req llm.Request) (llm.Stream, error) {
	c.mu.Lock()
	c.streamCalls++
	c.requests = append(c.requests, cloneRecordedRequest(req))
	c.mu.Unlock()
	return c.stream, nil
}

func (c *recordingLLMClient) MediaCapabilities(_ llm.Request) llm.MediaCapabilities {
	return c.mediaCaps
}

func (c *recordingLLMClient) StreamCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.streamCalls
}

func (c *recordingLLMClient) CompleteCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.completeCalls
}

func (c *recordingLLMClient) Requests() []llm.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.requests) == 0 {
		return nil
	}
	out := make([]llm.Request, len(c.requests))
	copy(out, c.requests)
	for i := range out {
		out[i].Messages = cloneRecordedMessages(c.requests[i].Messages)
	}
	return out
}

func cloneRecordedRequest(req llm.Request) llm.Request {
	cloned := req
	cloned.Messages = cloneRecordedMessages(req.Messages)
	return cloned
}

func cloneRecordedMessages(messages []llm.Message) []llm.Message {
	if len(messages) == 0 {
		return nil
	}
	out := make([]llm.Message, len(messages))
	for i := range messages {
		out[i] = cloneOneLLMMessage(messages[i])
	}
	return out
}

type blockingLLMClient struct {
	providerType llm.ProviderType
	started      chan struct{}
	done         chan error

	mu            sync.Mutex
	completeCalls int
}

func (c *blockingLLMClient) ProviderType() llm.ProviderType {
	return c.providerType
}

func (c *blockingLLMClient) Complete(ctx context.Context, _ llm.Request) (llm.Response, error) {
	c.mu.Lock()
	c.completeCalls++
	c.mu.Unlock()
	select {
	case c.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	err := ctx.Err()
	select {
	case c.done <- err:
	default:
	}
	return llm.Response{}, err
}

func (c *blockingLLMClient) Stream(_ context.Context, _ llm.Request) (llm.Stream, error) {
	return nil, llm.ErrUnsupported
}

func (c *blockingLLMClient) CompleteCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.completeCalls
}

type scriptedLLMStep struct {
	delay time.Duration
	text  string
	err   error
}

type scriptedLLMStream struct {
	mu     sync.Mutex
	steps  []scriptedLLMStep
	index  int
	closed chan struct{}
}

func (s *scriptedLLMStream) Recv(ctx context.Context) (llm.Delta, error) {
	s.mu.Lock()
	if s.closed == nil {
		s.closed = make(chan struct{})
	}
	if s.index >= len(s.steps) {
		s.mu.Unlock()
		return llm.Delta{}, io.EOF
	}
	step := s.steps[s.index]
	s.index++
	closed := s.closed
	s.mu.Unlock()

	if step.delay > 0 {
		timer := time.NewTimer(step.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return llm.Delta{}, ctx.Err()
		case <-closed:
			return llm.Delta{}, io.EOF
		case <-timer.C:
		}
	}

	if step.err != nil {
		return llm.Delta{}, step.err
	}
	return llm.Delta{Text: step.text}, nil
}

func (s *scriptedLLMStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed == nil {
		s.closed = make(chan struct{})
	}
	select {
	case <-s.closed:
	default:
		close(s.closed)
	}
	return nil
}
