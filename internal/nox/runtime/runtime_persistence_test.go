package runtime_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

type blockingLLMClient struct {
	started chan llm.Request
}

func newBlockingLLMClient(buffer int) *blockingLLMClient {
	if buffer <= 0 {
		buffer = 1
	}
	return &blockingLLMClient{started: make(chan llm.Request, buffer)}
}

func (c *blockingLLMClient) ProviderType() llm.ProviderType { return llm.ProviderTypeMock }

func (c *blockingLLMClient) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	select {
	case c.started <- req:
	default:
	}
	<-ctx.Done()
	return llm.Response{}, ctx.Err()
}

func (c *blockingLLMClient) Stream(context.Context, llm.Request) (llm.Stream, error) {
	return nil, errors.New("stream unsupported in blocking test client")
}

func TestRuntime_PatchSession_PersistsContextImmediately(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "before", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if err := rt.PatchSession(context.Background(), sid, session.Patch{Summary: stringPtr("after")}); err != nil {
		t.Fatalf("PatchSession: %v", err)
	}

	store := persist.NewSessionStoreFromLogPath(logPath)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		record, err := store.ReadSessionRecord(sid)
		if err == nil && record.Session != nil && record.Session.Summary == "after" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	record, err := store.ReadSessionRecord(sid)
	if err != nil {
		t.Fatalf("ReadSessionRecord: %v", err)
	}
	if record.Session == nil || record.Session.Summary != "after" {
		t.Fatalf("persisted summary=%q want after", sessionSummary(record.Session))
	}
}

func TestRuntime_SayWhileLLMInflight_PersistsQueuedPendingSayIntoContext(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	reg := llm.NewRegistry()
	client := newBlockingLLMClient(2)
	if err := reg.Register("block", client); err != nil {
		t.Fatalf("Register: %v", err)
	}

	rt, err := newRuntimeWithLLMRegistryForTest(Config{
		LogPath:       logPath,
		WorkspaceRoot: dir,
		LLMProvider:   "block",
		LLMModel:      "block-model",
		LLMStream:     false,
	}, reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "persist pending say", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if _, err := rt.SpawnAgent(context.Background(), sid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	if err := rt.SaySession(context.Background(), sid, "first"); err != nil {
		t.Fatalf("first SaySession: %v", err)
	}

	select {
	case <-client.started:
	case <-time.After(1 * time.Second):
		t.Fatal("expected blocking llm request to start")
	}

	if err := rt.SaySession(context.Background(), sid, "queued follow-up"); err != nil {
		t.Fatalf("second SaySession: %v", err)
	}

	store := persist.NewSessionStoreFromLogPath(logPath)
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		record, err := store.ReadSessionRecord(sid)
		if err == nil && recordHasPendingUserMessage(record, "queued follow-up") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	record, err := store.ReadSessionRecord(sid)
	if err != nil {
		t.Fatalf("ReadSessionRecord: %v", err)
	}
	if !recordHasPendingUserMessage(record, "queued follow-up") {
		t.Fatalf("expected queued follow-up in persisted local_context, got %#v", record.LocalContext.TurnBundles)
	}
}

func recordHasPendingUserMessage(record persist.SessionRecord, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, bundle := range record.LocalContext.TurnBundles {
		for _, msg := range bundle.UserMessages {
			if strings.TrimSpace(msg.Summary()) == want && !msg.Delivered {
				return true
			}
		}
	}
	return false
}

func stringPtr(v string) *string { return &v }

func sessionSummary(sess *session.Session) string {
	if sess == nil {
		return ""
	}
	return sess.Summary
}
