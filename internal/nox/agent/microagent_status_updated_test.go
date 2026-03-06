package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
)

func TestAgent_StatusUpdated_StoresIntoLocalContextChildStatus(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.SelfStatus = event.Status{State: event.StatusStateWorking, Summary: "self summary"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeStatusUpdated, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{ChildStatus: map[string]event.Status{"3": {State: event.StatusStateIdle, Summary: "child waiting"}}})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
			// ignore actions; this test only asserts local state was updated.
		default:
		}
		child, ok := a.local.ChildStatus["3"]
		if ok && child.State == event.StatusStateIdle && child.Summary == "child waiting" {
			if a.local.SelfStatus.State != event.StatusStateWorking || a.local.SelfStatus.Summary != "self summary" {
				t.Fatalf("self status should not be overwritten by StatusUpdated: %#v", a.local)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected local.ChildStatus to be updated, got %#v", a.local.ChildStatus)
}

func TestFormatDiagnosticSnapshot_IsHumanReadable(t *testing.T) {
	msg := formatDiagnosticSnapshot(7, 11, event.AgentDiagnosticSnapshotPayload{
		RequestID:        "req-1",
		Blocked:          true,
		StatusBlocked:    true,
		ApprovalBlocked:  false,
		LLMInFlight:      true,
		HasWakeScheduled: true,
		WakeIsPaused:     true,
		WakeRemainingMS:  1500,
		LocalContext: LocalContext{
			SelfStatus:     event.Status{State: event.StatusStateIdle, Summary: "waiting for parent"},
			ChildStatus:    map[string]event.Status{"3": {State: event.StatusStateWorking, Summary: "running checks"}},
			LLMParseErrors: []string{"missing <next_wake>"},
		},
	})

	wants := []string{
		"request_id=req-1 task=7 agent=11",
		"state: blocked=true, status_blocked=true, approval_blocked=false, llm_in_flight=true, wake_scheduled=true, wake_paused=true, wake_remaining=1500ms",
		"self: idle - waiting for parent",
		"child[3]: working - running checks",
		"llm_parse_error: missing <next_wake>",
	}
	for _, want := range wants {
		if !strings.Contains(msg, want) {
			t.Fatalf("diagnostic missing %q in %q", want, msg)
		}
	}
	if strings.Contains(msg, `{"`) {
		t.Fatalf("diagnostic should not look like raw json: %q", msg)
	}
}
