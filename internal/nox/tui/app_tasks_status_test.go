package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"github.com/rivo/tview"
)

type noopController struct{}

func (noopController) SayTask(_ context.Context, _ task.TaskID, _ string) error { return nil }
func (noopController) ContinueTask(_ context.Context, _ task.TaskID) error      { return nil }
func (noopController) CreateSession(_ context.Context, _ string, _ task.Role) (task.TaskID, error) {
	return 0, nil
}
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

type createSessionController struct {
	createdID task.TaskID
}

type sayController struct {
	tid     task.TaskID
	message string
}

func (c createSessionController) SayTask(_ context.Context, _ task.TaskID, _ string) error {
	return nil
}
func (c createSessionController) ContinueTask(_ context.Context, _ task.TaskID) error { return nil }
func (c createSessionController) CreateSession(_ context.Context, _ string, _ task.Role) (task.TaskID, error) {
	return c.createdID, nil
}
func (c createSessionController) PatchTask(_ context.Context, _ task.TaskID, _ task.Patch) error {
	return nil
}
func (c createSessionController) StopTask(_ context.Context, _ task.TaskID, _ string) error {
	return nil
}
func (c createSessionController) KillTask(_ context.Context, _ task.TaskID, _ string) error {
	return nil
}
func (c createSessionController) ApproveUserTool(_ context.Context, _ task.TaskID, _ uint64, _ string) error {
	return nil
}
func (c createSessionController) RejectUserTool(_ context.Context, _ task.TaskID, _ uint64, _ string) error {
	return nil
}
func (c createSessionController) CheckTask(_ context.Context, _ task.TaskID) error { return nil }
func (c createSessionController) CompressTask(_ context.Context, _ task.TaskID, _ int) error {
	return nil
}

func (c *sayController) SayTask(_ context.Context, tid task.TaskID, message string) error {
	c.tid = tid
	c.message = message
	return nil
}
func (*sayController) ContinueTask(_ context.Context, _ task.TaskID) error { return nil }
func (*sayController) CreateSession(_ context.Context, _ string, _ task.Role) (task.TaskID, error) {
	return 0, nil
}
func (*sayController) PatchTask(_ context.Context, _ task.TaskID, _ task.Patch) error { return nil }
func (*sayController) StopTask(_ context.Context, _ task.TaskID, _ string) error      { return nil }
func (*sayController) KillTask(_ context.Context, _ task.TaskID, _ string) error      { return nil }
func (*sayController) ApproveUserTool(_ context.Context, _ task.TaskID, _ uint64, _ string) error {
	return nil
}
func (*sayController) RejectUserTool(_ context.Context, _ task.TaskID, _ uint64, _ string) error {
	return nil
}
func (*sayController) CheckTask(_ context.Context, _ task.TaskID) error { return nil }
func (*sayController) CompressTask(_ context.Context, _ task.TaskID, _ int) error {
	return nil
}

func TestApp_RefreshLeftShowsTaskStatusInlineInMainText(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusAborted})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	cell := app.tasks.GetCell(1, 0)
	if cell == nil {
		t.Fatal("expected task cell")
	}
	main := cell.Text
	if main == "" {
		t.Fatal("expected task main text")
	}
	if !strings.Contains(main, "1 (aborted)") {
		t.Fatalf("main text = %q, want inline status", main)
	}
	if strings.Contains(main, "root") {
		t.Fatalf("main text = %q, should not include summary", main)
	}
}

func TestApp_RefreshLeftShowsProjectedSummaryInSecondColumn(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})
	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting for parent"},
	})})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	cell := app.tasks.GetCell(1, 1)
	if cell == nil {
		t.Fatal("expected summary cell")
	}
	if got := cell.Text; got != "waiting for parent" {
		t.Fatalf("summary cell = %q", got)
	}
}

func TestApp_NewAppRendersNewSessionEntryAtTop(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	cell := app.tasks.GetCell(0, 0)
	if cell == nil {
		t.Fatal("expected new session cell")
	}
	if got := cell.Text; got != "+ new session" {
		t.Fatalf("top cell = %q", got)
	}
}

