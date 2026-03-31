package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
)

func TestHandleAction_PublishesActionSummary(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	ch, unsubscribe := rt.SubscribeActions(1)
	defer unsubscribe()

	act := action.NewFilesystemAction(action.FilesystemPayload{Method: "list", Path: "."})
	if err := rt.HandleAction(context.Background(), aid, tid, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}

	select {
	case entry := <-ch:
		if entry.SessionID != tid {
			t.Fatalf("SessionID = %d, want %d", entry.SessionID, tid)
		}
		if entry.AgentID != uint64(aid) {
			t.Fatalf("AgentID = %d, want %d", entry.AgentID, aid)
		}
		if entry.Kind != action.KindFilesystem {
			t.Fatalf("ActionKind = %q, want %q", entry.Kind, action.KindFilesystem)
		}
		if entry.Text != "filesystem list ." {
			t.Fatalf("Text = %q, want %q", entry.Text, "filesystem list .")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for action summary")
	}
}
