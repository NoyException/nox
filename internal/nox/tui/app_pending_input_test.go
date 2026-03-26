package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
	"github.com/rivo/tview"
)

func TestApp_InputVisualLineCount_GrowsForWrappedContent(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 12, 1)
	app.input.SetText("12345678901", true)

	if got := app.inputVisualLineCount(); got != 2 {
		t.Fatalf("inputVisualLineCount=%d want=2", got)
	}
	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != 2 {
		t.Fatalf("currentInputHeight=%d want=2", got)
	}

	app.input.SetText(strings.Repeat("1234567890", 4), true)
	if got := app.inputVisualLineCount(); got != 5 {
		t.Fatalf("inputVisualLineCount=%d want=5", got)
	}
	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != 5 {
		t.Fatalf("currentInputHeight=%d want=5", got)
	}
}

func TestApp_InputVisualLineCount_GrowsWhenLineExactlyFillsWidth(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 12, 1)
	app.input.SetText("1234567890", true)

	if got := app.inputVisualLineCount(); got != 2 {
		t.Fatalf("inputVisualLineCount=%d want=2", got)
	}
	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != 2 {
		t.Fatalf("currentInputHeight=%d want=2", got)
	}
}

func TestApp_InputVisualLineCount_FollowsTextAreaLayoutForWideCharacters(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 12, 1)

	app.input.SetText("你好你好你好", true)
	if got := app.inputVisualLineCount(); got != 2 {
		t.Fatalf("inputVisualLineCount=%d want=2", got)
	}
	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != 2 {
		t.Fatalf("currentInputHeight=%d want=2", got)
	}

	app.input.SetText("a\u0301a\u0301a\u0301a\u0301a\u0301a\u0301", true)
	if got := app.inputVisualLineCount(); got < 1 {
		t.Fatalf("inputVisualLineCount=%d want >=1", got)
	}
	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != app.inputVisualLineCount() {
		t.Fatalf("currentInputHeight=%d want=%d", got, app.inputVisualLineCount())
	}
}

func TestApp_InputVisualLineCount_DoesNotShrinkWhenCursorMovesUp(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 12, 1)
	app.input.SetText("12345678901\n12345678901", true)

	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != 4 {
		t.Fatalf("currentInputHeight=%d want=4", got)
	}

	app.input.Select(0, 0)
	app.refreshInputHeight()
	if got := currentInputHeight(app.input); got != 4 {
		t.Fatalf("currentInputHeight after moving cursor=%d want=4", got)
	}
}

func TestApp_InputCapture_ShiftAltEnterInsertNewline(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))

	cases := []struct {
		name string
		key  tcell.Key
		r    rune
		mod  tcell.ModMask
	}{
		{name: "shift-enter", key: tcell.KeyEnter, mod: tcell.ModShift},
		{name: "alt-enter", key: tcell.KeyEnter, mod: tcell.ModAlt},
		{name: "alt-ctrl-m-rune", key: tcell.KeyRune, r: 'm', mod: tcell.ModAlt | tcell.ModCtrl},
		{name: "alt-ctrl-j-rune", key: tcell.KeyRune, r: 'j', mod: tcell.ModAlt | tcell.ModCtrl},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captured := app.input.GetInputCapture()
			if captured == nil {
				t.Fatal("missing input capture")
			}
			event := tcell.NewEventKey(tc.key, tc.r, tc.mod)
			if next := captured(event); next != nil {
				handler := app.input.InputHandler()
				if handler == nil {
					t.Fatal("missing input handler")
				}
				handler(next, func(p tview.Primitive) {})
			}
			if got := app.input.GetText(); got != "\n" {
				t.Fatalf("text=%q want newline", got)
			}
			if got := currentInputHeight(app.input); got != 2 {
				t.Fatalf("currentInputHeight=%d want=2", got)
			}
			app.input.SetText("", true)
		})
	}
}

func TestApp_InsertInputNewline_InsertsAtCursorPosition(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetText("hello world", true)
	app.input.Select(5, 5)

	app.insertInputNewline()

	if got := app.input.GetText(); got != "hello\n world" {
		t.Fatalf("text=%q want %q", got, "hello\n world")
	}
}

func TestApp_HandleInputPaste_SmallPasteKeepsVisibleText(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))

	app.handleInputPaste("hello\nworld")

	if got := app.input.GetText(); got != "hello\nworld" {
		t.Fatalf("visible text=%q want pasted text", got)
	}
	if got := app.inputSubmitText(); got != "hello\nworld" {
		t.Fatalf("submit text=%q want pasted text", got)
	}
	if got := app.inputBuf.HasPlaceholder(); got {
		t.Fatal("small paste should not create placeholder")
	}
}

func TestApp_HandleInputPaste_LargePasteUsesPlaceholder(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	large := strings.Repeat("x", largePasteThreshold+1)

	app.handleInputPaste(large)

	if got := app.input.GetText(); got != "[Pasted 501 chars]" {
		t.Fatalf("visible text=%q", got)
	}
	if got := app.inputSubmitText(); got != large {
		t.Fatalf("submit text mismatch")
	}
}

func TestApp_HandleInputPaste_InsertsAtCursorPosition(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.setInputPlainText("ab", true)
	app.input.Select(1, 1)

	app.handleInputPaste("Z")

	if got := app.input.GetText(); got != "aZb" {
		t.Fatalf("visible text=%q want aZb", got)
	}
}

