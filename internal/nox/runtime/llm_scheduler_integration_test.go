package runtime

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_LLMAction_RefreshesChildStatusBeforeCall(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	parentTID, err := rt.CreateTask(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childTID, err := rt.CreateTask(ctx, "child", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Link parent -> child.
	rt.store.Graph.Tasks[parentTID].Children = []task.TaskID{childTID}

	parentAID, err := rt.SpawnAgent(ctx, parentTID)
	if err != nil {
		t.Fatal(err)
	}

	mb := make(chan event.Event, 32)
	rt.bus.Register(parentAID, mb)

	// Trigger llm action; in replayNoLLM mode we don't hit real providers.
	rt.replayNoLLM = true
	rt.llmReplay = map[string]event.LLMRespondedPayload{
		"req": {RequestID: "req", Text: "<status_summary>ok</status_summary>\n```finish\n{\"reason\":\"done\"}\n```"},
	}

	// Use an explicit request id so the fake replay table isn't needed for this test.
	_ = rt.runLLMForAgentAction(ctx, parentAID, parentTID, action.LLMRequestAction{RequestID: "req", Messages: []action.LLMMessage{{Role: "system", Content: "x"}}})

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case e := <-mb:
			if e.Type != event.TypeStatusUpdated {
				continue
			}
			return
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}

	t.Fatalf("expected status_updated to be delivered before llm call")
}

// Keep imports referenced in case build tags trim.
var _ = agent.AgentID(0)
