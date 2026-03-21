package tui

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestApp_HandleCommand_SayWhileWorkingShowsPendingUntilDelivered(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	proj.Apply(event.Event{
		TS:     time.Unix(10, 0),
		Type:   event.TypeStatusUpdated,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateWorking, Target: "llm in flight"},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.handleCommand("SAY 7 hello queued")

	if app.pendingInput == nil {
		t.Fatal("expected pending input")
	}
	if app.pendingInput.Kind != CmdLogPending {
		t.Fatalf("kind=%s", app.pendingInput.Kind)
	}
	if app.pendingInput.Tid != 7 || app.pendingInput.Text != "hello queued" {
		t.Fatalf("pending=%#v", app.pendingInput)
	}
	if got := ctrl.sayCalls; got != 1 {
		t.Fatalf("sayCalls=%d want=1", got)
	}

	ev := event.Event{
		TS:     time.Unix(11, 0),
		Type:   event.TypeSayDelivered,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{
			Message: "hello queued",
		}),
	}
	if !proj.ApplyIfNew(ev) {
		t.Fatal("expected say delivered to apply")
	}
	if msg := proj.PendingUserMessage(ev); msg != "hello queued" {
		t.Fatalf("msg=%q", msg)
	}
	if msg := proj.PendingUserMessage(event.Event{Type: event.TypeTaskCreated}); msg != "" {
		t.Fatalf("unexpected msg=%q", msg)
	}
	if app.pendingInput == nil {
		t.Fatal("pending input unexpectedly cleared before event processing")
	}
	if msg := proj.PendingUserMessage(ev); msg != "" && app.pendingInput != nil && app.pendingInput.Text == msg {
		app.pendingInput = nil
	}
	for _, ce := range proj.EventToCmdLogEntries(ev) {
		app.appendCmdLog(ce)
	}

	if app.pendingInput != nil {
		t.Fatalf("pendingInput=%#v want nil", app.pendingInput)
	}
	snap := app.cmdlog.Snapshot()
	found := false
	for _, item := range snap {
		if item.Text == "User: hello queued" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected delivered user log, got %#v", snap)
	}
}

func TestApp_HandleCommand_SayWhileIdleDoesNotShowPending(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	proj.Apply(event.Event{
		TS:     time.Unix(10, 0),
		Type:   event.TypeStatusUpdated,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting"},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.handleCommand("SAY 7 hello immediate")

	if app.pendingInput != nil {
		t.Fatalf("pendingInput=%#v want nil", app.pendingInput)
	}
	if got := ctrl.sayCalls; got != 1 {
		t.Fatalf("sayCalls=%d want=1", got)
	}
}

type stubController struct {
	sayCalls int
}

func (s *stubController) SayTask(ctx context.Context, tid task.TaskID, text string) error {
	s.sayCalls++
	return nil
}

func (s *stubController) PatchTask(ctx context.Context, tid task.TaskID, patch task.Patch) error {
	return nil
}

func (s *stubController) StopTask(ctx context.Context, tid task.TaskID, reason string) error {
	return nil
}

func (s *stubController) KillTask(ctx context.Context, tid task.TaskID, reason string) error {
	return nil
}

func (s *stubController) ApproveUserTool(ctx context.Context, tid task.TaskID, actionID uint64, reason string) error {
	return nil
}

func (s *stubController) RejectUserTool(ctx context.Context, tid task.TaskID, actionID uint64, reason string) error {
	return nil
}

func (s *stubController) CheckTask(ctx context.Context, tid task.TaskID) error {
	return nil
}

func (s *stubController) CompressTask(ctx context.Context, tid task.TaskID, targetTokens int) error {
	return nil
}
