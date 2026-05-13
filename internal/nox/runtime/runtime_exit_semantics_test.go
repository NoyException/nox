package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/bootstrap"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type gatedLLMResult struct {
	response llm.Response
	err      error
}

type observedLLMRequest struct {
	RequestID string
	Messages  []session.LLMMessage
}

type gatedLLMClient struct {
	providerType llm.ProviderType
	requests     chan observedLLMRequest
	releases     chan gatedLLMResult
	done         chan error

	mu            sync.Mutex
	completeCalls int
}

func (c *gatedLLMClient) ProviderType() llm.ProviderType {
	return c.providerType
}

func (c *gatedLLMClient) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	c.mu.Lock()
	c.completeCalls++
	c.mu.Unlock()

	select {
	case c.requests <- observedLLMRequest{
		RequestID: req.ID,
		Messages:  cloneLLMMessages(req.Messages),
	}:
	default:
	}

	select {
	case <-ctx.Done():
		err := ctx.Err()
		select {
		case c.done <- err:
		default:
		}
		return llm.Response{}, err
	case result := <-c.releases:
		select {
		case c.done <- result.err:
		default:
		}
		return result.response, result.err
	}
}

func (c *gatedLLMClient) Stream(_ context.Context, _ llm.Request) (llm.Stream, error) {
	return nil, llm.ErrUnsupported
}

func (c *gatedLLMClient) CompleteCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.completeCalls
}

func cloneLLMMessages(in []llm.Message) []session.LLMMessage {
	if len(in) == 0 {
		return nil
	}
	out := make([]session.LLMMessage, 0, len(in))
	for _, msg := range in {
		out = append(out, session.LLMMessage{Role: msg.Role, Parts: content.CloneParts(msg.Parts)})
	}
	return out
}

func workingReply(target string) string {
	return "<reply>\n<state>\nworking\n</state>\n<target>\n" + strings.TrimSpace(target) + "\n</target>\n</reply>"
}

func idleReply(target string, speak string) string {
	return "<reply>\n<state>\nidle\n</state>\n<target>\n" + strings.TrimSpace(target) + "\n</target>\n<speak>\n" + strings.TrimSpace(speak) + "\n</speak>\n</reply>"
}

func waitForLLMCall(t *testing.T, ch <-chan observedLLMRequest, timeout time.Duration) observedLLMRequest {
	t.Helper()
	select {
	case req := <-ch:
		return req
	case <-time.After(timeout):
		t.Fatal("timed out waiting for llm request")
		return observedLLMRequest{}
	}
}