func TestApp_NewAppFocusesSessionsTable(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	if app.ui.GetFocus() != app.tasks {
		t.Fatal("expected sessions table focus on startup")
	}
}

func TestApp_CreateSessionDialog_TabDoesNotCloseDialog(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.openCreateSessionDialog()
	if !app.pages.HasPage("create-session") {
		t.Fatal("expected create-session page")
	}
	page, _ := app.pages.GetFrontPage()
	if page != "create-session" {
		t.Fatalf("front page = %q", page)
	}
}

func TestApp_HandleCommand_CheckDoesNotAppendSuccessLog(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	before := len(app.cmdlog.Snapshot())
	app.handleCommand("/check 1")

	entries := app.cmdlog.Snapshot()
	if len(entries) != before {
		t.Fatalf("CHECK should not append a success log; before=%d after=%d", before, len(entries))
	}
}

func TestApp_HandleCommand_CompressDoesNotAppendSuccessLog(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	before := len(app.cmdlog.Snapshot())
	app.handleCommand("/compress 1")

	entries := app.cmdlog.Snapshot()
	if len(entries) != before {
		t.Fatalf("COMPRESS should not append a success log; before=%d after=%d", before, len(entries))
	}
}

func TestApp_RefreshCmdLogView_FiltersEntriesBySelectedSession(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "one"})
	_ = proj.graph.Add(&task.Task{ID: 2, Summary: "two"})
	proj.SelectTask(1)
	app := NewApp(noopController{}, proj)
	app.proj.SelectTask(1)

	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, Tid: 1, Text: "session one"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, Tid: 2, Text: "session two"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogRuntime, Tid: 0, Text: "global"})

	app.refreshCmdLogView()

	if len(app.cmdlogItems) != 1 {
		t.Fatalf("visible items=%d want 1; items=%#v", len(app.cmdlogItems), app.cmdlogItems)
	}
	if app.cmdlogItems[0].Tid != 1 || app.cmdlogItems[0].Text != "session one" {
		t.Fatalf("visible item=%#v", app.cmdlogItems[0])
	}
}

func TestParseTaskIDFromMain_ExtractsNestedTaskID(t *testing.T) {
	if got := parseTaskIDFromMain("prefix 42 [yellow](working)[-] child"); got != 42 {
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
		"1 [white](running)[-] [gray]worker[-]",
		"├── 2 [white](pending)[-]",
		"└── 3 [white](pending)[-]",
		"    └── 4 [green](finished)[-]",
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

func TestApp_GlobalTabReturnsToInputBeforeSessions(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.ui.SetFocus(app.tasks)
	app.focusNextPane()
	if app.ui.GetFocus() != app.input {
		t.Fatal("expected input focus after sessions")
	}
	app.focusNextPane()
	if app.ui.GetFocus() != app.tasks {
		t.Fatal("expected sessions focus after input")
	}
}

func TestApp_CreateSessionDialogSelectsCreatedSession(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&task.Task{ID: 42, Role: task.RoleWorker, Summary: "created", Status: task.StatusPending})
	app := NewApp(createSessionController{createdID: 42}, proj)
	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, Tid: 1, Text: "session one"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, Tid: 42, Text: "session forty-two"})

	if err := app.createSessionAndSelect(context.Background(), task.RoleWorker); err != nil {
		t.Fatalf("createSessionAndSelect() error = %v", err)
	}

	if got := proj.SelectedTask(); got != 42 {
		t.Fatalf("selected task=%d want 42", got)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
	row, _ := app.tasks.GetSelection()
	if row != 1 {
		t.Fatalf("selected row=%d want 1", row)
	}
	if len(app.cmdlogItems) != 1 || app.cmdlogItems[0].Tid != 42 {
		t.Fatalf("visible cmdlog items=%#v want only task 42", app.cmdlogItems)
	}
}

