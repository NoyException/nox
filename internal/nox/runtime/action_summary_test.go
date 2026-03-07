package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/llmreply"
)

func TestHandleAction_PublishesActionSummary(t *testing.T) {
	rt, err := NewWithConfig(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	ch, unsubscribe := rt.SubscribeActions(1)
	defer unsubscribe()

	act := llmreply.Action{Kind: llmreply.KindTool, Tool: &llmreply.ToolPayload{Name: "filesystem", Input: map[string]any{"method": "list", "path": "."}}}
	if err := rt.handleAction(context.Background(), aid, tid, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}

	select {
	case entry := <-ch:
		if entry.TaskID != tid {
			t.Fatalf("TaskID = %d, want %d", entry.TaskID, tid)
		}
		if entry.AgentID != uint64(aid) {
			t.Fatalf("AgentID = %d, want %d", entry.AgentID, aid)
		}
		if entry.Kind != llmreply.KindTool {
			t.Fatalf("ActionKind = %q, want %q", entry.Kind, llmreply.KindTool)
		}
		if entry.Text != "filesystem list ." {
			t.Fatalf("Text = %q, want %q", entry.Text, "filesystem list .")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for action summary")
	}
}
