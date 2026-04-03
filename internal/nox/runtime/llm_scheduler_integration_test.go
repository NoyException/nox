package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmprompt"
)

func TestRuntime_OverviewFeedsChildStatusIntoPromptWithoutPush(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	parentID, err := rt.CreateWorkerSession(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childID, err := rt.CreateSessionDetailed(ctx, "child", nil, &parentID, nil)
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

	rt.DeliverAgentEvent(childAID, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{Text: reply("<working_memory>\nwait for the parent input; when it arrives, continue from that decision immediately.\n</working_memory>\n<status>\n<state>request_decision</state>\n<summary>needs parent input</summary>\n</status>\n<speech>child now waits for a parent decision before continuing safely</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")})})

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		prompt := llmprompt.BuildDeveloperStatusUpdatePrompt(rt.Overview(), parentID, agent.LocalContext{
			SessionTreePrompted: true,
			StatusUpdates:       agent.StatusUpdateState{Sessions: true},
		}, nil)
		if strings.Contains(prompt, "session 2: state=`request_decision`; target=child") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	prompt := llmprompt.BuildDeveloperStatusUpdatePrompt(rt.Overview(), parentID, agent.LocalContext{
		SessionTreePrompted: true,
		StatusUpdates:       agent.StatusUpdateState{Sessions: true},
	}, nil)
	t.Fatalf("status update prompt should render child status from overview, got:\n%s", prompt)
}

// Keep imports referenced in case build tags trim.
var _ = agent.AgentID(0)