func waitForSessionStatus(t *testing.T, rt *Runtime, sid session.ID, want session.Status, timeout time.Duration) session.Session {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		got, ok := rt.SessionByID(sid)
		if ok && got.Status == want {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, ok := rt.SessionByID(sid)
	t.Fatalf("session %d status=%v ok=%v want %s", sid, got, ok, want)
	return session.Session{}
}

func waitForUserApprovalActionID(t *testing.T, logPath string, sid session.ID, timeout time.Duration) uint64 {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		for _, evt := range evts {
			if evt.Type != event.TypeUserApprovalRequested || evt.SessionID == nil || session.ID(*evt.SessionID) != sid {
				continue
			}
			var payload event.UserApprovalRequestedPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				t.Fatalf("unmarshal user_approval_requested: %v", err)
			}
			if payload.ActionID != 0 {
				return payload.ActionID
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for user approval action id for session %d", sid)
	return 0
}

func pendingUndeliveredMessages(local agent.LocalContext) []string {
	var out []string
	for _, bundle := range local.TurnBundles {
		for _, msg := range bundle.UserMessages {
			if msg.Delivered {
				continue
			}
			text := strings.TrimSpace(msg.Summary())
			if text != "" {
				out = append(out, text)
			}
		}
	}
	return out
}

func containsMessage(messages []session.LLMMessage, needle string) bool {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return false
	}
	for _, msg := range messages {
		if strings.Contains(msg.PlainText(), needle) {
			return true
		}
	}
	return false
}

func TestRuntime_ForceExit_ConvergesMixedSessionsWithinOneSecond(t *testing.T) {
	dir := t.TempDir()
	logFile, err := os.CreateTemp("", "nox-exit-mixed-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := logFile.Name()
	_ = logFile.Close()
	defer func() { _ = os.Remove(logPath) }()

	client := &gatedLLMClient{
		providerType: llm.ProviderType("gated"),
		requests:     make(chan observedLLMRequest, 8),
		releases:     make(chan gatedLLMResult, 8),
		done:         make(chan error, 8),
	}
	reg := llm.NewRegistry()
	if err := reg.Register("gated", client); err != nil {
		t.Fatalf("register llm: %v", err)
	}
	rt, err := newRuntimeWithLLMRegistryForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
		LLMProvider:   "gated",
		LLMModel:      "test-model",
	}, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	safeSID, err := rt.CreateWorkerSession(context.Background(), "safe idle", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(context.Background(), safeSID); err != nil {
		t.Fatal(err)
	}
	stoppingSID, err := rt.CreateWorkerSession(context.Background(), "stopping llm", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(context.Background(), stoppingSID); err != nil {
		t.Fatal(err)
	}
	if err := rt.SaySession(context.Background(), stoppingSID, "start stopping session"); err != nil {
		t.Fatal(err)
	}
	_ = waitForLLMCall(t, client.requests, 2*time.Second)
	if err := rt.StopSession(context.Background(), stoppingSID, "graceful pause"); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, rt, stoppingSID, session.StatusStopping, 2*time.Second)
	if err := rt.SaySession(context.Background(), stoppingSID, "queued while stopping"); err != nil {
		t.Fatal(err)
	}

	approvalSID, err := rt.CreateWorkerSession(context.Background(), "approval blocked", nil)
	if err != nil {
		t.Fatal(err)
	}
	approvalAID, err := rt.SpawnAgent(context.Background(), approvalSID)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleAction(context.Background(), approvalAID, approvalSID, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      "Write-Output needs-approval",
	})); err != nil {
		t.Fatalf("HandleAction(terminal): %v", err)
	}
	approvalActionID := waitForUserApprovalActionID(t, logPath, approvalSID, 2*time.Second)

	if err := rt.UpdateAgentStatus(safeSID, llmreply.AgentStatus{State: llmreply.StateIdle, Target: "safe idle"}, true, true); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	blockers, err := rt.ForceExit(ctx, "force exit mixed states")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("ForceExit: %v (blockers=%v)", err, blockers)
	}
	if len(blockers) != 0 {
		t.Fatalf("unexpected blockers: %v", blockers)
	}
	if elapsed >= time.Second {
		t.Fatalf("forced exit took %v, want < 1s", elapsed)
	}

	select {
	case err := <-client.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected in-flight llm to be cancelled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forced-exit llm cancellation")
	}

	waitForSessionStatus(t, rt, safeSID, session.StatusAborted, 2*time.Second)
	waitForSessionStatus(t, rt, stoppingSID, session.StatusAborted, 2*time.Second)
	waitForSessionStatus(t, rt, approvalSID, session.StatusAborted, 2*time.Second)

	stopAID, ok := rt.AgentForSession(stoppingSID)
	if !ok {
		t.Fatal("missing agent for stopping session")
	}
	local, ok := rt.AgentLocalContextSnapshot(stopAID)
	if !ok {
		t.Fatal("missing local context for stopping session")
	}
	if pending := pendingUndeliveredMessages(local); len(pending) != 0 {
		t.Fatalf("expected forced exit interrupt to discard pending SAY, got %v", pending)
	}

	if err := rt.ApproveUserTool(context.Background(), approvalSID, approvalActionID, "should already be cancelled"); err == nil {
		t.Fatal("expected approval queue to be cleared after forced exit")
	}
	if blockers, err := rt.SafeExit(context.Background(), "post force check"); err != nil || len(blockers) != 0 {
		t.Fatalf("SafeExit after forced exit = blockers=%v err=%v", blockers, err)
	}
}