func TestApp_HandleInputPaste_InsertsAtCursorPositionForWideCharacters(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.setInputPlainText("你好", true)
	app.input.Select(1, 1)

	app.handleInputPaste("Z")

	if got := app.input.GetText(); got != "你Z好" {
		t.Fatalf("visible text=%q want 你Z好", got)
	}
	if got := app.inputSubmitText(); got != "你Z好" {
		t.Fatalf("submit text=%q want 你Z好", got)
	}
}

func TestApp_HandleInputDeleteBackward_RemovesWholePlaceholderAtCursor(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	large := strings.Repeat("x", largePasteThreshold+1)
	app.handleInputPaste(large)
	app.setInputPlainText("A"+app.input.GetText(), true)
	app.inputBuf.Clear()
	app.inputBuf.InsertText("A")
	app.inputBuf.InsertPaste(large)
	app.setInputVisibleText(app.inputBuf.VisibleText(), false)
	app.input.Select(app.inputBuf.Len(), app.inputBuf.Len())

	if !app.handleInputDeleteBackward() {
		t.Fatal("expected delete backward to delete placeholder")
	}
	if got := app.input.GetText(); got != "A" {
		t.Fatalf("visible text=%q want A", got)
	}
}

func TestApp_HandleInputRune_KeepsPlaceholderSubmitText(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	large := strings.Repeat("x", largePasteThreshold+1)
	app.handleInputPaste(large)
	app.input.Select(0, 0)

	if !app.handleInputRune('A') {
		t.Fatal("expected rune insertion to be handled")
	}
	if got := app.input.GetText(); got != "A[Pasted 501 chars]" {
		t.Fatalf("visible text=%q", got)
	}
	if got := app.inputSubmitText(); got != "A"+large {
		t.Fatalf("submit text mismatch")
	}
}

func TestApp_HandleInputMoveRight_JumpsAcrossPlaceholder(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	large := strings.Repeat("x", largePasteThreshold+1)
	app.handleInputPaste(large)
	app.input.Select(0, 0)

	if !app.handleInputMoveRight() {
		t.Fatal("expected move right to be handled")
	}

	_, start, end := app.input.GetSelection()
	if start != end {
		t.Fatalf("selection = %d,%d want collapsed", start, end)
	}
	if start != len([]rune("[Pasted 501 chars]")) {
		t.Fatalf("cursor=%d want placeholder end", start)
	}
}

func TestApp_HandleInputMoveLeft_JumpsAcrossPlaceholder(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	large := strings.Repeat("x", largePasteThreshold+1)
	app.handleInputPaste(large)
	app.input.Select(len([]rune("[Pasted 501 chars]")), len([]rune("[Pasted 501 chars]")))

	if !app.handleInputMoveLeft() {
		t.Fatal("expected move left to be handled")
	}

	_, start, end := app.input.GetSelection()
	if start != end {
		t.Fatalf("selection = %d,%d want collapsed", start, end)
	}
	if start != 0 {
		t.Fatalf("cursor=%d want placeholder start", start)
	}
}

type saySubscribeController struct {
	stubController
	lastSubscribed session.ID
}

func (c *saySubscribeController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 42, nil
}

func (c *saySubscribeController) SubscribeSessionEvents(sid session.ID, _ int) (<-chan event.Event, func()) {
	c.lastSubscribed = sid
	ch := make(chan event.Event)
	return ch, func() { close(ch) }
}

func TestApp_CreateSessionAndSelect_BindsSelectedSessionLiveStream(t *testing.T) {
	ctrl := &saySubscribeController{}
	proj := NewProjection(10, 10)
	app := NewApp(ctrl, proj)

	if err := app.createSessionAndSelect(context.Background(), session.RoleWorker, "", ""); err != nil {
		t.Fatal(err)
	}

	if ctrl.lastSubscribed == 0 {
		t.Fatal("expected createSessionAndSelect to bind selected session live stream")
	}
}

type historicalSessionController struct {
	stubController
	history map[session.ID][]event.Event
	errs    map[session.ID]error
}

func (c *historicalSessionController) SessionHistoricalEvents(sid session.ID) ([]event.Event, error) {
	if err := c.errs[sid]; err != nil {
		return nil, err
	}
	return append([]event.Event(nil), c.history[sid]...), nil
}

func TestApp_HandleCommand_BlocksSessionWithInvalidPersistedData(t *testing.T) {
	ctrl := &historicalSessionController{
		errs: map[session.ID]error{
			7: errors.New("invalid event json"),
		},
	}
	proj := NewProjection(20, 20)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "broken", Status: session.StatusRunning})
	proj.SelectSession(7)
	app := NewApp(ctrl, proj)

	app.bindSelectedSessionLiveStream()

	if issue := app.proj.SessionDataIssue(7); !strings.Contains(issue, "session data is invalid") {
		t.Fatalf("SessionDataIssue() = %q", issue)
	}

	app.handleCommand("hello blocked")

	if ctrl.sayCalls != 0 {
		t.Fatalf("unexpected sayCalls=%d", ctrl.sayCalls)
	}
	entries := app.cmdlog.Snapshot()
	if len(entries) == 0 {
		t.Fatal("expected cmdlog entries")
	}
	last := entries[len(entries)-1]
	if !strings.Contains(last.Text, "session data is invalid") {
		t.Fatalf("last log entry = %#v", last)
	}
}

