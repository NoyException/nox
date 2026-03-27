package tui

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/nox/internal/nox/action"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
	"github.com/rivo/tview"
)

type noopController struct{}

func (noopController) SyncProviders() error { return nil }

func (noopController) SaySession(_ context.Context, _ session.ID, _ string) error { return nil }
func (noopController) ContinueSession(_ context.Context, _ session.ID) error      { return nil }
func (noopController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (noopController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (noopController) StopSession(_ context.Context, _ session.ID, _ string) error      { return nil }
func (noopController) InterruptSession(_ context.Context, _ session.ID, _ string) error { return nil }
func (noopController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (noopController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (noopController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (noopController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (noopController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error { return nil }

type exitAwareController struct {
	noopController
	reasons []string
}

func (c *exitAwareController) PrepareForExit(_ context.Context, reason string) error {
	c.reasons = append(c.reasons, reason)
	return nil
}

type createSessionController struct {
	createdID session.ID
}

func (createSessionController) SyncProviders() error { return nil }

type sayController struct {
	sid     session.ID
	message string
}

type blockingSayController struct {
	noopController
	called  chan struct{}
	release chan struct{}
	sid     session.ID
	message string
}

type panicSayController struct {
	noopController
	called chan struct{}
}

func (s *sayController) SyncProviders() error         { return nil }
func (c *blockingSayController) SyncProviders() error { return nil }
func (c *panicSayController) SyncProviders() error    { return nil }

func (c createSessionController) SaySession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c createSessionController) ContinueSession(_ context.Context, _ session.ID) error {
	return nil
}
func (c createSessionController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return c.createdID, nil
}
func (c createSessionController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (c createSessionController) StopSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c createSessionController) InterruptSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c createSessionController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c createSessionController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c createSessionController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (c createSessionController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (c createSessionController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error {
	return nil
}

func (c *sayController) SaySession(_ context.Context, sid session.ID, message string) error {
	c.sid = sid
	c.message = message
	return nil
}
func (c *blockingSayController) SaySession(ctx context.Context, sid session.ID, message string) error {
	c.sid = sid
	c.message = message
	select {
	case <-c.called:
	default:
		close(c.called)
	}
	select {
	case <-c.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (c *panicSayController) SaySession(_ context.Context, _ session.ID, _ string) error {
	select {
	case <-c.called:
	default:
		close(c.called)
	}
	panic("boom from SaySession")
}
func (*sayController) ContinueSession(_ context.Context, _ session.ID) error { return nil }
func (*blockingSayController) ContinueSession(_ context.Context, _ session.ID) error {
	return nil
}
func (*panicSayController) ContinueSession(_ context.Context, _ session.ID) error { return nil }
func (*sayController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (*blockingSayController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (*panicSayController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (*sayController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (*blockingSayController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (*panicSayController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (*sayController) StopSession(_ context.Context, _ session.ID, _ string) error      { return nil }
func (*sayController) InterruptSession(_ context.Context, _ session.ID, _ string) error { return nil }
func (*blockingSayController) StopSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (*blockingSayController) InterruptSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (*panicSayController) StopSession(_ context.Context, _ session.ID, _ string) error { return nil }
func (*panicSayController) InterruptSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (*sayController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*blockingSayController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*panicSayController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*sayController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*blockingSayController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*panicSayController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*sayController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (*blockingSayController) CheckSession(_ context.Context, _ session.ID) error {
	return nil
}
func (*panicSayController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (*sayController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (*blockingSayController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (*panicSayController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (*sayController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error { return nil }
func (*blockingSayController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error {
	return nil
}
func (*panicSayController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error {
	return nil
}

type deleteController struct {
	sid       session.ID
	recursive bool
}

func (*deleteController) SyncProviders() error { return nil }
func (*deleteController) SaySession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (*deleteController) ContinueSession(_ context.Context, _ session.ID) error { return nil }
func (*deleteController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (*deleteController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (*deleteController) StopSession(_ context.Context, _ session.ID, _ string) error { return nil }
func (*deleteController) InterruptSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (*deleteController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*deleteController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*deleteController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (*deleteController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (c *deleteController) DeleteSession(_ context.Context, sid session.ID, allowChildren ...bool) error {
	c.sid = sid
	c.recursive = len(allowChildren) > 0 && allowChildren[0]
	return nil
}

type overviewDeleteController struct {
	overview *session.Overview
	sid      session.ID
}

func (c *overviewDeleteController) SyncProviders() error { return nil }
func (c *overviewDeleteController) SaySession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c *overviewDeleteController) ContinueSession(_ context.Context, _ session.ID) error { return nil }
func (c *overviewDeleteController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (c *overviewDeleteController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (c *overviewDeleteController) StopSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c *overviewDeleteController) InterruptSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c *overviewDeleteController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c *overviewDeleteController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c *overviewDeleteController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (c *overviewDeleteController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (c *overviewDeleteController) Overview() *session.Overview { return c.overview }
func (c *overviewDeleteController) DeleteSession(_ context.Context, sid session.ID, _ ...bool) error {
	c.sid = sid
	if c.overview != nil && c.overview.Graph != nil {
		_ = c.overview.Graph.DeleteSession(sid)
	}
	return nil
}

type checkController struct {
	sid session.ID
}

func (*checkController) SyncProviders() error { return nil }
func (*checkController) SaySession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (*checkController) ContinueSession(_ context.Context, _ session.ID) error { return nil }
func (*checkController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}
func (*checkController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (*checkController) StopSession(_ context.Context, _ session.ID, _ string) error      { return nil }
func (*checkController) InterruptSession(_ context.Context, _ session.ID, _ string) error { return nil }
func (*checkController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (*checkController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c *checkController) CheckSession(_ context.Context, sid session.ID) error {
	c.sid = sid
	return nil
}
func (*checkController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (*checkController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error { return nil }

func TestApp_RefreshLeftShowsSessionStatusInlineInMainText(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "root", Status: session.StatusAborted})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	cell := app.sessions.GetCell(1, 0)
	if cell == nil {
		t.Fatal("expected session cell")
	}
	main := cell.Text
	if main == "" {
		t.Fatal("expected session main text")
	}
	if !strings.Contains(main, "1 (aborted)") {
		t.Fatalf("main text = %q, want inline status", main)
	}
	if strings.Contains(main, "root") {
		t.Fatalf("main text = %q, should not include summary", main)
	}
}

func TestApp_HandleCommandExit_PreparesControllerBeforeStopping(t *testing.T) {
	ctrl := &exitAwareController{}
	app := NewApp(ctrl, NewProjection(10, 10))

	app.handleCommand("/exit")

	if len(ctrl.reasons) != 1 {
		t.Fatalf("prepare exit calls=%d want 1", len(ctrl.reasons))
	}
	if ctrl.reasons[0] != "user exited tui" {
		t.Fatalf("prepare exit reason=%q want %q", ctrl.reasons[0], "user exited tui")
	}
}

func TestApp_RefreshLeftShowsProjectedSummaryInSecondColumn(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(1)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "root", Status: session.StatusRunning})
	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, SessionID: &sid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting for parent"},
	})})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()

	cell := app.sessions.GetCell(1, 1)
	if cell == nil {
		t.Fatal("expected summary cell")
	}
	if got := cell.Text; got != "waiting for parent" {
		t.Fatalf("summary cell = %q", got)
	}
}

func TestApp_NewAppRendersNewSessionEntryAtTop(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	cell := app.sessions.GetCell(0, 0)
	if cell == nil {
		t.Fatal("expected new session cell")
	}
	if got := cell.Text; got != "+ new session" {
		t.Fatalf("top cell = %q", got)
	}
}

func TestApp_NewAppFocusesSessionsTable(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	if app.ui.GetFocus() != app.sessions {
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

func TestApp_ProviderChoicesFallbackToEditOnly(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	options, models := app.providerChoices()
	if len(options) == 0 {
		t.Fatal("expected fallback provider option")
	}
	if options[len(options)-1] != providerEditOption {
		t.Fatalf("last option=%q want %q", options[len(options)-1], providerEditOption)
	}
	if len(models) != len(options)-1 {
		t.Fatalf("len(models)=%d want %d", len(models), len(options)-1)
	}
}

func TestApp_HandleCommand_CheckDoesNotAppendSuccessLog(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "one"})
	proj.SelectSession(1)
	app := NewApp(noopController{}, proj)
	before := len(app.cmdlog.Snapshot())
	app.handleCommand("/check")

	entries := app.cmdlog.Snapshot()
	if len(entries) != before {
		t.Fatalf("CHECK should not append a success log; before=%d after=%d", before, len(entries))
	}
}

func TestApp_HandleCommand_CompressDoesNotAppendSuccessLog(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "one"})
	proj.SelectSession(1)
	app := NewApp(noopController{}, proj)
	before := len(app.cmdlog.Snapshot())
	app.handleCommand("/compress")

	entries := app.cmdlog.Snapshot()
	if len(entries) != before {
		t.Fatalf("COMPRESS should not append a success log; before=%d after=%d", before, len(entries))
	}
}

func TestApp_HandleCommand_DeleteRecursiveUsesSelectedSession(t *testing.T) {
	ctrl := &deleteController{}
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "root"})
	proj.SelectSession(7)
	app := NewApp(ctrl, proj)
	app.ui.SetFocus(app.input)

	app.handleCommand("/delete recursive")

	if ctrl.sid != 7 {
		t.Fatalf("delete sid=%d want 7", ctrl.sid)
	}
	if !ctrl.recursive {
		t.Fatal("expected recursive delete flag")
	}
	if got := len(app.sessionRows); got != 0 {
		t.Fatalf("session rows=%d want 0 after delete", got)
	}
	if got := proj.SelectedSession(); got != 0 {
		t.Fatalf("selected session=%d want 0 after delete", got)
	}
	if got := app.ui.GetFocus(); got != app.sessions {
		t.Fatalf("focus = %T want sessions", got)
	}
}

func TestApp_HandleCommand_DeleteRefreshesFromOverview(t *testing.T) {
	graph := session.NewGraph()
	_ = graph.Add(&session.Session{ID: 7, Summary: "first"})
	_ = graph.Add(&session.Session{ID: 8, Summary: "second"})
	ctrl := &overviewDeleteController{
		overview: &session.Overview{Graph: graph, AgentStatuses: map[session.ID]llmreply.Status{}},
	}
	proj := NewProjection(10, 10)
	proj.SeedOverview(ctrl.Overview())
	proj.SelectSession(7)
	app := NewApp(ctrl, proj)

	app.handleCommand("/delete")

	if ctrl.sid != 7 {
		t.Fatalf("delete sid=%d want 7", ctrl.sid)
	}
	if got := len(app.sessionRows); got != 1 {
		t.Fatalf("session rows=%d want 1", got)
	}
	if got := app.sessionRows[0]; got != 8 {
		t.Fatalf("remaining session=%d want 8", got)
	}
}

func TestApp_RefreshCmdLogView_FiltersEntriesBySelectedSession(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "one"})
	_ = proj.graph.Add(&session.Session{ID: 2, Summary: "two"})
	proj.SelectSession(1)
	app := NewApp(noopController{}, proj)
	app.proj.SelectSession(1)

	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, SID: 1, Text: "session one"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, SID: 2, Text: "session two"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogRuntime, SID: 0, Text: "global"})

	app.refreshCmdLogView()

	if len(app.cmdlogItems) != 1 {
		t.Fatalf("visible items=%d want 1; items=%#v", len(app.cmdlogItems), app.cmdlogItems)
	}
	if app.cmdlogItems[0].SID != 1 || app.cmdlogItems[0].Text != "session one" {
		t.Fatalf("visible item=%#v", app.cmdlogItems[0])
	}
}

func TestApp_RefreshLeft_PrevRowFallbackSynchronizesProjectionSelection(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "one"})
	_ = proj.graph.Add(&session.Session{ID: 2, Summary: "two"})
	app := NewApp(noopController{}, proj)

	app.refreshLeft()
	app.sessions.Select(2, 0)
	proj.SelectSession(0)

	app.refreshLeft()

	if got := proj.SelectedSession(); got != 2 {
		t.Fatalf("selected session=%d want 2", got)
	}
	row, _ := app.sessions.GetSelection()
	if row != 2 {
		t.Fatalf("selected row=%d want 2", row)
	}
}

func TestApp_HandleCommand_UsesManuallySelectedRestoredSession(t *testing.T) {
	ctrl := &checkController{}
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "restored"})
	_ = proj.graph.Add(&session.Session{ID: 8, Summary: "other"})
	app := NewApp(ctrl, proj)

	app.sessions.Select(1, 0)
	app.handleCommand("/check")

	if ctrl.sid != 7 {
		t.Fatalf("checked sid=%d want 7", ctrl.sid)
	}
}

type liveSessionCreateController struct {
	overview *session.Overview
	control  chan event.Event
	nextID   session.ID
}

func newLiveSessionCreateController() *liveSessionCreateController {
	return &liveSessionCreateController{
		overview: &session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.Status{}},
		control:  make(chan event.Event, 8),
		nextID:   1,
	}
}

func (c *liveSessionCreateController) SyncProviders() error { return nil }
func (c *liveSessionCreateController) SaySession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c *liveSessionCreateController) ContinueSession(_ context.Context, _ session.ID) error {
	return nil
}
func (c *liveSessionCreateController) PatchSession(_ context.Context, _ session.ID, _ session.Patch) error {
	return nil
}
func (c *liveSessionCreateController) StopSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c *liveSessionCreateController) InterruptSession(_ context.Context, _ session.ID, _ string) error {
	return nil
}
func (c *liveSessionCreateController) ApproveUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c *liveSessionCreateController) RejectUserTool(_ context.Context, _ session.ID, _ uint64, _ string) error {
	return nil
}
func (c *liveSessionCreateController) CheckSession(_ context.Context, _ session.ID) error { return nil }
func (c *liveSessionCreateController) CompressSession(_ context.Context, _ session.ID, _ int) error {
	return nil
}
func (c *liveSessionCreateController) DeleteSession(_ context.Context, _ session.ID, _ ...bool) error {
	return nil
}
func (c *liveSessionCreateController) Overview() *session.Overview { return c.overview }
func (c *liveSessionCreateController) SubscribeControlEvents(_ int) (<-chan event.Event, func()) {
	return c.control, func() {}
}
func (c *liveSessionCreateController) SubscribeSessionEvents(_ session.ID, _ int) (<-chan event.Event, func()) {
	ch := make(chan event.Event)
	close(ch)
	return ch, func() {}
}
func (c *liveSessionCreateController) SessionHistoricalEvents(_ session.ID) ([]event.Event, error) {
	return nil, nil
}
func (c *liveSessionCreateController) CreateSession(_ context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	sid := c.nextID
	c.nextID++
	sess := &session.Session{ID: sid, Summary: summary, Role: role, Status: session.StatusRunning}
	_ = c.overview.Graph.Add(sess)
	sid64 := uint64(sid)
	c.control <- event.Event{
		Seq:       event.Seq(sid),
		Type:      event.TypeSessionCreated,
		SessionID: &sid64,
		Payload: event.MustMarshalPayload(struct {
			Session session.Session `json:"session"`
		}{Session: *sess}),
	}
	return sid, nil
}

func TestApp_RunShowsNewSessionFromControlStream(t *testing.T) {
	ctrl := newLiveSessionCreateController()
	app := NewApp(ctrl, NewProjection(10, 10))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- app.Run(ctx, "")
	}()
	defer func() {
		cancel()
		app.ui.Stop()
		<-done
	}()

	sid, err := ctrl.CreateSession(ctx, "live session", session.RoleWorker, "", "")
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cell := app.sessions.GetCell(1, 0)
		if cell != nil && strings.Contains(cell.Text, strconv.FormatUint(uint64(sid), 10)) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("new session %v did not appear in sessions table", sid)
}

func TestApp_RunCreateSessionAndSelect_ShowsAllCreatedSessions(t *testing.T) {
	ctrl := newLiveSessionCreateController()
	app := NewApp(ctrl, NewProjection(10, 10))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- app.Run(ctx, "")
	}()
	defer func() {
		cancel()
		app.ui.Stop()
		<-done
	}()

	if err := app.createSessionAndSelect(context.Background(), session.RoleWorker, "", ""); err != nil {
		t.Fatalf("createSessionAndSelect first: %v", err)
	}
	if err := app.createSessionAndSelect(context.Background(), session.RoleWorker, "", ""); err != nil {
		t.Fatalf("createSessionAndSelect second: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(app.sessionRows) == 2 && app.sessionRows[0] == 1 && app.sessionRows[1] == 2 {
			cell1 := app.sessions.GetCell(1, 0)
			cell2 := app.sessions.GetCell(2, 0)
			if cell1 != nil && cell2 != nil && strings.Contains(cell1.Text, "1") && strings.Contains(cell2.Text, "2") {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("created sessions not fully rendered: rows=%v", app.sessionRows)
}

func TestApp_RunSyncsSessionsFromOverviewOnControlDeleteEvent(t *testing.T) {
	ctrl := newLiveSessionCreateController()
	_ = ctrl.overview.Graph.Add(&session.Session{ID: 1, Summary: "one"})
	_ = ctrl.overview.Graph.Add(&session.Session{ID: 2, Summary: "two"})
	app := NewApp(ctrl, NewProjection(10, 10))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- app.Run(ctx, "")
	}()
	defer func() {
		cancel()
		app.ui.Stop()
		<-done
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(app.sessionRows) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	_ = ctrl.overview.Graph.DeleteSession(1)
	sid := uint64(1)
	ctrl.control <- event.Event{
		Seq:       99,
		Type:      event.TypeSessionDeleted,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.SessionDeletedPayload{
			SessionID:         1,
			DeletedSessionIDs: []uint64{1},
		}),
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(app.sessionRows) == 1 && app.sessionRows[0] == 2 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("sessions not synced after control delete event: rows=%v", app.sessionRows)
}

func TestApp_RefreshCmdLogView_PreservesSelectionWithinWrappedEntry(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{
		Kind: CmdLogReply,
		Text: "alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu",
	})
	app.cmdlog.Append(CmdLogEntry{
		Kind: CmdLogReply,
		Text: "tail",
	})

	app.cmdlogRenderWidth = 24
	app.cmdlogView.SetRect(0, 0, 24, 8)
	app.cmdlogFollowTail = false
	app.refreshCmdLogView()

	if len(app.cmdlogRowToItem) < 3 {
		t.Fatalf("expected wrapped rows, got %d", len(app.cmdlogRowToItem))
	}

	app.cmdlogView.Select(2, 0)

	app.cmdlog.Append(CmdLogEntry{
		Kind: CmdLogReply,
		Text: "new tail entry",
	})
	app.refreshCmdLogView()

	row, _ := app.cmdlogView.GetSelection()
	if row != 2 {
		t.Fatalf("selection row=%d want 2", row)
	}
	if item := app.cmdlogEntryIndexForRow(row); item != 0 {
		t.Fatalf("selected item=%d want 0", item)
	}
}

func TestParseSessionIDFromMain_ExtractsNestedSessionID(t *testing.T) {
	if got := parseSessionIDFromMain("prefix 42 [yellow](working)[-] child"); got != 42 {
		t.Fatalf("got %d want 42", got)
	}
}

func TestProjection_SnapshotSessionsTreeLines_UsesTreeStyleBranches(t *testing.T) {
	proj := NewProjection(10, 10)
	roosid := session.ID(1)
	_ = proj.graph.Add(&session.Session{ID: roosid, Summary: "root", Status: session.StatusRunning, Children: []session.ID{2, 3}})
	_ = proj.graph.Add(&session.Session{ID: 2, Parent: &roosid, Summary: "child-a", Status: session.StatusPending})
	_ = proj.graph.Add(&session.Session{ID: 3, Parent: &roosid, Summary: "child-b", Status: session.StatusPending, Children: []session.ID{4}})
	childBID := session.ID(3)
	_ = proj.graph.Add(&session.Session{ID: 4, Parent: &childBID, Summary: "grandchild", Status: session.StatusFinished})

	lines := proj.SnapshotSessionsTreeLines()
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
	app.ui.SetFocus(app.sessions)
	app.focusNextPane()
	if app.ui.GetFocus() != app.input {
		t.Fatal("expected input focus after sessions")
	}
	app.focusNextPane()
	if app.ui.GetFocus() != app.sessions {
		t.Fatal("expected sessions focus after input")
	}
}

func TestApp_SessionsEnterFocusesInput(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "one"})
	app := NewApp(noopController{}, proj)

	app.sessions.Select(1, 0)
	captured := app.sessions.GetInputCapture()
	if captured == nil {
		t.Fatal("missing sessions input capture")
	}
	if next := captured(tcell.NewEventKey(tcell.KeyEnter, 0, 0)); next != nil {
		t.Fatalf("expected Enter to be consumed, got %#v", next)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
	if got := app.currentSelectedSession(); got != 1 {
		t.Fatalf("selected session=%d want 1", got)
	}
}

func TestApp_CreateSessionDialogSelectsCreatedSession(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 42, Role: session.RoleWorker, Summary: "created", Status: session.StatusPending})
	app := NewApp(createSessionController{createdID: 42}, proj)
	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, SID: 1, Text: "session one"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, SID: 42, Text: "session forty-two"})

	if err := app.createSessionAndSelect(context.Background(), session.RoleWorker, "", ""); err != nil {
		t.Fatalf("createSessionAndSelect() error = %v", err)
	}

	if got := proj.SelectedSession(); got != 42 {
		t.Fatalf("selected session=%d want 42", got)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
	row, _ := app.sessions.GetSelection()
	if row != 1 {
		t.Fatalf("selected row=%d want 1", row)
	}
	if len(app.cmdlogItems) != 1 || app.cmdlogItems[0].SID != 42 {
		t.Fatalf("visible cmdlog items=%#v want only session 42", app.cmdlogItems)
	}
}

func TestApp_CreateSessionDialogSelectsCreatedSessionAfterSessionAppears(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(createSessionController{createdID: 42}, proj)
	app.cmdlog = NewCmdLog(20)
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, SID: 1, Text: "session one"})
	app.cmdlog.Append(CmdLogEntry{Kind: CmdLogReply, SID: 42, Text: "session forty-two"})

	if err := app.createSessionAndSelect(context.Background(), session.RoleWorker, "", ""); err != nil {
		t.Fatalf("createSessionAndSelect() error = %v", err)
	}
	if got := proj.SelectedSession(); got != 42 {
		t.Fatalf("selected session=%d want 42", got)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
	row, _ := app.sessions.GetSelection()
	if row != 1 {
		t.Fatalf("selected row before session appears=%d want 1", row)
	}

	_ = proj.graph.Add(&session.Session{ID: 42, Role: session.RoleWorker, Summary: "created", Status: session.StatusPending})
	app.refreshLeft()

	row, _ = app.sessions.GetSelection()
	if row != 1 {
		t.Fatalf("selected row after session appears=%d want 1", row)
	}
	if got := app.pendingSelectedSession; got != 0 {
		t.Fatalf("pendingSelectedSession=%d want 0", got)
	}
	if len(app.cmdlogItems) != 1 || app.cmdlogItems[0].SID != 42 {
		t.Fatalf("visible cmdlog items after session appears=%#v want only session 42", app.cmdlogItems)
	}
}

func TestApp_CreateSessionAndSelect_ShowsCreatedSessionImmediatelyOnEmptyProjection(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(createSessionController{createdID: 42}, proj)

	if err := app.createSessionAndSelect(context.Background(), session.RoleWorker, "", ""); err != nil {
		t.Fatalf("createSessionAndSelect() error = %v", err)
	}

	if got := len(app.sessionRows); got != 1 {
		t.Fatalf("session rows=%d want 1", got)
	}
	if got := app.sessionRows[0]; got != 42 {
		t.Fatalf("sessionRows[0]=%d want 42", got)
	}
	cell := app.sessions.GetCell(1, 0)
	if cell == nil {
		t.Fatal("expected created session cell")
	}
	if !strings.Contains(cell.Text, "42") {
		t.Fatalf("cell text=%q want session id 42", cell.Text)
	}
}

func TestApp_ProviderChoicesIncludeEditOptionLast(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	options, _ := app.providerChoices()
	if len(options) == 0 {
		t.Fatal("expected provider options")
	}
	if got := options[len(options)-1]; got != providerEditOption {
		t.Fatalf("last option=%q want %q", got, providerEditOption)
	}
}

func TestApp_OpenCreateSessionDialogIncludesProviderDropDown(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))

	app.openCreateSessionDialog()

	page, _ := app.pages.GetFrontPage()
	if page != "create-session" {
		t.Fatalf("front page=%q want create-session", page)
	}
}

func TestProviderDropDownState_HidesEditFromCollapsedSelection(t *testing.T) {
	state := newProviderDropDownState([]string{"demo", providerEditOption}, "")
	if got := state.selected; got != "demo" {
		t.Fatalf("selected=%q want demo", got)
	}
	if got := state.selectedIndex(); got != 0 {
		t.Fatalf("selectedIndex=%d want 0", got)
	}
	if !state.hasValidSelection("demo") {
		t.Fatal("expected demo to be valid")
	}
	if state.hasValidSelection(providerEditOption) {
		t.Fatal("expected [edit] to be invalid")
	}
}

func TestProviderDropDownState_UsesEmptyPlaceholderWithoutRealOptions(t *testing.T) {
	state := newProviderDropDownState([]string{providerEditOption}, "")
	if state.hasRealOptions() {
		t.Fatal("expected no real options")
	}
	if got := len(state.display); got != 1 {
		t.Fatalf("display len=%d want 1", got)
	}
	if got := state.display[0]; got != providerEditOption {
		t.Fatalf("display[0]=%q want [edit]", got)
	}
	if got := state.selectedIndex(); got != -1 {
		t.Fatalf("selectedIndex=%d want -1", got)
	}
	if state.hasValidSelection("") {
		t.Fatal("expected empty selection to be invalid")
	}
	if state.hasValidSelection(providerEditOption) {
		t.Fatal("expected [edit] to be invalid without real options")
	}
}

func TestProviderDropDownState_SelectedOrDefaultNeverReturnsEdit(t *testing.T) {
	state := newProviderDropDownState([]string{"demo", providerEditOption}, "")
	state.selected = providerEditOption
	if got := state.selectedOrDefault(); got != "demo" {
		t.Fatalf("selectedOrDefault=%q want demo", got)
	}
}

func TestProviderDropDownState_SelectedOrDefaultEmptyWithoutRealOptions(t *testing.T) {
	state := newProviderDropDownState([]string{providerEditOption}, "")
	state.selected = providerEditOption
	if got := state.selectedOrDefault(); got != "" {
		t.Fatalf("selectedOrDefault=%q want empty", got)
	}
}

func TestProviderDropDownState_OptionAt(t *testing.T) {
	state := newProviderDropDownState([]string{"demo", providerEditOption}, "")
	if got := state.optionAt(0); got != "demo" {
		t.Fatalf("optionAt(0)=%q want demo", got)
	}
	if got := state.optionAt(1); got != providerEditOption {
		t.Fatalf("optionAt(1)=%q want %q", got, providerEditOption)
	}
	if got := state.optionAt(2); got != "" {
		t.Fatalf("optionAt(2)=%q want empty", got)
	}
}

func TestProviderManagerTextFieldsLetDoneFuncHandleEnterAndTab(t *testing.T) {
	app := NewApp(noopController{}, NewProjection(10, 10))
	app.openProviderManagerDialog(nil)
	defer app.pages.RemovePage("provider-manager")

	page, primitive := app.pages.GetFrontPage()
	if page != "provider-manager" {
		t.Fatalf("front page=%q want provider-manager", page)
	}
	var findForm func(tview.Primitive) *tview.Form
	findForm = func(p tview.Primitive) *tview.Form {
		if p == nil {
			return nil
		}
		if form, ok := p.(*tview.Form); ok {
			return form
		}
		if flex, ok := p.(*tview.Flex); ok {
			for i := 0; i < flex.GetItemCount(); i++ {
				if found := findForm(flex.GetItem(i)); found != nil {
					return found
				}
			}
		}
		return nil
	}
	form := findForm(primitive)
	if form == nil {
		t.Fatalf("could not find form inside primitive type=%T", primitive)
	}

	nameField, ok := form.GetFormItem(0).(*tview.InputField)
	if !ok {
		t.Fatalf("item 0 type=%T want *tview.InputField", form.GetFormItem(0))
	}
	capture := nameField.GetInputCapture()
	if capture == nil {
		t.Fatal("expected name field input capture")
	}
	enter := tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone)
	form.SetFocus(0)
	if got := capture(enter); got != nil {
		t.Fatalf("enter capture=%#v want handled nil", got)
	}
	index, _ := form.GetFocusedItemIndex()
	if index != 1 {
		t.Fatalf("focus after enter=%d want 1", index)
	}
	tab := tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone)
	form.SetFocus(0)
	if got := capture(tab); got != nil {
		t.Fatalf("tab capture=%#v want handled nil", got)
	}
	index, _ = form.GetFocusedItemIndex()
	if index != 1 {
		t.Fatalf("focus after tab=%d want 1", index)
	}
}