func TestApp_CreateSessionDialogSelectsCreatedSessionAfterTaskAppears(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(createSessionController{createdID: 42}, proj)
	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, Tid: 1, Text: "session one"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, Tid: 42, Text: "session forty-two"})

	if err := app.createSessionAndSelect(context.Background(), task.RoleWorker); err != nil {
		t.Fatalf("createSessionAndSelect() error = %v", err)
	}
	if got := proj.SelectedTask(); got != 42 {
		t.Fatalf("selected task=%d want 42", got)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
	row, _ := app.tasks.GetSelection()
	if row != 0 {
		t.Fatalf("selected row before task appears=%d want 0", row)
	}

	_ = proj.graph.Add(&task.Task{ID: 42, Role: task.RoleWorker, Summary: "created", Status: task.StatusPending})
	app.refreshLeft()

	row, _ = app.tasks.GetSelection()
	if row != 1 {
		t.Fatalf("selected row after task appears=%d want 1", row)
	}
	if got := app.pendingSelectedTask; got != 0 {
		t.Fatalf("pendingSelectedTask=%d want 0", got)
	}
	if len(app.cmdlogItems) != 1 || app.cmdlogItems[0].Tid != 42 {
		t.Fatalf("visible cmdlog items after task appears=%#v want only task 42", app.cmdlogItems)
	}
}

func TestApp_SubmitInputSendsMultilineMessage(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&task.Task{ID: 7, Summary: "selected"})
	proj.SelectTask(7)
	ctrl := &sayController{}
	app := NewApp(ctrl, proj)

	app.input.SetText("hello\nworld", true)
	app.refreshInputHeight()
	app.submitInput()

	if ctrl.tid != 7 {
		t.Fatalf("sent tid=%d want 7", ctrl.tid)
	}
	if ctrl.message != "hello\nworld" {
		t.Fatalf("sent message=%q", ctrl.message)
	}
	if got := app.input.GetText(); got != "" {
		t.Fatalf("input text=%q want empty", got)
	}
	if got := app.input.GetFieldHeight(); got != 1 {
		t.Fatalf("input height=%d want 1", got)
	}
}

func TestApp_RefreshInputHeightGrowsWithNewlines(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	app.input.SetText("one\ntwo\nthree", true)
	app.refreshInputHeight()

	if got := app.input.GetFieldHeight(); got != 3 {
		t.Fatalf("input height=%d want 3", got)
	}
}

func TestApp_RefreshInputHeightResetsViewportWhenGrowthMakesAllLinesVisible(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	app.input.SetText("one\ntwo", true)
	app.input.SetOffset(1, 0)
	app.refreshInputHeight()

	rowOffset, _ := app.input.GetOffset()
	if rowOffset != 0 {
		t.Fatalf("row offset=%d want 0", rowOffset)
	}
}

func TestApp_RefreshInputHeightKeepsCursorVisibleAfterNewline(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	app.input.SetText("one\ntwo", true)
	app.input.SetOffset(1, 0)
	app.refreshInputHeight()

	fromRow, _, _, _ := app.input.GetCursor()
	rowOffset, _ := app.input.GetOffset()
	if fromRow < rowOffset {
		t.Fatalf("cursor row=%d should be visible at offset=%d", fromRow, rowOffset)
	}
	if fromRow >= rowOffset+app.input.GetFieldHeight() {
		t.Fatalf("cursor row=%d should fit within height=%d from offset=%d", fromRow, app.input.GetFieldHeight(), rowOffset)
	}
}

func TestApp_InputCursorPastTopLine(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	app.input.SetText("one\ntwo\nthree", true)
	app.refreshInputHeight()
	app.input.SetOffset(1, 0)

	if !app.inputCursorPastTopLine() {
		t.Fatal("expected cursor below top visible line")
	}

	app.input.SetText("one", true)
	app.refreshInputHeight()
	if app.inputCursorPastTopLine() {
		t.Fatal("expected single-line cursor to be on top visible line")
	}
}