func TestApp_LoadSelectedSessionHistory_RestoresPendingSayFromHistoricalEvents(t *testing.T) {
	ctrl := &historicalSessionController{
		history: map[session.ID][]event.Event{},
	}
	proj := NewProjection(20, 20)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "restored", Status: session.StatusRunning})
	proj.SelectSession(7)
	sid := uint64(7)
	ctrl.history[7] = []event.Event{
		{
			Seq:       1,
			ID:        "1",
			TS:        time.Unix(1, 0),
			Type:      event.TypeStatusUpdated,
			SessionID: &sid,
			Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
				Status: llmreply.Status{State: llmreply.StateWorking, Target: "still processing"},
			}),
		},
		{
			Seq:       2,
			ID:        "2",
			TS:        time.Unix(2, 0),
			Type:      event.TypeSayRequested,
			SessionID: &sid,
			Payload: event.MustMarshalPayload(event.SayRequestedPayload{
				Message: "restored pending message",
			}),
		},
	}
	app := NewApp(ctrl, proj)

	app.bindSelectedSessionLiveStream()

	if got := len(app.pendingInputs); got != 1 {
		t.Fatalf("pendingInputs=%#v want 1 item", app.pendingInputs)
	}
	if got := strings.TrimSpace(app.pendingInputs[0].Text); got != "restored pending message" {
		t.Fatalf("pendingInputs[0].Text=%q want restored pending message", got)
	}
	app.refreshCmdLogView()
	foundRendered := false
	for _, idx := range app.cmdlogRowToItem {
		if idx == -1 {
			foundRendered = true
			break
		}
	}
	if !foundRendered {
		t.Fatalf("expected restored pending message to render in cmdlog; rowMap=%#v pending=%#v", app.cmdlogRowToItem, app.pendingInputs)
	}
}

func TestApp_BindSelectedSessionLiveStream_ReloadsMissedSessionHistoryWhenReselecting(t *testing.T) {
	ctrl := &historicalSessionController{
		history: map[session.ID][]event.Event{},
	}
	proj := NewProjection(20, 20)
	_ = proj.graph.Add(&session.Session{ID: 1, Summary: "one", Status: session.StatusRunning})
	_ = proj.graph.Add(&session.Session{ID: 2, Summary: "two", Status: session.StatusRunning})
	app := NewApp(ctrl, proj)

	sid1 := uint64(1)
	sid2 := uint64(2)
	ctrl.history[1] = []event.Event{
		{
			Seq:       1,
			ID:        "1",
			TS:        time.Unix(1, 0),
			Type:      event.TypeSayDelivered,
			SessionID: &sid1,
			Payload:   event.MustMarshalPayload(event.SayRequestedPayload{Message: "first"}),
		},
	}
	ctrl.history[2] = []event.Event{
		{
			Seq:       10,
			ID:        "10",
			TS:        time.Unix(10, 0),
			Type:      event.TypeAgentSpoke,
			SessionID: &sid2,
			Payload:   event.MustMarshalPayload(event.AgentSpokePayload{Speech: "other session advanced"}),
		},
	}

	proj.SelectSession(1)
	app.bindSelectedSessionLiveStream()
	snap := app.cmdlog.Snapshot()
	if got := snap[len(snap)-1].Text; got != "User: first" {
		t.Fatalf("unexpected initial session history snapshot: %#v", snap)
	}

	proj.SelectSession(2)
	app.bindSelectedSessionLiveStream()

	ctrl.history[1] = append(ctrl.history[1], event.Event{
		Seq:       3,
		ID:        "3",
		TS:        time.Unix(3, 0),
		Type:      event.TypeAgentSpoke,
		SessionID: &sid1,
		Payload:   event.MustMarshalPayload(event.AgentSpokePayload{Speech: "caught up later"}),
	})

	proj.SelectSession(1)
	app.bindSelectedSessionLiveStream()

	foundCatchUp := false
	for _, item := range app.cmdlog.Snapshot() {
		if item.Text == "Agent: caught up later" {
			foundCatchUp = true
			break
		}
	}
	if !foundCatchUp {
		t.Fatalf("expected reselecting a session to reload missed history, got %#v", app.cmdlog.Snapshot())
	}
}

func TestApp_InputDraw_ColorsPlaceholderPurple(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 40, 1)
	app.handleInputPaste(strings.Repeat("x", largePasteThreshold+1))

	screen := tcell.NewSimulationScreen("UTF-8")
	if screen == nil {
		t.Fatal("expected simulation screen")
	}
	if err := screen.Init(); err != nil {
		t.Fatalf("init screen: %v", err)
	}
	defer screen.Fini()
	screen.SetSize(80, 10)

	app.input.Draw(screen)

	placeholderX := -1
	for x := 0; x < 40; x++ {
		mainc, _, _, _ := screen.GetContent(x, 0)
		if mainc == '[' {
			placeholderX = x
			break
		}
	}
	if placeholderX < 0 {
		t.Fatal("expected placeholder on first line")
	}
	_, _, style, _ := screen.GetContent(placeholderX, 0)
	fg, _, _ := style.Decompose()
	if fg != tcell.ColorPurple {
		t.Fatalf("placeholder fg=%v want purple", fg)
	}
}