func TestProviderTypeOptionIndex(t *testing.T) {
	if got := providerTypeOptionIndex("OpenAI"); got != 0 {
		t.Fatalf("OpenAI index=%d want 0", got)
	}
	if got := providerTypeOptionIndex("deepseek"); got != 1 {
		t.Fatalf("deepseek index=%d want 1", got)
	}
	if got := providerTypeOptionIndex("human"); got != 2 {
		t.Fatalf("human index=%d want 2", got)
	}
	if got := providerTypeOptionIndex("other"); got != -1 {
		t.Fatalf("other index=%d want -1", got)
	}
}

func TestValidateProviderForm_FieldErrors(t *testing.T) {
	errors := validateProviderForm(noxconfig.ProviderConfig{})
	if errors["name"] == "" {
		t.Fatal("expected name field error")
	}
	if errors["type"] == "" {
		t.Fatal("expected type field error")
	}
	if errors["model"] != "" {
		t.Fatalf("unexpected model field error without type: %#v", errors)
	}
	if errors["base_url"] != "" {
		t.Fatalf("unexpected base_url field error without type: %#v", errors)
	}
	if errors["api_key"] != "" {
		t.Fatalf("unexpected api_key field error without type: %#v", errors)
	}
}

func TestValidateProviderForm_OpenAIRequiresAPIKey(t *testing.T) {
	errors := validateProviderForm(noxconfig.ProviderConfig{
		Name:  "demo",
		Type:  "OpenAI",
		Model: "gpt-4o-mini",
	})
	if errors["api_key"] == "" {
		t.Fatal("expected api_key field error")
	}
	if errors["base_url"] == "" {
		t.Fatal("expected base_url field error")
	}
}