func TestTUIHelpLines_MentionsEnterToSendAndAltEnterForNewline(t *testing.T) {
	joined := strings.Join(tuiHelpLines(), "\n")
	if !strings.Contains(joined, "Enter sends") {
		t.Fatalf("help text missing Enter send shortcut: %q", joined)
	}
	if !strings.Contains(joined, "Alt+Enter inserts newline") {
		t.Fatalf("help text missing Alt+Enter newline guidance: %q", joined)
	}
}

func TestProjection_SnapshotTasksTreeLines_OverridesRunningWithAgentState(t *testing.T) {
	proj := NewProjection(10, 10)
	rootID := uint64(1)
	childID := uint64(2)
	_ = proj.graph.Add(&task.Task{ID: task.TaskID(rootID), Role: task.RoleWorker, Summary: "root", Status: task.StatusRunning, Children: []task.TaskID{task.TaskID(childID)}})
	_ = proj.graph.Add(&task.Task{ID: task.TaskID(childID), Parent: uint64TaskIDPtr(rootID), Summary: "child", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &rootID, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting"}})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeStatusUpdated, TaskID: &childID, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateRequestDecision, Target: "needs approval"}})})

	lines := proj.SnapshotTasksTreeLines()
	want := []string{
		"1 [blue](idle)[-] [gray]worker[-]",
		"└── 2 [magenta](request_decision)[-]",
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
	_ = proj.graph.Add(&task.Task{ID: 1, Role: task.RoleWorker, Summary: "root", Status: task.StatusRunning})
	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateWorking, Target: "actively progressing"}})})

	lines := proj.SnapshotTasksTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [yellow](working)[-] [gray]worker[-]" {
		t.Fatalf("line=%q want working display", lines[0])
	}
}

