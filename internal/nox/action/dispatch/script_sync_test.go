package dispatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
)

func TestScriptEventCaptureWaitPausesTimeoutWhileWaitingForUserApproval(t *testing.T) {
	capture := newScriptEventCapture(42)
	events := make(chan event.Event, 4)
	done := make(chan error, 1)
	waitTimeout := 50 * time.Millisecond

	go func() {
		_, err := capture.wait(context.Background(), action.ExecutionAsync, waitTimeout, events)
		done <- err
	}()

	events <- event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
		ActionID: 42,
		Tool:     "terminal",
		Reason:   "approval required",
	})}

	select {
	case err := <-done:
		t.Fatalf("wait returned while user approval was still pending: %v", err)
	case <-time.After(3 * waitTimeout):
	}

	events <- event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{
		ActionID: 42,
		Tool:     "terminal",
		Reason:   "approved",
	})}

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "timed out waiting for tool result") {
			t.Fatalf("wait error after grant = %v, want local tool-result timeout", err)
		}
	case <-time.After(3 * waitTimeout):
		t.Fatal("expected wait timeout to restart after user approval was granted")
	}
}