func TestValidateProviderForm_HumanDoesNotRequireAPIKey(t *testing.T) {
	errors := validateProviderForm(noxconfig.ProviderConfig{
		Name: "demo",
		Type: "Human",
	})
	if len(errors) != 0 {
		t.Fatalf("unexpected errors: %#v", errors)
	}
}

func TestNormalizeProviderForm_HumanDefaultsModel(t *testing.T) {
	item := normalizeProviderForm(noxconfig.ProviderConfig{
		Name: "demo",
		Type: "Human",
	})
	if item.Model != "human" {
		t.Fatalf("model=%q want human", item.Model)
	}
}

func TestValidateProviderForm_TypeErrorIsReported(t *testing.T) {
	errors := validateProviderForm(noxconfig.ProviderConfig{
		Name: "demo",
	})
	if errors["type"] == "" {
		t.Fatal("expected type field error")
	}
}

func TestProviderConfigValidate_HumanDoesNotRequireModel(t *testing.T) {
	err := (noxconfig.ProviderConfig{
		Name: "test",
		Type: "Human",
	}).Validate()
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestProviderManagerNextFormIndex(t *testing.T) {
	cases := map[int]int{
		0: 1,
		1: 2,
		2: 3,
		3: 4,
		4: 5,
		5: 6,
		6: 7,
		7: 8,
		8: 0,
	}
	for current, want := range cases {
		if got := providerManagerNextFormIndex(current); got != want {
			t.Fatalf("next(%d)=%d want %d", current, got, want)
		}
	}
}

func TestProviderManagerPrevFormIndex(t *testing.T) {
	cases := map[int]int{
		0: 8,
		1: 0,
		2: 1,
		3: 2,
		4: 3,
		5: 4,
		6: 5,
		7: 6,
		8: 7,
	}
	for current, want := range cases {
		if got := providerManagerPrevFormIndex(current); got != want {
			t.Fatalf("prev(%d)=%d want %d", current, got, want)
		}
	}
}

func TestMarshalProvidersTOML_PreservesInputOrder(t *testing.T) {
	content, err := noxconfig.MarshalProvidersTOML([]noxconfig.ProviderConfig{
		{Name: "z-last", Type: "Human", Model: "human"},
		{Name: "a-first", Type: "Human", Model: "human"},
	})
	if err != nil {
		t.Fatalf("MarshalProvidersTOML: %v", err)
	}
	first := strings.Index(content, "name = \"z-last\"")
	second := strings.Index(content, "name = \"a-first\"")
	if first == -1 || second == -1 {
		t.Fatalf("content missing names: %q", content)
	}
	if first > second {
		t.Fatalf("providers order changed: %q", content)
	}
}

func TestApp_SubmitInputSendsMultilineMessage(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	ctrl := &sayController{}
	app := NewApp(ctrl, proj)

	app.input.SetText("hello\nworld", true)
	app.refreshInputHeight()
	app.submitInput()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if ctrl.sid == 7 && ctrl.message == "hello\nworld" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ctrl.sid != 7 {
		t.Fatalf("sent sid=%d want 7", ctrl.sid)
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

func TestApp_SubmitInput_DoesNotBlockOnControllerCall(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	ctrl := &blockingSayController{
		called:  make(chan struct{}),
		release: make(chan struct{}),
	}
	app := NewApp(ctrl, proj)
	app.input.SetText("hello", true)

	start := time.Now()
	app.submitInput()
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("submitInput blocked for %v", elapsed)
	}

	select {
	case <-ctrl.called:
	case <-time.After(time.Second):
		t.Fatal("SaySession was not called")
	}

	if got := app.input.GetText(); got != "" {
		t.Fatalf("input text=%q want empty", got)
	}

	close(ctrl.release)
}

func TestApp_SubmitInput_PanicWritesCrashLog(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	ctrl := &panicSayController{called: make(chan struct{})}
	app := NewApp(ctrl, proj)
	app.crash = newCrashLogger(logPath)
	app.input.SetText("panic", true)

	app.submitInput()

	select {
	case <-ctrl.called:
	case <-time.After(time.Second):
		t.Fatal("SaySession panic path was not reached")
	}

	diagDir := filepath.Join(dir, ".nox", "diagnostics", "tui")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir(diagDir)
		if err == nil && len(entries) > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected crash log in %s", diagDir)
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

func TestProjection_SnapshotSessionsTreeLines_OverridesRunningWithAgentState(t *testing.T) {
	proj := NewProjection(10, 10)
	roosid := uint64(1)
	childID := uint64(2)
	_ = proj.graph.Add(&session.Session{ID: session.ID(roosid), Role: session.RoleWorker, Summary: "root", Status: session.StatusRunning, Children: []session.ID{session.ID(childID)}})
	_ = proj.graph.Add(&session.Session{ID: session.ID(childID), Parent: uint64SessionIDPtr(roosid), Summary: "child", Status: session.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, SessionID: &roosid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting"}})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeStatusUpdated, SessionID: &childID, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateRequestDecision, Target: "needs approval"}})})

	lines := proj.SnapshotSessionsTreeLines()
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

func TestProjection_SnapshotSessionsTreeLines_WorkingAgentStateDisplaysWorking(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(1)
	_ = proj.graph.Add(&session.Session{ID: 1, Role: session.RoleWorker, Summary: "root", Status: session.StatusRunning})
	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, SessionID: &sid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{Status: llmreply.Status{State: llmreply.StateWorking, Target: "actively progressing"}})})

	lines := proj.SnapshotSessionsTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [yellow](working)[-] [gray]worker[-]" {
		t.Fatalf("line=%q want working display", lines[0])
	}
}

func TestProjection_NonStatusActionsDoNotClearAgentStatus(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(1)
	_ = proj.graph.Add(&session.Session{ID: 1, Role: session.RoleWorker, Summary: "root", Status: session.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, SessionID: &sid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateWorking, Target: "actively progressing"},
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeActionStart, SessionID: &sid, Payload: event.MustMarshalPayload(event.ActionStartPayload{
		Kind: string(action.KindFilesystem),
		Name: "filesystem",
	})})
	proj.Apply(event.Event{Seq: 3, Type: event.TypeActionProgress, SessionID: &sid, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
		Kind:      string(action.KindFilesystem),
		Name:      "filesystem",
		Status:    "completed",
		Summary:   "listed files",
		RenderKey: "dir:.",
	})})

	lines := proj.SnapshotSessionsTreeLines()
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
	sid := uint64(1)
	aid := uint64(11)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "root", Status: session.StatusRunning})

	proj.Apply(event.Event{Seq: 1, Type: event.TypeStatusUpdated, SessionID: &sid, AgentID: &aid, Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
		Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting"},
	})})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeAgentExit, SessionID: &sid, AgentID: &aid, Payload: event.MustMarshalPayload(event.AgentExitPayload{
		Reason: "finished turn",
	})})

	lines := proj.SnapshotSessionsTreeLines()
	if len(lines) != 1 {
		t.Fatalf("len(lines)=%d want 1; lines=%v", len(lines), lines)
	}
	if lines[0] != "1 [white](running)[-] [gray]worker[-]" {
		t.Fatalf("line=%q want running after agent exit clears projected status", lines[0])
	}
}