func TestApp_InputDraw_ColorsWrappedPlaceholderPurple(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 14, 2)
	app.handleInputPaste(strings.Repeat("x", largePasteThreshold+1))
	app.refreshInputHeight()

	screen := tcell.NewSimulationScreen("UTF-8")
	if screen == nil {
		t.Fatal("expected simulation screen")
	}
	if err := screen.Init(); err != nil {
		t.Fatalf("init screen: %v", err)
	}
	defer screen.Fini()
	screen.SetSize(40, 4)

	app.input.Draw(screen)

	placeholderX := -1
	for x := 0; x < 40; x++ {
		mainc, _, _, _ := screen.GetContent(x, 1)
		if mainc != 0 && mainc != ' ' {
			placeholderX = x
			break
		}
	}
	if placeholderX < 0 {
		t.Fatal("expected wrapped placeholder content on second line")
	}
	_, _, style, _ := screen.GetContent(placeholderX, 1)
	fg, _, _ := style.Decompose()
	if fg != tcell.ColorPurple {
		t.Fatalf("wrapped placeholder fg=%v want purple", fg)
	}
}

func TestApp_InputDraw_ColorsLeadingWrappedPlaceholderPurple(t *testing.T) {
	app := NewApp(&stubController{}, NewProjection(10, 10))
	app.input.SetRect(0, 0, 14, 3)
	app.setInputPlainText("abcde", true)
	app.handleInputPaste(strings.Repeat("x", largePasteThreshold+1))
	app.refreshInputHeight()

	screen := tcell.NewSimulationScreen("UTF-8")
	if screen == nil {
		t.Fatal("expected simulation screen")
	}
	if err := screen.Init(); err != nil {
		t.Fatalf("init screen: %v", err)
	}
	defer screen.Fini()
	screen.SetSize(40, 6)

	app.input.Draw(screen)

	foundFirstRow := false
	foundSecondRow := false
	for x := 0; x < 40; x++ {
		mainc, _, style, _ := screen.GetContent(x, 0)
		if mainc != 0 && mainc != ' ' {
			fg, _, _ := style.Decompose()
			if fg == tcell.ColorPurple {
				foundFirstRow = true
				break
			}
		}
	}
	for x := 0; x < 40; x++ {
		mainc, _, style, _ := screen.GetContent(x, 1)
		if mainc != 0 && mainc != ' ' {
			fg, _, _ := style.Decompose()
			if fg == tcell.ColorPurple {
				foundSecondRow = true
				break
			}
		}
	}
	if !foundFirstRow {
		t.Fatal("expected first wrapped row of placeholder to be purple")
	}
	if !foundSecondRow {
		t.Fatal("expected second wrapped row of placeholder to be purple")
	}
}

