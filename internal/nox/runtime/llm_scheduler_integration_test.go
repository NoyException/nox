package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
)

func TestRuntime_OverviewFeedsChildStatusIntoPromptWithoutPush(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	parentID, err := rt.CreateTask(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childID, err := rt.CreateTaskDetailed(ctx, "child", nil, &parentID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, parentID); err != nil {
		t.Fatal(err)
	}
	childAID, err := rt.SpawnAgent(ctx, childID)
	if err != nil {
		t.Fatal(err)
	}

	rt.DeliverAgentEvent(childAID, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: "<working_memory>\nwait for the parent input; when it arrives, continue from that decision immediately.\n</working_memory>\n<status>\nstate: request_decision\nsummary: needs parent input\nspeech: child now waits for a parent decision before continuing safely\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>"})})

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		prompt := agent.BuildSystemPrompt(rt.Overview(), parentID, agent.LocalContext{}, agent.NewActionSetDefault(nil), nil)
		if strings.Contains(prompt, "task 2: state=`request_decision`; summary=child") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	prompt := agent.BuildSystemPrompt(rt.Overview(), parentID, agent.LocalContext{}, agent.NewActionSetDefault(nil), nil)
	t.Fatalf("prompt should render child status from overview, got:\n%s", prompt)
}

// Keep imports referenced in case build tags trim.
var _ = agent.AgentID(0)