func TestRuntime_StopSession_RetainsQueuedSayUntilExplicitResume(t *testing.T) {
	dir := t.TempDir()
	client := &gatedLLMClient{
		providerType: llm.ProviderType("gated"),
		requests:     make(chan observedLLMRequest, 8),
		releases:     make(chan gatedLLMResult, 8),
		done:         make(chan error, 8),
	}
	reg := llm.NewRegistry()
	if err := reg.Register("gated", client); err != nil {
		t.Fatalf("register llm: %v", err)
	}
	rt, err := newRuntimeWithLLMRegistryForTest(Config{
		WorkspaceRoot: dir,
		LLMProvider:   "gated",
		LLMModel:      "test-model",
	}, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "stop retains queued say", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.SaySession(context.Background(), sid, "first turn"); err != nil {
		t.Fatal(err)
	}
	_ = waitForLLMCall(t, client.requests, 2*time.Second)

	if err := rt.StopSession(context.Background(), sid, "pause here"); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, rt, sid, session.StatusStopping, 2*time.Second)

	if err := rt.SaySession(context.Background(), sid, "queued while stopping"); err != nil {
		t.Fatal(err)
	}

	select {
	case req := <-client.requests:
		t.Fatalf("stop should not trigger a follow-up llm request before the safepoint, got %+v", req)
	case <-time.After(200 * time.Millisecond):
	}

	client.releases <- gatedLLMResult{
		response: llm.Response{
			Model: "test-model",
			Text:  workingReply("current step finished before stop"),
		},
	}
	waitForSessionStatus(t, rt, sid, session.StatusAborted, 2*time.Second)

	if client.CompleteCalls() != 1 {
		t.Fatalf("llm calls after stop = %d, want 1", client.CompleteCalls())
	}
	local, ok := rt.AgentLocalContextSnapshot(aid)
	if !ok {
		t.Fatal("missing local context")
	}
	pending := pendingUndeliveredMessages(local)
	if len(pending) != 1 || pending[0] != "queued while stopping" {
		t.Fatalf("pending undelivered messages = %v, want [queued while stopping]", pending)
	}

	if err := rt.ContinueSession(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, rt, sid, session.StatusRunning, 2*time.Second)

	req := waitForLLMCall(t, client.requests, 2*time.Second)
	if !containsMessage(req.Messages, "queued while stopping") {
		t.Fatalf("resumed llm request did not include queued SAY, messages=%#v", req.Messages)
	}

	client.releases <- gatedLLMResult{
		response: llm.Response{
			Model: "test-model",
			Text:  idleReply("waiting after resume", "paused again after consuming queued input"),
		},
	}
}

func TestRuntime_SafeExit_ReturnsPendingApprovalBlockersQuickly(t *testing.T) {
	logFile, err := os.CreateTemp("", "nox-exit-safe-approval-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := logFile.Name()
	_ = logFile.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "approval blocked", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleAction(context.Background(), aid, sid, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      "Write-Output needs-approval",
	})); err != nil {
		t.Fatalf("HandleAction(terminal): %v", err)
	}
	_ = waitForUserApprovalActionID(t, logPath, sid, 2*time.Second)

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	blockers, err := rt.SafeExit(ctx, "safe exit check")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SafeExit: %v", err)
	}
	if elapsed >= time.Second {
		t.Fatalf("SafeExit took %v, want < 1s", elapsed)
	}
	if len(blockers) == 0 {
		t.Fatal("expected pending approval to block safe exit")
	}
	if blockers[0] != sid {
		t.Fatalf("blockers=%v want first blocker %d", blockers, sid)
	}
	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session %d", sid)
	}
	if got.Status != session.StatusRunning {
		t.Fatalf("safe exit check must not interrupt session, got status=%s", got.Status)
	}
}

