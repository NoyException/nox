package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

type noopController struct{}

func (noopController) SayTask(_ context.Context, _ task.TaskID, _ string) error       { return nil }
func (noopController) PatchTask(_ context.Context, _ task.TaskID, _ task.Patch) error { return nil }
func (noopController) StopTask(_ context.Context, _ task.TaskID, _ string) error      { return nil }
func (noopController) KillTask(_ context.Context, _ task.TaskID, _ string) error      { return nil }
func (noopController) ApproveUserTool(_ context.Context, _ task.TaskID, _ string, _ string) error {
	return nil
}
func (noopController) RejectUserTool(_ context.Context, _ task.TaskID, _ string, _ string) error {
	return nil
}
func (noopController) CheckTask(_ context.Context, _ task.TaskID) error { return nil }

func TestApp_RefreshLeftShowsTaskStatusInlineInMainText(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusAborted})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	main, secondary := app.tasks.GetItemText(0)
	if main == "" {
		t.Fatal("expected task main text")
	}
	if !strings.Contains(main, "1 [red](aborted)[-] root") {
		t.Fatalf("main text = %q, want inline status", main)
	}
	if secondary != "" {
		t.Fatalf("secondary text = %q, want empty secondary text", secondary)
	}
}

func TestApp_HandleCommand_CheckLogsQueuedMessage(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.handleCommand("CHECK 1")

	entries := app.cmdlog.Snapshot()
	if len(entries) == 0 {
		t.Fatal("expected command log entries")
	}
	last := entries[len(entries)-1]
	if !strings.Contains(last.Text, "CHECK requested for task 1") {
		t.Fatalf("last log = %q, want CHECK confirmation", last.Text)
	}
}

func TestProjection_SnapshotTasksTreeLines_UsesTreeStyleBranches(t *testing.T) {
	proj := NewProjection(10, 10)
	rootID := task.TaskID(1)
	_ = proj.graph.Add(&task.Task{ID: rootID, Summary: "root", Status: task.StatusRunning, Children: []task.TaskID{2, 3}})
	_ = proj.graph.Add(&task.Task{ID: 2, Parent: &rootID, Summary: "child-a", Status: task.StatusPending})
	_ = proj.graph.Add(&task.Task{ID: 3, Parent: &rootID, Summary: "child-b", Status: task.StatusPending, Children: []task.TaskID{4}})
	childBID := task.TaskID(3)
	_ = proj.graph.Add(&task.Task{ID: 4, Parent: &childBID, Summary: "grandchild", Status: task.StatusFinished})

	lines := proj.SnapshotTasksTreeLines()
	want := []string{
		"1 [white](running)[-] root",
		"├── 2 [white](pending)[-] child-a",
		"└── 3 [white](pending)[-] child-b",
		"    └── 4 [green](finished)[-] grandchild",
	}
	if len(lines) != len(want) {
		t.Fatalf("len(lines)=%d want %d; lines=%v", len(lines), len(want), lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines[%d]=%q want %q (all=%v)", i, lines[i], want[i], lines)
		}
	}
}

func TestProjection_SnapshotTasksTreeLines_OverridesRunningWithAgentState(t *testing.T) {
	proj := NewProjection(10, 10)
	rootID := uint64(1)
	childID := uint64(2)
	_ = proj.graph.Add(&task.Task{ID: task.TaskID(rootID), Summary: "root", Status: task.StatusRunning, Children: []task.TaskID{task.TaskID(childID)}})
	_ = proj.graph.Add(&task.Task{ID: task.TaskID(childID), Parent: uint64TaskIDPtr(rootID), Summary: "child", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionResult, TaskID: &rootID, Payload: event.MustMarshalPayload(event.ActionResultPayload{Kind: string(llmreply.KindStatus), Payload: llmreply.StatusUpdatePayload{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "waiting"}}})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeActionResult, TaskID: &childID, Payload: event.MustMarshalPayload(event.ActionResultPayload{Kind: string(llmreply.KindStatus), Payload: llmreply.StatusUpdatePayload{Status: llmreply.Status{State: llmreply.StateRequestDecision, Summary: "needs approval"}}})})

	lines := proj.SnapshotTasksTreeLines()
	want := []string{
		"1 [blue](idle)[-] root",
		"└── 2 [magenta](request_decision)[-] child",
	}
	if len(lines) != len(want) {
		t.Fatalf("len(lines)=%d want %d; lines=%v", len(lines), len(want), lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines[%d]=%q want %q (all=%v)", i, lines[i], want[i], lines)
		}
	}
}

func TestProjection_SnapshotTasksTreeLines_WorkingAgentStateDisplaysWorking(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})
	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionResult, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionResultPayload{Kind: string(llmreply.KindStatus), Payload: llmreply.StatusUpdatePayload{Status: llmreply.Status{State: llmreply.StateWorking, Summary: "actively progressing"}}})})

	lines := proj.SnapshotTasksTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [yellow](working)[-] root" {
		t.Fatalf("line=%q want working display", lines[0])
	}
}

func TestProjection_NonStatusActionsDoNotClearAgentStatus(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionResult, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionResultPayload{
		Kind: string(llmreply.KindStatus),
		Payload: llmreply.StatusUpdatePayload{
			Status: llmreply.Status{State: llmreply.StateWorking, Summary: "actively progressing"},
		},
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeActionRequested, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionRequestedPayload{
		Kind:  string(llmreply.KindTool),
		Name:  "filesystem",
		Input: map[string]any{"method": "list", "path": "."},
	})})
	proj.Apply(event.Event{Seq: 3, Type: event.TypeActionResult, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionResultPayload{
		Kind:    string(llmreply.KindTool),
		Name:    "filesystem",
		Summary: "listed files",
	})})

	lines := proj.SnapshotTasksTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [yellow](working)[-] root" {
		t.Fatalf("line=%q want working display to survive non-status actions", lines[0])
	}
}