func TestApp_HandleCommand_SayWhileWorkingShowsPendingUntilDelivered(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	proj.Apply(event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateWorking, Target: "llm in flight"},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.handleCommand("hello queued")

	if len(app.pendingInputs) != 1 {
		t.Fatalf("pendingInputs=%#v want 1 item", app.pendingInputs)
	}
	if app.pendingInputs[0].Kind != CmdLogPending {
		t.Fatalf("kind=%s", app.pendingInputs[0].Kind)
	}
	if app.pendingInputs[0].SID != 7 || app.pendingInputs[0].Text != "hello queued" {
		t.Fatalf("pending=%#v", app.pendingInputs)
	}
	if got := ctrl.sayCalls; got != 1 {
		t.Fatalf("sayCalls=%d want=1", got)
	}

	ev := event.Event{
		TS:        time.Unix(11, 0),
		Type:      event.TypeSayDelivered,
		SessionID: &sid,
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
	if msg := proj.PendingUserMessage(event.Event{Type: event.TypeSessionCreated}); msg != "" {
		t.Fatalf("unexpected msg=%q", msg)
	}
	if len(app.pendingInputs) != 1 {
		t.Fatal("pending input unexpectedly cleared before event processing")
	}
	if msg := proj.PendingUserMessage(ev); msg != "" {
		_ = app.clearPendingInputByText(msg)
	}
	for _, ce := range proj.EventToCmdLogEntries(ev) {
		app.appendCmdLog(ce)
	}

	if len(app.pendingInputs) != 0 {
		t.Fatalf("pendingInputs=%#v want nil", app.pendingInputs)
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
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	proj.Apply(event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateIdle, Target: "waiting"},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.handleCommand("hello immediate")

	if len(app.pendingInputs) != 0 {
		t.Fatalf("pendingInputs=%#v want nil", app.pendingInputs)
	}
	if got := ctrl.sayCalls; got != 1 {
		t.Fatalf("sayCalls=%d want=1", got)
	}
}

func TestApp_HandleCommand_ContinueUsesEmptyMessageWithoutPendingEcho(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	proj.Apply(event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateWorking, Target: "llm in flight"},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.handleCommand("/continue")

	if got := ctrl.sayCalls; got != 0 {
		t.Fatalf("sayCalls=%d want=0", got)
	}
	if got := ctrl.continueCalls; got != 1 {
		t.Fatalf("continueCalls=%d want=1", got)
	}
	if len(app.pendingInputs) != 0 {
		t.Fatalf("pendingInputs=%#v want nil", app.pendingInputs)
	}
}

func TestApp_HandleCommand_MultiplePendingSayMessagesStayVisibleUntilEachDelivered(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	proj.Apply(event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateWorking, Target: "llm in flight"},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.handleCommand("first queued")
	app.handleCommand("second queued")

	if got := len(app.pendingInputs); got != 2 {
		t.Fatalf("pendingInputs=%#v want 2 items", app.pendingInputs)
	}

	app.refreshCmdLogView()
	foundFirst := false
	foundSecond := false
	for row := 0; row < app.cmdlogView.GetRowCount(); row++ {
		cell := app.cmdlogView.GetCell(row, 0)
		if cell == nil {
			continue
		}
		text := stripTUIViewTags(cell.Text)
		if strings.Contains(text, "first queued") {
			foundFirst = true
		}
		if strings.Contains(text, "second queued") {
			foundSecond = true
		}
	}
	if !foundFirst || !foundSecond {
		t.Fatalf("expected both pending entries in rendered cmdlog")
	}

	ev := event.Event{
		TS:        time.Unix(11, 0),
		Type:      event.TypeSayDelivered,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{
			Message: "first queued",
		}),
	}
	if !proj.ApplyIfNew(ev) {
		t.Fatal("expected say delivered to apply")
	}
	if msg := proj.PendingUserMessage(ev); msg != "" {
		_ = app.clearPendingInputByText(msg)
	}
	for _, ce := range proj.EventToCmdLogEntries(ev) {
		app.appendCmdLog(ce)
	}

	if got := len(app.pendingInputs); got != 1 {
		t.Fatalf("pendingInputs=%#v want 1 item after first delivery", app.pendingInputs)
	}
	if app.pendingInputs[0].Text != "second queued" {
		t.Fatalf("remaining pending=%#v want second queued", app.pendingInputs)
	}
}

func TestApp_HandleCommand_SayDiscardedKeepsPendingVisibleAsStruckGray(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)
	proj.Apply(event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateWorking, Target: "llm in flight"},
		}),
	})

	app := NewApp(&stubController{}, proj)
	app.handleCommand("first queued")
	app.handleCommand("second queued")

	discarded := event.Event{
		TS:        time.Unix(11, 0),
		Type:      event.TypeSayDiscarded,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.SayDiscardedPayload{
			Message: "first queued",
			Reason:  "assistant requested user decision",
		}),
	}
	if !proj.ApplyIfNew(discarded) {
		t.Fatal("expected say discarded to apply")
	}
	if msg := proj.PendingUserMessage(discarded); msg != "" {
		_ = app.clearPendingInputByText(msg)
	}
	for _, ce := range proj.EventToCmdLogEntries(discarded) {
		app.appendCmdLog(ce)
	}

	if got := len(app.pendingInputs); got != 1 {
		t.Fatalf("pendingInputs=%#v want 1 item", app.pendingInputs)
	}
	if app.pendingInputs[0].Kind != CmdLogPending {
		t.Fatalf("remaining pending kind=%s want %s", app.pendingInputs[1].Kind, CmdLogPending)
	}

	app.refreshCmdLogView()
	foundDiscarded := false
	for _, item := range app.cmdlog.Snapshot() {
		if item.Kind != CmdLogReply || !item.Discarded || item.Text != "User: first queued" {
			continue
		}
		foundDiscarded = true
		lines := FormatCmdLogEntryLines(item, 120)
		if len(lines) == 0 || !strings.Contains(strings.Join(lines, "\n"), "User (discarded): first queued") {
			t.Fatalf("discarded user log lines=%#v", lines)
		}
	}
	if !foundDiscarded {
		t.Fatalf("expected discarded user log to remain in cmdlog snapshot, pending=%#v snapshot=%#v", app.pendingInputs, app.cmdlog.Snapshot())
	}

	app.refreshCmdLogView()
	discardedIndex := -1
	for i, item := range app.cmdlogItems {
		if item.Kind == CmdLogReply && item.Discarded && item.Text == "User: first queued" {
			discardedIndex = i
			break
		}
	}
	if discardedIndex < 0 {
		t.Fatalf("expected discarded user log in filtered cmdlog items, items=%#v", app.cmdlogItems)
	}
	foundRendered := false
	for row := 0; row < app.cmdlogView.GetRowCount(); row++ {
		cell := app.cmdlogView.GetCell(row, 0)
		if cell == nil {
			continue
		}
		if row >= len(app.cmdlogRowToItem) || app.cmdlogRowToItem[row] != discardedIndex {
			continue
		}
		foundRendered = true
		fg, _, attrs := cell.Style.Decompose()
		if fg != tcell.ColorGray {
			t.Fatalf("discarded rendered color=%v want gray", fg)
		}
		if attrs&tcell.AttrStrikeThrough == 0 {
			t.Fatalf("discarded rendered attrs=%v want strike-through", attrs)
		}
	}
	if !foundRendered {
		t.Fatalf("expected discarded user log to render into cmdlog table, rowMap=%#v items=%#v", app.cmdlogRowToItem, app.cmdlogItems)
	}
}

