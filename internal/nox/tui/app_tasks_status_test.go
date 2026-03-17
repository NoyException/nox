package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"github.com/rivo/tview"
)

type noopController struct{}

func (noopController) SayTask(_ context.Context, _ task.TaskID, _ string) error       { return nil }
func (noopController) PatchTask(_ context.Context, _ task.TaskID, _ task.Patch) error { return nil }
func (noopController) StopTask(_ context.Context, _ task.TaskID, _ string) error      { return nil }
func (noopController) KillTask(_ context.Context, _ task.TaskID, _ string) error      { return nil }
func (noopController) ApproveUserTool(_ context.Context, _ task.TaskID, _ uint64, _ string) error {
	return nil
}
func (noopController) RejectUserTool(_ context.Context, _ task.TaskID, _ uint64, _ string) error {
	return nil
}
func (noopController) CheckTask(_ context.Context, _ task.TaskID) error { return nil }
func (noopController) CompressTask(_ context.Context, _ task.TaskID, _ int) error {
	return nil
}

type updatingController struct {
	noopController
	calls    int
	state    tool.State
	rendered action.Rendered
}

func (c *updatingController) UpdateDetachedAction(_ context.Context, _ uint64, _ map[string]any) (tool.State, action.Rendered, error) {
	c.calls++
	return c.state, c.rendered, nil
}

func TestApp_RefreshLeftShowsTaskStatusInlineInMainText(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusAborted})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	cell := app.tasks.GetCell(0, 0)
	if cell == nil {
		t.Fatal("expected task cell")
	}
	main := cell.Text
	if main == "" {
		t.Fatal("expected task main text")
	}
	if !strings.Contains(main, "1 (aborted) root") {
		t.Fatalf("main text = %q, want inline status", main)
	}
}

func TestApp_RefreshLeftShowsProjectedSummaryInSecondColumn(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})
	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateIdle, Summary: "waiting for parent"},
	})})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	cell := app.tasks.GetCell(0, 1)
	if cell == nil {
		t.Fatal("expected summary cell")
	}
	if got := cell.Text; got != "waiting for parent" {
		t.Fatalf("summary cell = %q", got)
	}
}

func TestApp_HandleCommand_CheckDoesNotAppendSuccessLog(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	before := len(app.cmdlog.Snapshot())
	app.handleCommand("CHECK 1")

	entries := app.cmdlog.Snapshot()
	if len(entries) != before {
		t.Fatalf("CHECK should not append a success log; before=%d after=%d", before, len(entries))
	}
}

func TestApp_HandleCommand_CompressDoesNotAppendSuccessLog(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	before := len(app.cmdlog.Snapshot())
	app.handleCommand("COMPRESS 1")

	entries := app.cmdlog.Snapshot()
	if len(entries) != before {
		t.Fatalf("COMPRESS should not append a success log; before=%d after=%d", before, len(entries))
	}
}

func TestParseTaskIDFromMain_ExtractsNestedTaskID(t *testing.T) {
	if got := parseTaskIDFromMain("鈹斺攢鈹€ 42 [yellow](working)[-] child"); got != 42 {
		t.Fatalf("got %d want 42", got)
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

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &rootID, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "waiting"}})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeStatusUpdated, TaskID: &childID, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateRequestDecision, Summary: "needs approval"}})})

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
	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateWorking, Summary: "actively progressing"}})})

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

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateWorking, Summary: "actively progressing"},
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeActionStart, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionStartPayload{
		Kind: string(action.KindFilesystem),
		Name: "filesystem",
	})})
	proj.Apply(event.Event{Seq: 3, Type: event.TypeActionProgress, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:      string(action.KindFilesystem),
		Name:      "filesystem",
		Status:    "completed",
		Summary:   "listed files",
		RenderKey: "dir:.",
	})})

	lines := proj.SnapshotTasksTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [yellow](working)[-] root" {
		t.Fatalf("line=%q want working display to survive non-status actions", lines[0])
	}
}