func TestProjection_PendingApprovalsAddedAndClearedByApprovalEvents(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	proj.Apply(event.Event{
		Seq:       1,
		Type:      event.TypeUserApprovalRequested,
		SessionID: &sid,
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
	if items[0].SessionID != 7 || items[0].ActionID != 7 || items[0].Tool != "terminal" {
		t.Fatalf("unexpected pending approval: %+v", items[0])
	}
	if items[0].Action != `execute in pid=1001: "dir"` {
		t.Fatalf("action summary = %q", items[0].Action)
	}

	proj.Apply(event.Event{
		Seq:       2,
		Type:      event.TypeUserApprovalGranted,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{
			ActionID: 7,
			Tool:     "terminal",
		}),
	})
	if got := proj.SnapshotPendingApprovals(); len(got) != 0 {
		t.Fatalf("expected approvals to clear after grant, got %+v", got)
	}

	proj.Apply(event.Event{
		Seq:       3,
		Type:      event.TypeUserApprovalRequested,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 8,
			Tool:     "terminal",
			Reason:   "dangerous command again",
		}),
	})
	proj.Apply(event.Event{
		Seq:       4,
		Type:      event.TypeUserApprovalRejected,
		SessionID: &sid,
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
		Seq:       1,
		Type:      event.TypeUserApprovalRequested,
		SessionID: uint64Ptr(8),
		Payload: event.MustMarshalPayload(event.UserApprovalRequestedPayload{
			ActionID: 10,
			Tool:     "terminal",
			Reason:   "first",
		}),
	})
	proj.Apply(event.Event{
		Seq:       2,
		Type:      event.TypeUserApprovalRequested,
		SessionID: uint64Ptr(9),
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
	sid := uint64(7)
	proj.Apply(event.Event{
		Seq:       1,
		Type:      event.TypePermissionRequested,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.PermissionRequestedPayload{
			ActionID: 9,
			Tool:     "apply_patch",
			Reason:   "write access denied by scope",
			Target:   "supervisor",
			Input:    map[string]any{"targets": []string{"foo.txt", "bar.txt"}},
			RequestedScope: session.Scope{
				Paths:   []string{"foo.txt", "bar.txt"},
				Perms:   session.ScopeRW,
				Network: session.NetworkDeny,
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
		Seq:       2,
		Type:      event.TypePermissionGranted,
		SessionID: &sid,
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
		Seq:       1,
		Type:      event.TypeUserApprovalRequested,
		SessionID: uint64Ptr(3),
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
		Seq:       2,
		Type:      event.TypeUserApprovalRejected,
		SessionID: uint64Ptr(3),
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
		Seq:       1,
		Type:      event.TypePermissionRequested,
		SessionID: uint64Ptr(4),
		Payload: event.MustMarshalPayload(event.PermissionRequestedPayload{
			ActionID: 11,
			Tool:     "apply_patch",
			Reason:   "write access denied by scope",
			Target:   "supervisor",
			Input:    map[string]any{"targets": []string{"foo.txt"}},
			RequestedScope: session.Scope{
				Paths:   []string{"foo.txt"},
				Perms:   session.ScopeRW,
				Network: session.NetworkDeny,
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
	sid := uint64(12)
	proj.Apply(event.Event{
		Seq:       1,
		Type:      event.TypeUserApprovalRequested,
		SessionID: &sid,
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
		Seq:       1,
		Type:      event.TypeUserApprovalRequested,
		SessionID: uint64Ptr(5),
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
		Seq:       1,
		Type:      event.TypeUserApprovalRequested,
		SessionID: uint64Ptr(9),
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
		Seq:       2,
		Type:      event.TypeUserApprovalGranted,
		SessionID: uint64Ptr(9),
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
func uint64SessionIDPtr(id uint64) *session.ID {
	sid := session.ID(id)
	return &sid
}