func TestApp_HandleCommand_ContinueAfterTimeoutDoesNotDuplicateLastUserLog(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)

	app := NewApp(&stubController{}, proj)

	first := event.Event{
		TS:        time.Unix(11, 0),
		Type:      event.TypeSayDelivered,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{
			Message: "A",
		}),
	}
	if !proj.ApplyIfNew(first) {
		t.Fatal("expected first say delivered to apply")
	}
	for _, ce := range proj.EventToCmdLogEntries(first) {
		app.appendCmdLog(ce)
	}

	continueEvt := event.Event{
		TS:        time.Unix(12, 0),
		Type:      event.TypeContinueRequested,
		SessionID: &sid,
		Payload:   event.MustMarshalPayload(event.ContinueRequestedPayload{}),
	}
	if !proj.ApplyIfNew(continueEvt) {
		t.Fatal("expected continue request to apply")
	}

	replayed := event.Event{
		TS:        time.Unix(13, 0),
		Type:      event.TypeSayDelivered,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{
			Message: "A",
		}),
	}
	if !proj.ApplyIfNew(replayed) {
		t.Fatal("expected replayed say delivered to apply")
	}
	for _, ce := range proj.EventToCmdLogEntries(replayed) {
		app.appendCmdLog(ce)
	}

	count := 0
	for _, item := range app.cmdlog.Snapshot() {
		if item.Text == "User: A" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("user log count=%d want 2; snapshot=%#v", count, app.cmdlog.Snapshot())
	}
}

func TestApp_HandleCommand_AutoContinuedWorkingStateStillQueuesPendingInput(t *testing.T) {
	proj := NewProjection(10, 10)
	sid := uint64(7)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected", Status: session.StatusRunning})
	proj.SelectSession(7)
	proj.Apply(event.Event{
		TS:        time.Unix(15, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{
				State:  llmreply.StateWorking,
				Target: "continuing with pending user input",
			},
		}),
	})

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.proj.SelectSession(7)
	app.refreshLeft()
	app.refreshCmdLogView()
	app.handleCommand("follow-up while llm inflight")

	if got := len(app.pendingInputs); got != 1 {
		t.Fatalf("pendingInputs=%#v want 1 item", app.pendingInputs)
	}
	if got := strings.TrimSpace(app.pendingInputs[0].Text); got != "follow-up while llm inflight" {
		t.Fatalf("pendingInputs[0].Text=%q want queued follow-up", got)
	}

	app.refreshCmdLogView()
	foundPending := false
	for _, item := range app.pendingInputs {
		if item.Kind == CmdLogPending && strings.TrimSpace(item.Text) == "follow-up while llm inflight" {
			foundPending = true
			break
		}
	}
	if !foundPending {
		t.Fatalf("expected queued follow-up to stay in pendingInputs, got %#v", app.pendingInputs)
	}
	foundRendered := false
	for _, idx := range app.cmdlogRowToItem {
		if idx == -1 {
			foundRendered = true
			break
		}
	}
	if !foundRendered {
		t.Fatalf("expected queued follow-up to render into cmdlog rows; rowMap=%#v pending=%#v", app.cmdlogRowToItem, app.pendingInputs)
	}
}

func TestApp_HandleCommand_UsesSelectedSessionForSayWithoutExplicitID(t *testing.T) {
	proj := NewProjection(10, 10)
	_ = proj.graph.Add(&session.Session{ID: 7, Summary: "selected"})
	proj.SelectSession(7)

	ctrl := &stubController{}
	app := NewApp(ctrl, proj)
	app.proj.SelectSession(7)
	app.handleCommand("hello selected")

	if got := ctrl.sayCalls; got != 1 {
		t.Fatalf("sayCalls=%d want=1", got)
	}
	if ctrl.lastSaySessionID != 7 {
		t.Fatalf("lastSaySessionID=%d want 7", ctrl.lastSaySessionID)
	}
	if ctrl.lastSayText != "hello selected" {
		t.Fatalf("lastSayText=%q want hello selected", ctrl.lastSayText)
	}
}

func TestApp_FocusNextPane_ReturnsToInputBeforeSessions(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.cmdlogView)
	app.focusNextPane()
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus after log tab = %T want input", got)
	}
	if !app.cmdlogFollowTail {
		t.Fatal("expected follow-tail after returning to input")
	}

	app.focusNextPane()
	if got := app.ui.GetFocus(); got != app.sessions {
		t.Fatalf("focus after second tab = %T want sessions", got)
	}
}

func TestApp_FocusLogFromInput_DisablesFollowTail(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	app.focusLogFromInput()

	if got := app.ui.GetFocus(); got != app.cmdlogView {
		t.Fatalf("focus = %T want cmdlogView", got)
	}
	if app.cmdlogFollowTail {
		t.Fatal("expected follow-tail disabled while browsing log")
	}
}

func TestApp_CmdlogViewTabReturnsToInput(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.cmdlogView)
	handler := app.cmdlogView.InputHandler()
	if handler == nil {
		t.Fatal("expected cmdlog input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone), func(p tview.Primitive) {})

	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

func TestApp_CmdlogEnterOpensPreviewForUserMessage(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogInput, SID: 7, Text: "User: hello"})
	app.refreshCmdLogView()

	handler := app.cmdlogView.InputHandler()
	if handler == nil {
		t.Fatal("expected cmdlog input handler")
	}
	app.cmdlogView.Select(0, 0)
	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	name, _ := app.pages.GetFrontPage()
	if name != "cmdlog-preview" {
		t.Fatalf("front page = %q want cmdlog-preview", name)
	}
}