func TestProjection_ActionProgressTracksDetachedSnapshotByRenderKey(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionProgress, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindFilesystem),
		Name:          "filesystem",
		ActionID:      1,
		Status:        "running",
		RenderKey:     "file:go.mod",
		Summary:       "filesystem.read_range \"go.mod\" lines 1-2",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
		Output: map[string]any{
			"method": "read_range",
			"path":   "go.mod",
			"lines": []map[string]any{
				{"line": 1, "text": "module github.com/nox"},
			},
		},
	})})

	items := proj.SnapshotActionSnapshots()
	if len(items) != 1 {
		t.Fatalf("len(items)=%d want 1", len(items))
	}
	if items[0].RenderKey != "file:go.mod" || items[0].ActionID != 1 || items[0].Status != "running" {
		t.Fatalf("unexpected detached action snapshot: %+v", items[0])
	}

	line := FormatEventOneLine(event.Event{TS: time.Unix(10, 0), Type: event.TypeActionProgress, TaskID: &tid, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Name:      "filesystem",
		Status:    "completed",
		RenderKey: "file:go.mod",
		Summary:   "filesystem.read_range \"go.mod\" lines 1-2",
	})})
	if !strings.Contains(line, "action_progress") || !strings.Contains(line, "key=file:go.mod") {
		t.Fatalf("formatted line = %q", line)
	}
}

func TestApp_RenderActionSnapshotsShowsSnapshotsForSelectedTask(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(noopController{}, proj)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})
	_ = proj.graph.Add(&task.Task{ID: 2, Summary: "other", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionProgress, TaskID: uint64Ptr(1), Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindFilesystem),
		Name:          "filesystem",
		ActionID:      1,
		Status:        "running",
		RenderKey:     "file:go.mod",
		Summary:       "filesystem.read_range \"go.mod\" lines 1-2",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeActionProgress, TaskID: uint64Ptr(2), Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      2,
		Status:        "running",
		RenderKey:     "terminal:123",
		Summary:       "terminal pid=123 running",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
	})})
	proj.SelectTask(1)

	app.refreshRight()
	if got := app.detached.GetItemCount(); got != 1 {
		t.Fatalf("snapshot item count = %d want 1", got)
	}
	main, secondary := app.detached.GetItemText(0)
	if !strings.Contains(main, "A1 [running]") || !strings.Contains(secondary, "filesystem") {
		t.Fatalf("unexpected detached row: %q / %q", main, secondary)
	}
	if title := app.detached.GetTitle(); !strings.Contains(title, "Action Snapshots for task 1") {
		t.Fatalf("snapshot title = %q", title)
	}
}

func TestApp_OpenDetachedPreview_RefreshesDetachedActionBeforeRender(t *testing.T) {
	proj := NewProjection(10, 10)
	ctrl := &updatingController{
		state: tool.State{
			ActionID:  1,
			Name:      "terminal",
			RenderKey: "terminal:123",
			Status:    tool.StatusRunning,
			Summary:   "terminal pid=123 running",
		},
		rendered: action.Rendered{
			ActionID:  1,
			RenderKey: "terminal:123",
			Summary:   "terminal pid=123 running",
			Display:   "[sent] > echo ready\n[received] < ready\n[status] still running",
		},
	}
	app := NewApp(ctrl, proj)
	proj.Apply(event.Event{Seq: 1, Type: event.TypeActionProgress, TaskID: uint64Ptr(1), Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:          string(action.KindTerminal),
		Name:          "terminal",
		ActionID:      1,
		Status:        "running",
		RenderKey:     "terminal:123",
		Summary:       "terminal pid=123 running",
		Display:       "[received] < (no output yet)\n[status] still running",
		Visibility:    string(action.VisibilityAttached),
		ExecutionMode: string(action.ExecutionGraceAsync),
	})})

	app.refreshRight()
	app.openActionSnapshotPreview(0)

	if ctrl.calls != 1 {
		t.Fatalf("UpdateDetachedAction calls = %d want 1", ctrl.calls)
	}
	if got := app.actionSnapshotItems[0].Display; !strings.Contains(got, "[sent] > echo ready") || !strings.Contains(got, "[received] < ready") {
		t.Fatalf("preview display = %q", got)
	}
}

func TestApp_GlobalTabDoesNotSwallowPreviewTab(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	capture := app.ui.GetInputCapture()
	if capture == nil {
		t.Fatal("expected global input capture")
	}
	tab := tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone)

	if got := capture(tab); got != nil {
		t.Fatalf("tab without preview = %v, want nil so main focus cycle handles it", got)
	}

	app.pages.AddPage("cmdlog-preview", tview.NewBox(), true, true)
	defer app.pages.RemovePage("cmdlog-preview")

	if got := capture(tab); got == nil || got.Key() != tcell.KeyTAB {
		t.Fatalf("tab with preview should pass through to preview, got %#v", got)
	}
}