func TestRuntime_ForceExit_DiscardsQueuedSayAlreadyAtSafePoint(t *testing.T) {
	dir := t.TempDir()
	client := &gatedLLMClient{
		providerType: llm.ProviderType("gated"),
		requests:     make(chan observedLLMRequest, 8),
		releases:     make(chan gatedLLMResult, 8),
		done:         make(chan error, 8),
	}
	reg := llm.NewRegistry()
	if err := reg.Register("gated", client); err != nil {
		t.Fatalf("register llm: %v", err)
	}
	rt, err := newRuntimeWithLLMRegistryForTest(Config{
		WorkspaceRoot: dir,
		LLMProvider:   "gated",
		LLMModel:      "test-model",
	}, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "queued say safepoint", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.SaySession(context.Background(), sid, "first turn"); err != nil {
		t.Fatal(err)
	}
	_ = waitForLLMCall(t, client.requests, 2*time.Second)

	if err := rt.StopSession(context.Background(), sid, "pause before exit"); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, rt, sid, session.StatusStopping, 2*time.Second)

	if err := rt.SaySession(context.Background(), sid, "queued at safepoint"); err != nil {
		t.Fatal(err)
	}
	client.releases <- gatedLLMResult{
		response: llm.Response{
			Model: "test-model",
			Text:  workingReply("finish current step before stop"),
		},
	}
	select {
	case err := <-client.done:
		if err != nil {
			t.Fatalf("unexpected llm completion error before forced exit: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for llm completion before forced exit")
	}

	waitForSessionStatus(t, rt, sid, session.StatusAborted, 2*time.Second)
	local, ok := rt.AgentLocalContextSnapshot(aid)
	if !ok {
		t.Fatal("missing local context before forced exit")
	}
	if pending := pendingUndeliveredMessages(local); len(pending) != 1 || pending[0] != "queued at safepoint" {
		t.Fatalf("pending undelivered messages before forced exit = %v, want [queued at safepoint]", pending)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	blockers, err := rt.ForceExit(ctx, "force exit queued say")
	if err != nil {
		t.Fatalf("ForceExit: %v (blockers=%v)", err, blockers)
	}
	if len(blockers) != 0 {
		t.Fatalf("unexpected blockers: %v", blockers)
	}

	waitForSessionStatus(t, rt, sid, session.StatusAborted, 2*time.Second)
	local, ok = rt.AgentLocalContextSnapshot(aid)
	if !ok {
		t.Fatal("missing local context after forced exit")
	}
	if pending := pendingUndeliveredMessages(local); len(pending) != 0 {
		t.Fatalf("expected forced exit to discard queued SAY at safepoint, got %v", pending)
	}
}

func TestRuntime_SafeExit_ReopensGateWhenSessionsAreNotAtSafePoint(t *testing.T) {
	dir := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "unsafe safe-exit probe", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	if err := rt.UpdateAgentStatus(sid, llmreply.AgentStatus{State: llmreply.StateWorking, Target: "busy"}, false, false); err != nil {
		t.Fatal(err)
	}

	blockers, err := rt.SafeExit(context.Background(), "probe")
	if err != nil {
		t.Fatalf("SafeExit: %v", err)
	}
	if len(blockers) != 1 || blockers[0] != sid {
		t.Fatalf("blockers=%v want [%d]", blockers, sid)
	}

	if _, err := rt.CreateWorkerSession(context.Background(), "still open", nil); err != nil {
		t.Fatalf("expected runtime gate to reopen after rejected safe exit, got %v", err)
	}
}

func TestRuntime_SafeExit_RollsBackParkedAgentsWhenBlocked(t *testing.T) {
	dir := t.TempDir()
	client := &gatedLLMClient{
		providerType: llm.ProviderType("gated"),
		requests:     make(chan observedLLMRequest, 8),
		releases:     make(chan gatedLLMResult, 8),
		done:         make(chan error, 8),
	}
	reg := llm.NewRegistry()
	if err := reg.Register("gated", client); err != nil {
		t.Fatalf("register llm: %v", err)
	}
	rt, err := newRuntimeWithLLMRegistryForTest(Config{
		WorkspaceRoot: dir,
		LLMProvider:   "gated",
		LLMModel:      "test-model",
	}, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	safeSID, err := rt.CreateWorkerSession(context.Background(), "safe rollback target", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(context.Background(), safeSID); err != nil {
		t.Fatal(err)
	}
	if err := rt.UpdateAgentStatus(safeSID, llmreply.AgentStatus{State: llmreply.StateIdle, Target: "safe idle"}, true, true); err != nil {
		t.Fatal(err)
	}

	unsafeSID, err := rt.CreateWorkerSession(context.Background(), "unsafe blocker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(context.Background(), unsafeSID); err != nil {
		t.Fatal(err)
	}
	if err := rt.UpdateAgentStatus(unsafeSID, llmreply.AgentStatus{State: llmreply.StateWorking, Target: "busy"}, false, false); err != nil {
		t.Fatal(err)
	}

	blockers, err := rt.SafeExit(context.Background(), "probe rollback")
	if err != nil {
		t.Fatalf("SafeExit: %v", err)
	}
	if len(blockers) != 1 || blockers[0] != unsafeSID {
		t.Fatalf("blockers=%v want [%d]", blockers, unsafeSID)
	}

	if err := rt.SaySession(context.Background(), safeSID, "resume after failed safe exit"); err != nil {
		t.Fatalf("SaySession after failed SafeExit: %v", err)
	}
	req := waitForLLMCall(t, client.requests, 2*time.Second)
	if !containsMessage(req.Messages, "resume after failed safe exit") {
		t.Fatalf("llm request after failed SafeExit did not include resumed SAY, messages=%#v", req.Messages)
	}

	client.releases <- gatedLLMResult{
		response: llm.Response{
			Model: "test-model",
			Text:  idleReply("resumed after failed safe exit", "consumed resumed input"),
		},
	}
	select {
	case err := <-client.done:
		if err != nil {
			t.Fatalf("unexpected llm completion error after failed SafeExit: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for resumed llm completion after failed SafeExit")
	}
}

func TestRuntime_ForceExit_RejectsNewExternalInputWhileClosing(t *testing.T) {
	dir := t.TempDir()
	cleanupStarted := make(chan struct{}, 1)
	cleanupRelease := make(chan struct{})
	rt, err := newRuntimeWithBuilderForTest(Config{WorkspaceRoot: dir}, nil, func(builder *bootstrap.RuntimeBuilder) {
		origCleanup := builder.Deps.ToolCleanup
		builder.Deps.ToolCleanup = func() {
			select {
			case cleanupStarted <- struct{}{}:
			default:
			}
			<-cleanupRelease
			if origCleanup != nil {
				origCleanup()
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.CreateWorkerSession(context.Background(), "pending before close", nil); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct {
		blockers []session.ID
		err      error
	}, 1)
	go func() {
		blockers, err := rt.ForceExit(context.Background(), "force close gate")
		done <- struct {
			blockers []session.ID
			err      error
		}{blockers: blockers, err: err}
	}()

	select {
	case <-cleanupStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for close cleanup to start")
	}

	if _, err := rt.CreateWorkerSession(context.Background(), "rejected while closing", nil); err == nil || !strings.Contains(err.Error(), "runtime is exiting") {
		t.Fatalf("expected closing gate rejection, got %v", err)
	}

	close(cleanupRelease)
	result := <-done
	if result.err != nil {
		t.Fatalf("ForceExit: %v (blockers=%v)", result.err, result.blockers)
	}
	if len(result.blockers) != 0 {
		t.Fatalf("unexpected blockers: %v", result.blockers)
	}

	if _, err := rt.CreateWorkerSession(context.Background(), "rejected after close", nil); err == nil || !strings.Contains(err.Error(), "runtime is closed") {
		t.Fatalf("expected closed gate rejection, got %v", err)
	}
}