func TestCmdLogPreviewBody_StripsDisplayedUserPrefix(t *testing.T) {
	if got := cmdLogPreviewBody(CmdLogEntry{Kind: CmdLogInput, Text: "User: hello world"}); got != "hello world" {
		t.Fatalf("body=%q want hello world", got)
	}
	if got := cmdLogPreviewBody(CmdLogEntry{Kind: CmdLogPending, Text: "User: queued message"}); got != "queued message" {
		t.Fatalf("body=%q want queued message", got)
	}
}

func TestCmdLogPreviewBody_StripsDisplayedAgentPrefix(t *testing.T) {
	if got := cmdLogPreviewBody(CmdLogEntry{Kind: CmdLogReply, Text: "Agent: done"}); got != "done" {
		t.Fatalf("body=%q want done", got)
	}
}

func TestCmdLogPreviewBody_PrefersOriginalBody(t *testing.T) {
	if got := cmdLogPreviewBody(CmdLogEntry{Kind: CmdLogReply, Text: "User: hello world", Body: "hello world"}); got != "hello world" {
		t.Fatalf("body=%q want hello world", got)
	}
}

func TestApp_CmdlogEnterOpensPreviewForPendingUserMessage(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogPending, SID: 7, Text: "User: queued"})
	app.refreshCmdLogView()

	handler := app.cmdlogView.InputHandler()
	if handler == nil {
		t.Fatal("expected cmdlog input handler")
	}
	app.cmdlogView.Select(0, 0)
	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	name, _ := app.pages.GetFrontPage()
	if name != "cmdlog-preview" {
		t.Fatalf("front page = %q want cmdlog-preview", name)
	}
}