func TestProjection_NonStatusActionsDoNotClearAgentStatus(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	_ = proj.graph.Add(&task.Task{ID: 1, Role: task.RoleWorker, Summary: "root", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateWorking, Target: "actively progressing"},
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
	if lines[0] != "1 [yellow](working)[-] [gray]worker[-]" {
		t.Fatalf("line=%q want working display to survive non-status actions", lines[0])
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

func TestApp_GlobalTabDoesNotSwallowCreateSessionDialogTab(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	capture := app.ui.GetInputCapture()
	if capture == nil {
		t.Fatal("expected global input capture")
	}
	tab := tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone)

	app.openCreateSessionDialog()
	defer app.pages.RemovePage("create-session")

	if got := capture(tab); got == nil || got.Key() != tcell.KeyTAB {
		t.Fatalf("tab with create-session should pass through to dialog, got %#v", got)
	}
}

func TestMapDialogArrowKeyToFocusCycle(t *testing.T) {
	tests := []struct {
		name string
		key  tcell.Key
		want tcell.Key
	}{
		{name: "right to tab", key: tcell.KeyRight, want: tcell.KeyTab},
		{name: "down to tab", key: tcell.KeyDown, want: tcell.KeyTab},
		{name: "left to backtab", key: tcell.KeyLeft, want: tcell.KeyBacktab},
		{name: "up to backtab", key: tcell.KeyUp, want: tcell.KeyBacktab},
		{name: "enter unchanged", key: tcell.KeyEnter, want: tcell.KeyEnter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := tcell.NewEventKey(tt.key, 0, tcell.ModAlt)
			got := mapDialogArrowKeyToFocusCycle(ev)
			if got == nil {
				t.Fatal("expected event")
			}
			if got.Key() != tt.want {
				t.Fatalf("key=%v want %v", got.Key(), tt.want)
			}
			if got.Modifiers() != tcell.ModAlt {
				t.Fatalf("modifiers=%v want %v", got.Modifiers(), tcell.ModAlt)
			}
		})
	}
}

func TestApp_RefreshCmdLogView_WrapsLongEntriesIntoMultipleRows(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.cmdlog = NewCmdLog(10)
	app.cmdlog.Append(CmdLogEntry{
		Kind: CmdLogAction,
		Text: strings.Repeat("very long terminal command ", 8),
	})
	app.cmdlogView.SetRect(0, 0, 40, 10)

	app.refreshCmdLogView()

	if len(app.cmdlogRowToItem) < 2 {
		t.Fatalf("expected wrapped rows, got %d", len(app.cmdlogRowToItem))
	}
	if got := app.cmdlogEntryIndexForRow(0); got != 0 {
		t.Fatalf("row 0 maps to item %d", got)
	}
	if got := app.cmdlogEntryIndexForRow(1); got != 0 {
		t.Fatalf("row 1 maps to item %d", got)
	}
}

func TestApp_AppendCmdLogNoRefresh_AppendsTailRowsWithoutFullRebuild(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.cmdlog = NewCmdLog(10)
	app.cmdlog.Append(CmdLogEntry{
		Kind: CmdLogAction,
		Text: "first entry",
	})
	app.cmdlogView.SetRect(0, 0, 80, 10)
	app.refreshCmdLogView()

	beforeRows := len(app.cmdlogRowToItem)
	beforeItems := len(app.cmdlogItems)
	ok := app.appendCmdLogNoRefresh(CmdLogEntry{
		Kind: CmdLogAction,
		Text: "second entry",
	})
	if !ok {
		t.Fatal("expected incremental append to succeed")
	}
	if len(app.cmdlogItems) != beforeItems+1 {
		t.Fatalf("cmdlogItems len=%d want %d", len(app.cmdlogItems), beforeItems+1)
	}
	if len(app.cmdlogRowToItem) <= beforeRows {
		t.Fatalf("row count=%d want > %d", len(app.cmdlogRowToItem), beforeRows)
	}
	if got := app.cmdlogEntryIndexForRow(len(app.cmdlogRowToItem) - 1); got != beforeItems {
		t.Fatalf("last row maps to item %d want %d", got, beforeItems)
	}
}

func TestProjection_AgentLifecycleClearsProjectedStatus(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(1)
	aid := uint64(11)
	_ = proj.graph.Add(&task.Task{ID: 1, Summary: "root", Status: task.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, TaskID: &tid, AgentID: &aid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting"},
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeAgentExit, TaskID: &tid, AgentID: &aid, Payload: event.MustMarshalPayload(event.AgentExitPayload{
		Reason: "finished turn",
	})})

	lines := proj.SnapshotTasksTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [white](running)[-] [gray]worker[-]" {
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

func TestProjection_SnapshotPendingApprovalsPreservesQueueOrder(t *testing.T) {
	proj := NewProjection(10, 10)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: uint64Ptr(8),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 10,
			Tool:     "terminal",
			Reason:   "first",
		}),
	})
	proj.Apply(event.Event{
		Seq:    2,
		Type:   event.TypeUserApprovalRequested,
		TaskID: uint64Ptr(9),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 20,
			Tool:     "filesystem",
			Reason:   "second",
		}),
	})
	items := proj.SnapshotPendingApprovals()
	if len(items) != 2 {
		t.Fatalf("len(items)=%d want 2", len(items))
	}
	if items[0].ActionID != 10 || items[1].ActionID != 20 {
		t.Fatalf("unexpected queue order: %+v", items)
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

func TestApp_RenderPendingApprovalsUsesImplicitCommandsAndClearsWhenResolved(t *testing.T) {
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
	if !strings.Contains(text, "approval terminal") {
		t.Fatalf("approval text = %q, want approval label", text)
	}
	if !strings.Contains(text, "/approve") || !strings.Contains(text, "/reject") {
		t.Fatalf("approval text = %q, want approve/reject commands", text)
	}
	if strings.Contains(text, "APPROVE 3 3") || strings.Contains(text, "REJECT 3 3") {
		t.Fatalf("approval text = %q, should not expose session/action ids in commands", text)
	}
	if !strings.Contains(text, `execute in pid=4321: "Remove-Item -Recurse temp"`) {
		t.Fatalf("approval text = %q, want dangerous action summary", text)
	}
	if strings.Contains(text, "action:") {
		t.Fatalf("approval text = %q, should not include action prefix", text)
	}
	if got := app.approvals.GetTitle(); got != "Pending approval for session 3" {
		t.Fatalf("title = %q, want current session title", got)
	}
	if app.rightColumn.GetItemCount() < 3 {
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
	if got := app.approvals.GetTitle(); got != "Pending approval" {
		t.Fatalf("title after clear = %q", got)
	}
}

func TestApp_RenderPendingApprovalsPermissionUsesSameCommands(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(noopController{}, proj)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypePermissionRequested,
		TaskID: uint64Ptr(4),
		Payload: event.MustMarshalPayload(event.PermissionRequestedPayload{
			ActionID: 11,
			Tool:     "apply_patch",
			Reason:   "write access denied by scope",
			Target:   "supervisor",
			Input:    map[string]any{"targets": []string{"foo.txt"}},
			RequestedScope: task.Scope{
				Paths:   []string{"foo.txt"},
				Perms:   task.ScopeRW,
				Network: task.NetworkDeny,
			},
		}),
	})

	app.refreshRight()
	text := app.approvals.GetText(true)
	if !strings.Contains(text, "permission apply_patch") {
		t.Fatalf("approval text = %q, want permission label", text)
	}
	if !strings.Contains(text, "/approve") || !strings.Contains(text, "/reject") {
		t.Fatalf("approval text = %q, want approve/reject commands", text)
	}
	if !strings.Contains(text, "workspace:") || !strings.Contains(text, "foo.txt") {
		t.Fatalf("approval text = %q, want workspace path", text)
	}
	if strings.Contains(text, "scope:") {
		t.Fatalf("approval text = %q, should not show scope summary", text)
	}
	if strings.Contains(text, "scope paths:") {
		t.Fatalf("approval text = %q, should not show scope paths", text)
	}
	if got := app.approvals.GetTitle(); got != "Pending approval for session 4" {
		t.Fatalf("title = %q, want permission session title", got)
	}
}