func TestProjection_AgentLifecycleClearsProjectedStatus(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	aid := uint64(11)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, AgentID: &aid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateIdle, Summary: "waiting"},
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
			ActionID: 7,
			Tool:     "terminal",
			Reason:   "dangerous command",
			Input: map[string]any{
				"pid":     float64(1001),
				"content": "dir",
			},
		}),
	})

	items := proj.SnapshotPendingApprovals()
	if len(items) != 1 {
		t.Fatalf("len(items)=%d want 1", len(items))
	}
	if items[0].TaskID != 7 || items[0].ActionID != 7 || items[0].Tool != "terminal" {
		t.Fatalf("unexpected pending approval: %+v", items[0])
	}
	if items[0].Action != `execute in pid=1001: "dir"` {
		t.Fatalf("action summary = %q", items[0].Action)
	}

	proj.Apply(event.Event{
		Seq:    2,
		Type:   event.TypeUserApprovalGranted,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{
			ActionID: 7,
			Tool:     "terminal",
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
			ActionID: 8,
			Tool:     "terminal",
			Reason:   "dangerous command again",
		}),
	})
	proj.Apply(event.Event{
		Seq:    4,
		Type:   event.TypeUserApprovalRejected,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{
			ActionID: 8,
			Tool:     "terminal",
		}),
	})
	if got := proj.SnapshotPendingApprovals(); len(got) != 0 {
		t.Fatalf("expected approvals to clear after reject, got %+v", got)
	}
}

func TestProjection_PermissionRequestedAppearsInPendingApprovals(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypePermissionRequested,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.PermissionRequestedPayload{
			ActionID: 9,
			Tool:     "apply_patch",
			Reason:   "write access denied by scope",
			Target:   "supervisor",
			Input:    map[string]any{"targets": []string{"foo.txt", "bar.txt"}},
			RequestedScope: task.Scope{
				Paths:   []string{"foo.txt", "bar.txt"},
				Perms:   task.ScopeRW,
				Network: task.NetworkDeny,
			},
		}),
	})

	items := proj.SnapshotPendingApprovals()
	if len(items) != 1 {
		t.Fatalf("len(items)=%d want 1", len(items))
	}
	if items[0].Target != "supervisor" {
		t.Fatalf("target=%q want supervisor", items[0].Target)
	}
	if len(items[0].Scope.Paths) != 2 || items[0].Scope.Paths[0] != "foo.txt" || items[0].Scope.Paths[1] != "bar.txt" {
		t.Fatalf("scope paths=%v", items[0].Scope.Paths)
	}

	proj.Apply(event.Event{
		Seq:    2,
		Type:   event.TypePermissionGranted,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.PermissionGrantedPayload{
			ActionID: 9,
			Tool:     "apply_patch",
		}),
	})
	if got := proj.SnapshotPendingApprovals(); len(got) != 0 {
		t.Fatalf("expected approvals to clear after permission grant, got %+v", got)
	}
}

func TestApp_RenderPendingApprovalsShowsActionIDAndClearsWhenResolved(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(noopController{}, proj)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: uint64Ptr(3),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 3,
			Tool:     "terminal",
			Reason:   "send risky input",
			Input: map[string]any{
				"pid":     float64(4321),
				"content": "Remove-Item -Recurse temp",
			},
		}),
	})

	app.refreshRight()
	text := app.approvals.GetText(true)
	if !strings.Contains(text, "3") {
		t.Fatalf("approval text = %q, want action id", text)
	}
	if !strings.Contains(text, "APPROVE 3 3") || !strings.Contains(text, "REJECT 3 3") {
		t.Fatalf("approval text = %q, want approve/reject commands", text)
	}
	if !strings.Contains(text, `action: execute in pid=4321: "Remove-Item -Recurse temp"`) {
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
			ActionID: 3,
			Tool:     "terminal",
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
			ActionID: 9,
			Tool:     "filesystem",
			Reason:   "needs approval",
			Input:    map[string]any{"method": "delete", "path": "tmp"},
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
			ActionID: 9,
			Tool:     "filesystem",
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