func TestApp_InputScrollUpMovesFocusToCmdlog(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	handler := app.input.MouseHandler()
	if handler == nil {
		t.Fatal("expected input mouse handler")
	}
	_, _ = handler(tview.MouseScrollUp, tcell.NewEventMouse(0, 0, tcell.WheelUp, 0), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := app.ui.GetFocus(); got != app.cmdlogView {
		t.Fatalf("focus = %T want cmdlogView", got)
	}
	if app.cmdlogFollowTail {
		t.Fatal("expected follow-tail disabled after scrolling up from input")
	}
}

func TestApp_InputUpMovesFocusToCmdlog(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyUp, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := app.ui.GetFocus(); got != app.cmdlogView {
		t.Fatalf("focus = %T want cmdlogView", got)
	}
	if app.cmdlogFollowTail {
		t.Fatal("expected follow-tail disabled after moving from input to log")
	}
}

func TestApp_InputDownStaysInInput(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

func TestApp_SlashInputShowsCommandHints(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.input.SetText("/", true)

	if got := len(app.inputHintActive); got == 0 {
		t.Fatal("expected slash command hints")
	}
	if got := app.inputHints.GetCurrentItem(); got != 0 {
		t.Fatalf("current hint = %d want 0", got)
	}
}

func TestApp_SlashInputTabAppliesSelectedCommand(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := len(app.inputHintActive); got == 0 {
		t.Fatal("expected hint list to remain visible after tab")
	}
	current := app.inputHints.GetCurrentItem()
	if current < 0 || current >= len(app.inputHintActive) {
		t.Fatalf("current hint = %d out of range", current)
	}
	if got, want := app.input.GetText(), app.inputHintActive[current].usage; got != want {
		t.Fatalf("input text = %q want %q", got, want)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

func TestApp_GlobalTabDoesNotStealSlashHintSelection(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	capture := app.ui.GetInputCapture()
	if capture == nil {
		t.Fatal("expected global input capture")
	}
	ev := capture(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone))
	if ev == nil {
		t.Fatal("expected tab event to reach input handler when hints are visible")
	}

	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	handler(ev, func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := app.input.GetText(); got != "/continue" {
		t.Fatalf("input text = %q want /continue", got)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

func TestApp_SlashInputEnterAppliesAndHidesHints(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	current := app.inputHints.GetCurrentItem()
	if current < 0 || current >= len(app.inputHintActive) {
		t.Fatalf("current hint = %d out of range", current)
	}
	want := app.inputHintActive[current].usage
	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := app.input.GetText(); got != want {
		t.Fatalf("input text = %q want %q", got, want)
	}
	if got := len(app.inputHintActive); got != 0 {
		t.Fatalf("hint count = %d want 0", got)
	}
}

func TestApp_SlashInputEnterAfterTabSubmitsWhenSelectionMatches(t *testing.T) {
	proj := NewProjection(10, 10)
	ctrl := &stubController{}
	app := NewApp(ctrl, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	current := app.inputHints.GetCurrentItem()
	if current < 0 || current >= len(app.inputHintActive) {
		t.Fatalf("current hint = %d out of range", current)
	}
	want := app.inputHintActive[current].usage
	handler(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := len(app.inputHintActive); got == 0 {
		t.Fatal("expected hints after tab preview")
	}
	current = app.inputHints.GetCurrentItem()
	if current < 0 || current >= len(app.inputHintActive) {
		t.Fatalf("current hint after tab = %d out of range", current)
	}
	if got := app.input.GetText(); got != want {
		t.Fatalf("input text after tab = %q want %q", got, want)
	}

	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := app.input.GetText(); got != "" {
		t.Fatalf("input text after enter = %q want empty", got)
	}
	if got := len(app.inputHintActive); got != 0 {
		t.Fatalf("hint count after enter = %d want 0", got)
	}
	if got := len(app.cmdlog.Snapshot()); got == 0 {
		t.Fatal("expected command execution to append a log entry")
	}
}

func TestApp_SlashInputEnterOnSelectedHintSubmits(t *testing.T) {
	proj := NewProjection(10, 10)
	ctrl := &stubController{}
	app := NewApp(ctrl, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	current := app.inputHints.GetCurrentItem()
	if current < 0 || current >= len(app.inputHintActive) {
		t.Fatalf("current hint = %d out of range", current)
	}
	want := app.inputHintActive[current].usage

	handler(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := len(app.inputHintActive); got != 0 {
		t.Fatalf("hint count = %d want 0", got)
	}
	snap := app.cmdlog.Snapshot()
	found := false
	for _, item := range snap {
		if strings.Contains(item.Text, want) || strings.Contains(item.Text, "continue") || strings.Contains(item.Text, "no selected session") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected command execution evidence for %q, got %#v", want, snap)
	}
}

func TestApp_SlashInputSecondTabMovesToNextHint(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	if got := len(app.inputHintActive); got < 2 {
		t.Fatalf("need at least 2 hints, got %d", got)
	}

	firstIndex := app.inputHints.GetCurrentItem()
	firstWant := app.inputHintActive[firstIndex].usage
	handler(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := app.input.GetText(); got != firstWant {
		t.Fatalf("input text after first tab = %q want %q", got, firstWant)
	}

	secondIndex := firstIndex + 1
	if secondIndex >= len(app.inputHintActive) {
		secondIndex = 0
	}
	secondWant := app.inputHintActive[secondIndex].usage
	handler(tcell.NewEventKey(tcell.KeyTAB, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := app.input.GetText(); got != secondWant {
		t.Fatalf("input text after second tab = %q want %q", got, secondWant)
	}
	if got := app.inputHints.GetCurrentItem(); got != secondIndex {
		t.Fatalf("current hint after second tab = %d want %d", got, secondIndex)
	}
}

func TestApp_SlashInputArrowKeysMoveHintSelection(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.ui.SetFocus(app.input)
	app.input.SetText("/", true)
	handler := app.input.InputHandler()
	if handler == nil {
		t.Fatal("expected input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := app.inputHints.GetCurrentItem(); got != 1 {
		t.Fatalf("current hint after down = %d want 1", got)
	}
	handler(tcell.NewEventKey(tcell.KeyUp, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})
	if got := app.inputHints.GetCurrentItem(); got != 0 {
		t.Fatalf("current hint after up = %d want 0", got)
	}
	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

func TestApp_FullSlashCommandHidesHints(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.input.SetText("/help", true)

	if got := len(app.inputHintActive); got != 0 {
		t.Fatalf("hint count = %d want 0", got)
	}
}

func TestApp_CmdlogScrollDownAtBottomReturnsToInput(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.cmdlogRowToItem = []int{0, 1, 2, 3, 4}
	app.ui.SetFocus(app.cmdlogView)
	app.cmdlogView.Select(4, 0)
	handler := app.cmdlogView.MouseHandler()
	if handler == nil {
		t.Fatal("expected cmdlog mouse handler")
	}
	_, _ = handler(tview.MouseScrollDown, tcell.NewEventMouse(0, 0, tcell.WheelDown, 0), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

func TestApp_CmdlogDownAtBottomReturnsToInput(t *testing.T) {
	proj := NewProjection(10, 10)
	app := NewApp(&stubController{}, proj)

	app.cmdlogRowToItem = []int{0, 1, 2}
	app.ui.SetFocus(app.cmdlogView)
	app.cmdlogView.Select(2, 0)

	handler := app.cmdlogView.InputHandler()
	if handler == nil {
		t.Fatal("expected cmdlog input handler")
	}
	handler(tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone), func(p tview.Primitive) {
		app.ui.SetFocus(p)
	})

	if got := app.ui.GetFocus(); got != app.input {
		t.Fatalf("focus = %T want input", got)
	}
}

type stubController struct {
	sayCalls         int
	continueCalls    int
	lastSaySessionID session.ID
	lastSayText      string
}

func (s *stubController) SyncProviders() error {
	return nil
}

func (s *stubController) CreateSession(_ context.Context, _ string, _ session.Role, _ string, _ string) (session.ID, error) {
	return 0, nil
}

func (s *stubController) SaySession(ctx context.Context, sid session.ID, text string) error {
	s.sayCalls++
	s.lastSaySessionID = sid
	s.lastSayText = text
	return nil
}

func (s *stubController) ContinueSession(ctx context.Context, sid session.ID) error {
	s.continueCalls++
	s.lastSaySessionID = sid
	return nil
}

func (s *stubController) PatchSession(ctx context.Context, sid session.ID, patch session.Patch) error {
	return nil
}

func (s *stubController) StopSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}

func (s *stubController) InterruptSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}

func (s *stubController) ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func (s *stubController) RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func (s *stubController) CheckSession(ctx context.Context, sid session.ID) error {
	return nil
}

func (s *stubController) CompressSession(ctx context.Context, sid session.ID, targetTokens int) error {
	return nil
}

func (s *stubController) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	return nil
}