func TestProjection_CodeMoveApprovalSummaryUsesFromTo(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(12)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 21,
			Tool:     "code_move",
			Reason:   "needs approval",
			Input: map[string]any{
				"from": "pathA",
				"to":   "pathB",
			},
		}),
	})
	items := proj.SnapshotPendingApprovals()
	if len(items) != 1 {
		t.Fatalf("len(items)=%d want 1", len(items))
	}
	if items[0].Action != "from: pathA\n  to: pathB" {
		t.Fatalf("action summary = %q", items[0].Action)
	}
}

func TestApp_RenderPendingApprovalsCodeMoveOmitsActionPrefix(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(noopController{}, proj)
	proj.Apply(event.Event{
		Seq:    1,
		Type:   event.TypeUserApprovalRequested,
		TaskID: uint64Ptr(5),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 31,
			Tool:     "code_move",
			Reason:   "confirm move",
			Input: map[string]any{
				"from_path":        "./README.md",
				"to_path":          "./docs/README.md",
				"__workspace_root": "/repo",
			},
		}),
	})

	app.refreshRight()
	text := app.approvals.GetText(true)
	if !strings.Contains(text, "from: ./README.md") || !strings.Contains(text, "to: ./docs/README.md") {
		t.Fatalf("approval text = %q, want from/to lines", text)
	}
	if !strings.Contains(text, "workspace: /repo") {
		t.Fatalf("approval text = %q, want workspace line", text)
	}
	if !strings.Contains(text, "/approve [reason]") || !strings.Contains(text, "/reject [reason]") {
		t.Fatalf("approval text = %q, want approve/reject reason hints", text)
	}
	if strings.Contains(text, "action:") {
		t.Fatalf("approval text = %q, should not include action prefix", text)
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