func TestProjection_AgentLifecycleClearsProjectedStatus(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	aid := uint64(11)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionResult, TaskID: &tid, AgentID: &aid, Payload: event.MustMarshalPayload(event.ActionResultPayload{
		Kind: string(llmreply.KindStatus),
		Payload: llmreply.StatusUpdatePayload{
			Status: llmreply.Status{State: llmreply.StateIdle, Summary: "waiting"},
		},
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeAgentExit, TaskID: &tid, AgentID: &aid, Payload: event.MustMarshalPayload(event.AgentExitPayload{
		Reason: "finished turn",
	})})

	lines := proj.SnapshotTasksTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [white](running)[-] root" {
		t.Fatalf("line=%q want running after agent exit clears projected status", lines[0])
	}
}

func TestProjection_PendingApprovalsAddedAndClearedByApprovalEvents(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			RequestID: "req-7",
			Tool:      "terminal_input",
			Reason:    "dangerous command",
			Input: map[string]any{
				"pid":  float64(1001),
				"text": "dir",
			},
		}),
	})

	items := proj.SnapshotPendingApprovals()
	if len(items) != 1 {
		t.Fatalf("len(items)=%d want 1", len(items))
	}
	if items[0].TaskID != 7 || items[0].RequestID != "req-7" || items[0].Tool != "terminal_input" {
		t.Fatalf("unexpected pending approval: %+v", items[0])
	}
	if items[0].Action != `send to pid=1001: "dir"` {
		t.Fatalf("action summary = %q", items[0].Action)
	}

	proj.Apply(event.Event{
		Seq:    2,
		Type:   event.TypeUserApprovalGranted,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{
			RequestID: "req-7",
			Tool:      "terminal_input",
		}),
	})
	if got := proj.SnapshotPendingApprovals(); len(got) != 0 {
		t.Fatalf("expected approvals to clear after grant, got %+v", got)
	}

	proj.Apply(event.Event{
		Seq:    3,
		Type:   event.TypeUserApprovalRequested,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			RequestID: "req-8",
			Tool:      "terminal_input",
			Reason:    "dangerous command again",
		}),
	})
	proj.Apply(event.Event{
		Seq:    4,
		Type:   event.TypeUserApprovalRejected,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{
			RequestID: "req-8",
			Tool:      "terminal_input",
		}),
	})
	if got := proj.SnapshotPendingApprovals(); len(got) != 0 {
		t.Fatalf("expected approvals to clear after reject, got %+v", got)
	}
}

func TestApp_RenderPendingApprovalsShowsRequestIDAndClearsWhenResolved(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(noopController{}, proj)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: uint64Ptr(3),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			RequestID: "req-3",
			Tool:      "terminal_input",
			Reason:    "send risky input",
			Input: map[string]any{
				"pid":  float64(4321),
				"text": "Remove-Item -Recurse temp",
			},
		}),
	})

	app.refreshRight()
	text := app.approvals.GetText(true)
	if !strings.Contains(text, "req-3") {
		t.Fatalf("approval text = %q, want request id", text)
	}
	if !strings.Contains(text, "APPROVE 3 req-3") || !strings.Contains(text, "REJECT 3 req-3") {
		t.Fatalf("approval text = %q, want approve/reject commands", text)
	}
	if !strings.Contains(text, `action: send to pid=4321: "Remove-Item -Recurse temp"`) {
		t.Fatalf("approval text = %q, want dangerous action summary", text)
	}
	if got := app.approvals.GetTitle(); !strings.Contains(got, "1") {
		t.Fatalf("title = %q, want count", got)
	}
	if app.rightColumn.GetItemCount() < 4 {
		t.Fatalf("unexpected right column item count: %d", app.rightColumn.GetItemCount())
	}

	proj.Apply(event.Event{
		Seq:    2,
		Type:   event.TypeUserApprovalRejected,
		TaskID: uint64Ptr(3),
		Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{
			RequestID: "req-3",
			Tool:      "terminal_input",
		}),
	})
	app.refreshRight()
	if got := strings.TrimSpace(app.approvals.GetText(true)); got != "" {
		t.Fatalf("approval text after clear = %q, want empty", got)
	}
	if got := app.approvals.GetTitle(); got != "Pending approvals" {
		t.Fatalf("title after clear = %q", got)
	}
}

func TestApp_RenderPendingApprovalsAdjustsTemporaryPanelHeight(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(noopController{}, proj)
	app.refreshRight()
	if app.approvalsHeight != 0 {
		t.Fatalf("initial approval height = %d, want 0", app.approvalsHeight)
	}

	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: uint64Ptr(9),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			RequestID: "req-9",
			Tool:      "filesystem",
			Reason:    "needs approval",
			Input:     map[string]any{"method": "delete", "path": "tmp"},
		}),
	})
	app.refreshRight()
	if app.approvalsHeight <= 0 {
		t.Fatalf("approval height after request = %d, want > 0", app.approvalsHeight)
	}

	proj.Apply(event.Event{
		Seq:    2,
		Type:   event.TypeUserApprovalGranted,
		TaskID: uint64Ptr(9),
		Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{
			RequestID: "req-9",
			Tool:      "filesystem",
		}),
	})
	app.refreshRight()
	if app.approvalsHeight != 0 {
		t.Fatalf("approval height after clear = %d, want 0", app.approvalsHeight)
	}
}

func uint64Ptr(v uint64) *uint64 { return &v }
func uint64TaskIDPtr(id uint64) *task.TaskID {
	tid := task.TaskID(id)
	return &tid
}
