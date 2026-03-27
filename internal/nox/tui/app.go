package tui

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/gdamore/tcell/v2"
	log "github.com/nox/internal/nox/action/log"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/rivo/tview"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

type actionSource interface {
	log.Source
}

type overviewSource interface {
	Overview() *session.Overview
}

type sessionHistoricalEventSource interface {
	SessionHistoricalEvents(sid session.ID) ([]event.Event, error)
}

type sessionEventSource interface {
	SubscribeSessionEvents(sid session.ID, buffer int) (<-chan event.Event, func())
}

type controlEventSource interface {
	SubscribeControlEvents(buffer int) (<-chan event.Event, func())
}

type exitController interface {
	PrepareForExit(ctx context.Context, reason string) error
}

type runtimeLogBuffer struct {
	mu    sync.Mutex
	items []CmdLogEntry
	max   int
}

func newRuntimeLogBuffer(max int) *runtimeLogBuffer {
	if max <= 0 {
		max = 512
	}
	return &runtimeLogBuffer{max: max}
}

func (b *runtimeLogBuffer) Append(entry CmdLogEntry) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = appendRing(b.items, entry, b.max)
}

func (b *runtimeLogBuffer) Drain() []CmdLogEntry {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) == 0 {
		return nil
	}
	out := make([]CmdLogEntry, len(b.items))
	copy(out, b.items)
	b.items = nil
	return out
}

type uiUpdateBatch struct {
	cmdEntries        []CmdLogEntry
	clearPendingTexts []string
	projectionEvents  []projectionEventUpdate
	commandResults    []commandResultUpdate
	refreshLeft       bool
	refreshRight      bool
}

type projectionEventUpdate struct {
	sessionID    session.ID
	syncOverview bool
	evt          event.Event
}

type commandResultUpdate struct {
	cmd          Command
	queuePending bool
	errText      string
}

type uiUpdateBuffer struct {
	mu    sync.Mutex
	batch uiUpdateBatch
}

func (b *uiUpdateBuffer) Enqueue(cmdEntries []CmdLogEntry, clearPendingText string, refreshLeft, refreshRight bool) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(cmdEntries) > 0 {
		b.batch.cmdEntries = append(b.batch.cmdEntries, cmdEntries...)
	}
	if text := strings.TrimSpace(clearPendingText); text != "" {
		b.batch.clearPendingTexts = append(b.batch.clearPendingTexts, text)
	}
	b.batch.refreshLeft = b.batch.refreshLeft || refreshLeft
	b.batch.refreshRight = b.batch.refreshRight || refreshRight
}

func (b *uiUpdateBuffer) EnqueueProjectionEvent(update projectionEventUpdate) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.batch.projectionEvents = append(b.batch.projectionEvents, update)
}

func (b *uiUpdateBuffer) EnqueueCommandResult(update commandResultUpdate) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.batch.commandResults = append(b.batch.commandResults, update)
}

func (b *uiUpdateBuffer) Drain() uiUpdateBatch {
	if b == nil {
		return uiUpdateBatch{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.batch
	b.batch = uiUpdateBatch{}
	return out
}

type App struct {
	ctrl Controller
	proj *Projection

	actionsBuf *ActionBuffer
	runtimeLog *runtimeLogBuffer
	uiUpdates  *uiUpdateBuffer
	crash      *crashLogger
	closing    atomic.Bool

	pages           *tview.Pages
	ui              *tview.Application
	rightColumn     *tview.Flex
	approvalsHeight int

	sessions    *tview.Table
	input       *inputTextArea
	inputHints  *tview.List
	approvals   *tview.TextView
	sessionRows []session.ID
	inputBuf    *inputBuffer
	inputSync   bool
	inputCursor int

	cmdlogView        *tview.Table
	logInputArea      *tview.Flex
	cmdlog            *CmdLog
	pendingInputs     []CmdLogEntry
	cmdlogItems       []CmdLogEntry
	cmdlogRowToItem   []int
	cmdlogRenderWidth int
	cmdlogFollowTail  bool

	minRuntimeLevel         LogLevel
	selectedSession         session.ID
	pendingSelectedSession  session.ID
	refreshingLeftSelection bool
	inputHintActive         []slashCommandHint
	inputHintPreviewed      bool
	sessionEventUnsub       func()
	controlEventUnsub       func()
}

type cmdLogPreviewTab struct {
	name    string
	display string
	copy    string
}

func NewApp(ctrl Controller, proj *Projection) *App {
	if proj == nil {
		proj = NewProjection(300, 0)
	}

	a := &App{
		ctrl:       ctrl,
		proj:       proj,
		actionsBuf: NewActionBuffer(300),
		runtimeLog: newRuntimeLogBuffer(800),
		uiUpdates:  &uiUpdateBuffer{},
		inputBuf:   newInputBuffer(),
	}
	if proj != nil {
		a.selectedSession = proj.SelectedSession()
	}
	a.ui = tview.NewApplication()
	a.ui.EnablePaste(true)
	a.pages = tview.NewPages()

	a.cmdlog = NewCmdLog(800)
	a.cmdlogFollowTail = true

	a.sessions = tview.NewTable()
	a.sessions.SetBorder(true).SetTitle("Sessions")
	a.sessions.SetSelectable(true, false)
	a.sessions.SetSelectedStyle(tcell.StyleDefault.Background(tcell.ColorDefault).Foreground(tcell.ColorDefault))
	a.sessions.SetSelectionChangedFunc(func(row, _ int) {
		if a.refreshingLeftSelection {
			return
		}
		a.setSelectedSession(a.sessionIDForRow(row))
		a.bindSelectedSessionLiveStream()
		a.refreshCmdLogView()
		a.refreshRight()
	})
	a.sessions.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEnter {
			row, _ := a.sessions.GetSelection()
			if row == 0 {
				a.openCreateSessionDialog()
				return nil
			}
			a.setSelectedSession(a.sessionIDForRow(row))
			a.bindSelectedSessionLiveStream()
			a.refreshCmdLogView()
			a.refreshRight()
			a.focusInputFromLog()
			return nil
		}
		return ev
	})

	a.input = newInputTextArea(a)
	a.input.SetLabel("> ")
	a.input.SetPlaceholder("Type a message")
	a.input.SetPlaceholderStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	a.input.SetSize(1, 0)
	a.input.SetBorder(false)
	a.input.SetChangedFunc(func() {
		a.syncInputBufferFromVisibleText()
		a.refreshInputHeight()
		a.refreshInputHints()
	})
	a.input.SetMovedFunc(func() {
		a.normalizeInputCursor()
		a.refreshInputHeight()
		a.refreshInputHints()
	})
	a.input.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		if a.shouldInsertInputNewline(ev) {
			if ev.Key() == tcell.KeyEnter && ev.Modifiers()&tcell.ModAlt != 0 {
				a.appendCmdLog(CmdLogEntry{
					Kind:  CmdLogRuntime,
					Level: LogInfo,
					Text:  "input: captured Alt+Enter",
				})
			}
			a.insertInputNewline()
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEnter:
			if a.applyInputHintOnEnter() {
				return nil
			}
			a.submitInput()
			return nil
		case tcell.KeyTAB:
			if a.applyInputHintOnTab() {
				return nil
			}
			a.focusNextPane()
			return nil
		case tcell.KeyUp, tcell.KeyPgUp:
			if a.moveInputHintSelection(-1) {
				a.inputHintPreviewed = false
				return nil
			}
			if a.inputCursorPastTopLine() {
				return ev
			}
			a.focusLogFromInput()
			return nil
		case tcell.KeyDown, tcell.KeyPgDn:
			if a.moveInputHintSelection(1) {
				a.inputHintPreviewed = false
				return nil
			}
			return ev
		default:
			return ev
		}
	})
	a.input.SetMouseCapture(func(action tview.MouseAction, ev *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if ev == nil {
			return action, ev
		}
		switch action {
		case tview.MouseScrollUp:
			a.focusLogFromInput()
			return action, nil
		default:
			return action, ev
		}
	})
	a.inputHints = tview.NewList()
	a.inputHints.ShowSecondaryText(false)
	a.inputHints.SetBorder(true).SetTitle("Commands")
	a.inputHints.SetMainTextStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	a.inputHints.SetSelectedTextColor(tcell.ColorWhite)
	a.inputHints.SetSelectedBackgroundColor(tcell.Color237)
	a.inputHints.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		a.applyInputHint(index)
	})
	a.cmdlogView = tview.NewTable()
	a.cmdlogView.SetBorder(true).SetTitle("Log")
	a.cmdlogView.SetSelectable(true, false)
	a.cmdlogView.SetSelectedStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	a.cmdlogView.SetSelectedFunc(func(row, _ int) {
		index := a.cmdlogEntryIndexForRow(row)
		if !a.cmdLogEntryPreviewable(index) {
			return
		}
		a.openCmdLogPreview(index)
	})
	a.cmdlogView.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEnter:
			row, _ := a.cmdlogView.GetSelection()
			index := a.cmdlogEntryIndexForRow(row)
			if !a.cmdLogEntryPreviewable(index) {
				return nil
			}
			a.openCmdLogPreview(index)
			return nil
		case tcell.KeyTAB:
			a.focusNextPane()
			return nil
		case tcell.KeyPgUp, tcell.KeyUp:
			a.cmdlogFollowTail = false
		case tcell.KeyPgDn, tcell.KeyDown:
			if a.cmdlogAtBottom() {
				a.focusInputFromLog()
				return nil
			}
			a.cmdlogFollowTail = false
		case tcell.KeyHome:
			a.cmdlogFollowTail = false
			if len(a.cmdlogRowToItem) > 0 {
				a.cmdlogView.Select(0, 0)
			}
			return nil
		case tcell.KeyEnd:
			a.focusInputFromLog()
			return nil
		default:
			return ev
		}
		return ev
	})
	a.cmdlogView.SetMouseCapture(func(action tview.MouseAction, ev *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if ev == nil {
			return action, ev
		}
		switch action {
		case tview.MouseScrollUp:
			a.cmdlogFollowTail = false
			a.ui.SetFocus(a.cmdlogView)
			a.moveCmdlogSelection(-1)
			return action, nil
		case tview.MouseScrollDown:
			a.ui.SetFocus(a.cmdlogView)
			if a.cmdlogAtBottom() {
				a.focusInputFromLog()
				return action, nil
			}
			a.cmdlogFollowTail = false
			a.moveCmdlogSelection(1)
			return action, nil
		default:
			return action, ev
		}
	})

	a.approvals = tview.NewTextView().SetDynamicColors(true)
	a.approvals.SetBorder(true).SetTitle("Pending approvals")
	a.approvals.SetScrollable(true)
	a.approvals.SetWordWrap(true)
	a.approvals.SetWrap(true)
	a.approvals.SetText("")

	// Seed with help so it isn't empty.
	for _, line := range tuiHelpLines() {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogHint, Text: line})
	}

	a.logInputArea = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.cmdlogView, 0, 1, false).
		AddItem(a.inputHints, 0, 0, false).
		AddItem(a.input, 1, 0, true)

	a.rightColumn = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.logInputArea, 0, 1, false).
		AddItem(a.approvals, 0, 0, false).
		AddItem(nil, 0, 0, false)

	root := tview.NewFlex().
		AddItem(a.sessions, 0, 1, false).
		AddItem(a.rightColumn, 0, 2, false)

	a.pages.AddPage("main", root, true, true)
	a.ui.SetRoot(a.pages, true)
	a.ui.SetAfterDrawFunc(func(screen tcell.Screen) {
		if a.cmdlogView == nil {
			return
		}
		_, _, width, _ := a.cmdlogView.GetInnerRect()
		if width <= 0 || width == a.cmdlogRenderWidth {
			return
		}
		a.refreshCmdLogView()
	})

	// Default focus on sessions so the current selection is visible immediately.
	a.ui.SetFocus(a.sessions)

	// Global key bindings.
	a.ui.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		// Overlay pages own their local key handling. Do not let global focus
		// switching swallow their Tab/Ctrl bindings.
		if a.frontPageIsOverlay() {
			switch ev.Key() {
			case tcell.KeyTAB, tcell.KeyCtrlL:
				return ev
			}
		}

		if ev.Key() == tcell.KeyCtrlC {
			if a.ui.GetFocus() == a.input && a.inputVisibleText() != "" {
				a.setInputPlainText("", true)
				a.refreshInputHeight()
			} else {
				a.requestExit("user interrupted tui")
			}
			return nil
		}

		// Tab first returns from non-input panes to the merged log/input area.
		if ev.Key() == tcell.KeyTAB {
			if a.ui.GetFocus() == a.input && a.inputHintsVisible() {
				return ev
			}
			a.focusNextPane()
			return nil
		}

		// Ctrl+L focuses the command log.
		if ev.Key() == tcell.KeyCtrlL {
			a.ui.SetFocus(a.cmdlogView)
			a.cmdlogFollowTail = false
			return nil
		}

		return ev
	})
	a.ui.SetMouseCapture(func(ev *tcell.EventMouse, action tview.MouseAction) (*tcell.EventMouse, tview.MouseAction) {
		if ev == nil || a.frontPageIsOverlay() {
			return ev, action
		}
		// Wheel events can be swallowed before primitive-local handlers fully
		// express the desired focus handoff. Mirror the right-pane navigation
		// here so the behavior is consistent in the live application.
		switch action {
		case tview.MouseScrollUp:
			if a.ui.GetFocus() == a.input {
				a.focusLogFromInput()
				return nil, action
			}
		case tview.MouseScrollDown:
			if a.ui.GetFocus() == a.cmdlogView && a.cmdlogAtBottom() {
				a.focusInputFromLog()
				return nil, action
			}
		}
		return ev, action
	})

	a.minRuntimeLevel = LogInfo
	a.refreshLeft()
	a.refreshRight()
	a.refreshInputHeight()

	return a
}

func (a *App) appendCmdLog(e CmdLogEntry) {
	if a.cmdlog == nil {
		a.cmdlog = NewCmdLog(800)
	}
	e = a.sanitizeCmdLogEntryForDisplay(e)
	a.cmdlog.AppendTracked(e)
	a.refreshCmdLogView()
}

func (a *App) appendCmdLogNoRefresh(e CmdLogEntry) bool {
	if a.cmdlog == nil {
		a.cmdlog = NewCmdLog(800)
	}
	e = a.sanitizeCmdLogEntryForDisplay(e)
	result := a.cmdlog.AppendTracked(e)
	return a.tryAppendCmdLogViewEntry(e, result)
}

func (a *App) appendCmdLogs(entries []CmdLogEntry) {
	if len(entries) == 0 {
		return
	}
	incremental := true
	for _, entry := range entries {
		if !a.appendCmdLogNoRefresh(entry) {
			incremental = false
		}
	}
	if !incremental {
		a.refreshCmdLogView()
	}
}

func (a *App) Run(ctx context.Context, eventLogPath string) (runErr error) {
	debugPrintf("app.run start log=%s", eventLogPath)
	a.closing.Store(false)
	a.crash = newCrashLogger(eventLogPath)
	defer a.closing.Store(true)
	defer func() {
		if recovered := recover(); recovered != nil {
			if a.crash != nil {
				a.crash.RecordPanic("app.run", recovered, map[string]any{
					"event_log_path": strings.TrimSpace(eventLogPath),
				})
			}
			if a.ui != nil {
				a.ui.Stop()
			}
			runErr = fmt.Errorf("tui panic: %v", recovered)
		}
	}()

	if a.ctrl != nil {
		if src, ok := a.ctrl.(overviewSource); ok {
			if overview := src.Overview(); overview != nil {
				a.seedProjectionFromOverview(overview)
				a.refreshLeft()
				a.refreshRight()
			}
		}
	}
	a.bindSelectedSessionLiveStream()
	a.bindControlLiveStream()

	a.goSafe("ui-update-loop", func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runtimeEntries := a.runtimeLog.Drain()
				uiBatch := a.uiUpdates.Drain()
				if len(runtimeEntries) == 0 &&
					len(uiBatch.cmdEntries) == 0 &&
					len(uiBatch.projectionEvents) == 0 &&
					len(uiBatch.commandResults) == 0 &&
					!uiBatch.refreshLeft &&
					!uiBatch.refreshRight &&
					len(uiBatch.clearPendingTexts) == 0 {
					continue
				}
				if !a.queueUIUpdateDraw("ui-update-loop", func() {
					logDirty := false
					for _, update := range uiBatch.projectionEvents {
						if a.applyProjectionEventUpdate(update) {
							logDirty = true
						}
					}
					for _, update := range uiBatch.commandResults {
						if a.applyCommandResult(update) {
							logDirty = true
						}
					}
					for _, msg := range uiBatch.clearPendingTexts {
						if a.clearPendingInputByText(msg) {
							logDirty = true
						}
					}
					if len(runtimeEntries) > 0 {
						for _, entry := range runtimeEntries {
							a.appendCmdLogNoRefresh(entry)
						}
						logDirty = true
					}
					if len(uiBatch.cmdEntries) > 0 {
						for _, entry := range uiBatch.cmdEntries {
							a.appendCmdLogNoRefresh(entry)
						}
						logDirty = true
					}
					if logDirty {
						a.refreshCmdLogView()
					}
					if uiBatch.refreshLeft {
						a.refreshLeft()
					}
					if uiBatch.refreshRight {
						a.refreshRight()
					}
				}) {
					return
				}
			}
		}
	})

	if src, ok := a.ctrl.(actionSource); ok {
		actionCh, unsubscribe := src.SubscribeActions(256)
		defer unsubscribe()
		a.goSafe("action-live-stream", func() {
			for entry := range actionCh {
				e := entry
				a.actionsBuf.Append(e)
				a.uiUpdates.Enqueue(nil, "", false, true)
			}
		})
	}

	// stop UI on ctx cancel
	a.goSafe("ctx-cancel-stop", func() {
		<-ctx.Done()
		if a.sessionEventUnsub != nil {
			a.sessionEventUnsub()
			a.sessionEventUnsub = nil
		}
		if a.controlEventUnsub != nil {
			a.controlEventUnsub()
			a.controlEventUnsub = nil
		}
		a.ui.Stop()
	})

	runErr = a.ui.Run()
	debugPrintf("app.run exit err=%v", runErr)
	if runErr != nil && runErr != context.Canceled && a.crash != nil {
		a.crash.RecordError("app.run", runErr, map[string]any{
			"event_log_path": strings.TrimSpace(eventLogPath),
		}, true)
	}
	return runErr
}

func (a *App) sanitizeCmdLogEntryForDisplay(entry CmdLogEntry) CmdLogEntry {
	entry, fields := sanitizeCmdLogEntry(entry)
	if a == nil || a.crash == nil || len(fields) == 0 {
		return entry
	}
	summaries := make([]map[string]any, 0, len(fields))
	for _, field := range fields {
		summaries = append(summaries, map[string]any{
			"field":             field.Name,
			"removed_bytes":     field.Stats.RemovedBytes,
			"removed_sequences": field.Stats.RemovedSequences,
			"had_invalid_utf8":  field.Stats.HadInvalidUTF8,
			"raw_preview":       truncateDiagnosticPreview(field.Raw),
			"clean_preview":     truncateDiagnosticPreview(field.Clean),
		})
	}
	a.crash.RecordAnomaly("tui.text_sanitized", "stripped terminal control bytes from TUI-bound text", map[string]any{
		"field_count": len(fields),
		"fields":      summaries,
	})
	return entry
}

func (a *App) requestExit(reason string) {
	if a == nil {
		return
	}
	a.closing.Store(true)
	if ctrl, ok := a.ctrl.(exitController); ok && ctrl != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ctrl.PrepareForExit(ctx, reason); err != nil {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "prepare exit failed: " + err.Error()})
		}
	}
	if a.ui != nil {
		a.ui.Stop()
	}
}

func (a *App) goSafe(area string, fn func()) {
	if a == nil || fn == nil {
		return
	}
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				if a.crash != nil {
					a.crash.RecordPanic(area, recovered, nil)
				}
				a.closing.Store(true)
				if a.ui != nil {
					a.ui.Stop()
				}
			}
		}()
		fn()
	}()
}

func (a *App) queueUIUpdateDraw(area string, fn func()) bool {
	if a == nil || a.ui == nil || fn == nil {
		return false
	}
	if a.closing.Load() {
		return false
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if a.crash != nil {
				a.crash.RecordPanic(area, recovered, map[string]any{
					"stage": "queue_update_draw",
				})
			}
			a.closing.Store(true)
			a.ui.Stop()
		}
	}()
	a.ui.QueueUpdateDraw(func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				if a.crash != nil {
					a.crash.RecordPanic(area, recovered, map[string]any{
						"stage": "update_draw_callback",
					})
				}
				a.closing.Store(true)
				a.ui.Stop()
			}
		}()
		fn()
	})
	return true
}

func (a *App) setSelectedSession(sid session.ID) {
	if a == nil {
		return
	}
	a.selectedSession = sid
	if a.proj != nil {
		a.proj.SelectSession(sid)
	}
}

func (a *App) currentSelectedSession() session.ID {
	if a == nil {
		return 0
	}
	if a.selectedSession == 0 && a.proj != nil {
		if sid := a.proj.SelectedSession(); sid != 0 {
			a.selectedSession = sid
		}
	}
	return a.selectedSession
}

func (a *App) sessionIDForRow(row int) session.ID {
	if a == nil {
		return 0
	}
	switch {
	case row <= 0:
		return 0
	case row-1 < len(a.sessionRows):
		return a.sessionRows[row-1]
	default:
		return 0
	}
}

func (a *App) reconcileSelectedSession() {
	if a == nil || a.proj == nil {
		return
	}
	selected := a.currentSelectedSession()
	if selected == 0 {
		return
	}
	if !a.proj.HasSession(selected) {
		a.setSelectedSession(0)
	}
}

func (a *App) refreshLeft() {
	lines := a.proj.SnapshotSessionsTreeLines()
	selected := a.currentSelectedSession()
	if a.pendingSelectedSession != 0 && selected == 0 {
		selected = a.pendingSelectedSession
	}
	prevRow, _ := a.sessions.GetSelection()
	a.refreshingLeftSelection = true
	defer func() {
		a.refreshingLeftSelection = false
	}()
	a.sessionRows = a.sessionRows[:0]
	a.sessions.Clear()
	a.sessions.SetCell(0, 0, tview.NewTableCell("+ new session").
		SetExpansion(1).
		SetTextColor(tcell.ColorWhite))
	a.sessions.SetCell(0, 1, tview.NewTableCell("worker / reviewer / supervisor").
		SetExpansion(2).
		SetTextColor(tcell.ColorGray))
	for idx, line := range lines {
		row := idx + 1
		sid := parseSessionIDFromMain(line)
		a.sessionRows = append(a.sessionRows, sid)
		cell := tview.NewTableCell(stripTUIViewTags(line)).
			SetExpansion(1).
			SetTextColor(tcell.ColorWhite)
		a.sessions.SetCell(row, 0, cell)
		target := ""
		if sid != 0 {
			if issue := strings.TrimSpace(a.proj.SessionDataIssue(sid)); issue != "" {
				target = issue
			}
		}
		if sid != 0 && target == "" {
			target = strings.TrimSpace(a.proj.SnapshotAgentStatus(sid).Target)
		}
		a.sessions.SetCell(row, 1, tview.NewTableCell(target).
			SetExpansion(2).
			SetTextColor(tcell.ColorGray))
	}
	switch {
	case selected != 0:
		for row, sid := range a.sessionRows {
			if sid == selected {
				a.setSelectedSession(sid)
				if a.pendingSelectedSession == sid {
					a.pendingSelectedSession = 0
				}
				a.sessions.Select(row+1, 0)
				a.refreshCmdLogView()
				a.refreshRight()
				return
			}
		}
	case prevRow >= 0 && prevRow <= len(a.sessionRows):
		a.setSelectedSession(a.sessionIDForRow(prevRow))
		a.sessions.Select(prevRow, 0)
		a.refreshCmdLogView()
		a.refreshRight()
		return
	}
	a.setSelectedSession(0)
	a.sessions.Select(0, 0)
}

func (a *App) refreshRight() {
	selected := a.currentSelectedSession()

	a.renderPendingApprovals(selected)

	// Command log is append-only; don't Clear()/rewrite it here.
	// We keep selection info as a hint entry when the selected session changes.
}

func (a *App) focusNextPane() {
	switch a.ui.GetFocus() {
	case a.input:
		a.ui.SetFocus(a.sessions)
	case a.sessions:
		a.focusInputFromLog()
	case a.cmdlogView:
		a.focusInputFromLog()
	default:
		a.focusInputFromLog()
	}
}

func (a *App) focusLogFromInput() {
	if a == nil || a.ui == nil {
		return
	}
	a.ui.SetFocus(a.cmdlogView)
	a.cmdlogView.SetSelectedStyle(tcell.StyleDefault.Background(tcell.Color237).Foreground(tcell.ColorWhite))
	a.cmdlogFollowTail = false
	if len(a.cmdlogRowToItem) == 0 {
		return
	}
	row, _ := a.cmdlogView.GetSelection()
	if row < 0 || row >= len(a.cmdlogRowToItem) {
		row = len(a.cmdlogRowToItem) - 1
	}
	a.cmdlogView.Select(row, 0)
}

func (a *App) inputCursorPastTopLine() bool {
	if a == nil || a.input == nil {
		return false
	}
	fromRow, _, toRow, _ := a.input.GetCursor()
	cursorRow := fromRow
	if toRow < cursorRow {
		cursorRow = toRow
	}
	rowOffset, _ := a.input.GetOffset()
	return cursorRow > rowOffset
}

func (a *App) focusInputFromLog() {
	if a == nil || a.ui == nil {
		return
	}
	a.ui.SetFocus(a.input)
	a.cmdlogView.SetSelectedStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	a.cmdlogFollowTail = true
	if len(a.cmdlogRowToItem) > 0 {
		a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
	}
	a.refreshInputHints()
}

func (a *App) refreshInputHeight() {
	if a == nil || a.logInputArea == nil || a.input == nil {
		return
	}
	lineCount := a.inputVisualLineCount()
	height := lineCount
	if height < 1 {
		height = 1
	}
	if height > 8 {
		height = 8
	}
	a.input.SetSize(height, 0)
	rowOffset, colOffset := a.input.GetOffset()
	maxRowOffset := lineCount - height
	if maxRowOffset < 0 {
		maxRowOffset = 0
	}
	if rowOffset > maxRowOffset {
		rowOffset = maxRowOffset
	}
	fromRow, _, toRow, _ := a.input.GetCursor()
	cursorRow := fromRow
	if toRow > cursorRow {
		cursorRow = toRow
	}
	if cursorRow < rowOffset {
		rowOffset = cursorRow
	}
	if cursorRow >= rowOffset+height {
		rowOffset = cursorRow - height + 1
	}
	a.input.SetOffset(rowOffset, colOffset)
	a.resizeInputArea(height)
}

func (a *App) inputVisualLineCount() int {
	if a == nil || a.input == nil {
		return 1
	}
	probe, ok := a.newInputMeasurementProbe()
	if !ok {
		return 1
	}
	lineCount := textAreaRenderedLineCount(probe)
	if lineCount < 1 {
		return 1
	}
	return lineCount
}

func (a *App) newInputMeasurementProbe() (*tview.TextArea, bool) {
	if a == nil || a.input == nil {
		return nil, false
	}
	_, _, width, height := a.input.GetRect()
	if width <= 0 {
		return nil, false
	}
	if height <= 0 {
		height = 1
	}
	labelWidth := a.input.GetLabelWidth()
	if labelWidth == 0 {
		labelWidth = tview.TaggedStringWidth(a.input.GetLabel())
	}
	textWidth := width - labelWidth
	if textWidth <= 0 {
		textWidth = 1
	}
	probe := tview.NewTextArea().SetLabel(a.input.GetLabel())
	probe.SetLabelWidth(a.input.GetLabelWidth())
	probe.SetRect(0, 0, textWidth+labelWidth, height)
	probe.SetText(a.inputVisibleText(), true)
	screen := tcell.NewSimulationScreen("UTF-8")
	if screen == nil {
		return nil, false
	}
	if err := screen.Init(); err != nil {
		return nil, false
	}
	defer screen.Fini()
	screen.SetSize(width, height)
	probe.Draw(screen)
	return probe, true
}

func textAreaRenderedLineCount(input *tview.TextArea) int {
	if input == nil {
		return 1
	}
	if input.GetText() == "" {
		return 1
	}
	value := reflect.ValueOf(input)
	if !value.IsValid() || value.IsNil() {
		return 1
	}
	field := value.Elem().FieldByName("lineStarts")
	if !field.IsValid() || field.Kind() != reflect.Slice {
		return 1
	}
	if field.Len() < 1 {
		return 1
	}
	lineCount := field.Len()
	fromRow, _, toRow, _ := input.GetCursor()
	cursorRow := toRow
	if fromRow > cursorRow {
		cursorRow = fromRow
	}
	if cursorRow+1 > lineCount {
		lineCount = cursorRow + 1
	}
	return lineCount
}

func (a *App) shouldInsertInputNewline(ev *tcell.EventKey) bool {
	if a == nil || ev == nil {
		return false
	}
	if ev.Key() == tcell.KeyEnter && ev.Modifiers()&(tcell.ModAlt|tcell.ModShift) != 0 {
		return true
	}
	if ev.Key() != tcell.KeyRune {
		return false
	}
	if ev.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != (tcell.ModAlt | tcell.ModCtrl) {
		return false
	}
	switch ev.Rune() {
	case 'm', 'M', 'j', 'J':
		return true
	default:
		return false
	}
}

func (a *App) insertInputNewline() {
	if a == nil || a.input == nil {
		return
	}
	_, start, end := a.input.GetSelection()
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if a.inputBuf != nil && a.inputBuf.HasPlaceholder() {
		a.inputBuf.ReplaceRange(start, end, "\n")
		a.setInputFromBuffer()
		a.refreshInputHeight()
		a.refreshInputHints()
		return
	}
	a.input.Replace(start, end, "\n")
	a.syncInputBufferFromVisibleText()
	a.refreshInputHeight()
	a.refreshInputHints()
}

func (a *App) cmdlogAtBottom() bool {
	if a == nil || len(a.cmdlogRowToItem) == 0 {
		return true
	}
	row, _ := a.cmdlogView.GetSelection()
	return row >= len(a.cmdlogRowToItem)-1
}

func (a *App) moveCmdlogSelection(delta int) {
	if a == nil || a.cmdlogView == nil || len(a.cmdlogRowToItem) == 0 || delta == 0 {
		return
	}
	row, _ := a.cmdlogView.GetSelection()
	if row < 0 {
		row = len(a.cmdlogRowToItem) - 1
	}
	row += delta
	if row < 0 {
		row = 0
	}
	last := len(a.cmdlogRowToItem) - 1
	if row > last {
		row = last
	}
	a.cmdlogView.Select(row, 0)
}

func (a *App) openCreateSessionDialog() {
	if a == nil || a.ctrl == nil {
		return
	}
	providerOptions, providerModels := a.providerChoices()
	providerState := newProviderDropDownState(providerOptions, "")
	closeDialog := func() {
		a.pages.RemovePage("create-session")
		if a.currentSelectedSession() != 0 {
			a.focusInputFromLog()
			return
		}
		a.ui.SetFocus(a.sessions)
	}
	roleDrop := tview.NewDropDown().
		SetLabel("Role: ").
		SetOptions([]string{session.RoleWorker.String(), session.RoleReviewer.String(), session.RoleSupervisor.String()}, nil)
	roleDrop.SetCurrentOption(0)
	var providerDrop *tview.DropDown
	openProviderEditor := func() {}
	syncingProviderDrop := false
	providerOptionSelected := func(option string, _ int) {
		if syncingProviderDrop {
			return
		}
		if option != providerEditOption {
			if providerState.hasValidSelection(option) {
				providerState.selected = option
				syncingProviderDrop = true
				providerDrop.SetCurrentOption(providerState.selectedIndex())
				syncingProviderDrop = false
			}
			return
		}
		openProviderEditor()
	}
	providerDrop = tview.NewDropDown().
		SetLabel("Provider: ").
		SetOptions(providerState.display, providerOptionSelected)
	providerDrop.SetFieldTextColor(tcell.ColorWhite)
	providerDrop.SetListStyles(
		tcell.StyleDefault.Foreground(tcell.ColorWhite),
		tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(tcell.Color237),
	)
	providerDrop.SetUseStyleTags(false)
	providerDrop.SetTextOptions("", "", "", "", "(empty)")
	applyProviderState := func() {
		syncingProviderDrop = true
		providerDrop.SetOptions(providerState.display, providerOptionSelected)
		providerDrop.SetCurrentOption(providerState.selectedIndex())
		syncingProviderDrop = false
	}
	applyProviderState()
	openProviderEditor = func() {
		previousProvider := providerState.selectedOrDefault()
		providerState.selected = previousProvider
		applyProviderState()
		refreshCreateSessionProviders := func(selected string) {
			options, models := a.providerChoices()
			providerOptions = options
			providerModels = models
			preferred := selected
			if selected == "default" {
				preferred = previousProvider
			}
			providerState = newProviderDropDownState(providerOptions, preferred)
			providerState.selected = providerState.fallbackSelection(preferred)
			applyProviderState()
			a.ui.SetFocus(providerDrop)
		}
		a.openProviderManagerDialog(func(selected string, selectedModel string) {
			_ = selectedModel
			refreshCreateSessionProviders(selected)
		})
	}
	providerDrop.SetDoneFunc(func(key tcell.Key) {
		if key != tcell.KeyEnter {
			return
		}
		index, _ := providerDrop.GetCurrentOption()
		if providerState.optionAt(index) != providerEditOption {
			return
		}
		providerState.selected = providerState.selectedOrDefault()
		applyProviderState()
		openProviderEditor()
	})
	form := tview.NewForm().
		AddFormItem(roleDrop).
		AddFormItem(providerDrop)
	form.AddButton("Create", func() {
		roleIndex, _ := roleDrop.GetCurrentOption()
		role := []session.Role{session.RoleWorker, session.RoleReviewer, session.RoleSupervisor}[roleIndex]
		index, _ := providerDrop.GetCurrentOption()
		if providerState.optionAt(index) == providerEditOption {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "create session failed: select a valid provider"})
			providerState.selected = providerState.selectedOrDefault()
			applyProviderState()
			a.ui.SetFocus(providerDrop)
			return
		}
		providerName := providerState.selectedOrDefault()
		if !providerState.hasValidSelection(providerName) {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "create session failed: select a valid provider"})
			providerState.selected = providerState.fallbackSelection(providerName)
			applyProviderState()
			a.ui.SetFocus(providerDrop)
			return
		}
		providerModel := providerModels[providerName]
		if a.createSessionAndSelect(context.Background(), role, providerName, providerModel) != nil {
			return
		}
		closeDialog()
	})
	form.AddButton("Cancel", func() {
		closeDialog()
	})
	form.SetBorder(true).SetTitle("Create session").SetTitleAlign(tview.AlignLeft)
	form.SetCancelFunc(closeDialog)
	form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		if providerDrop.IsOpen() || roleDrop.IsOpen() {
			switch ev.Key() {
			case tcell.KeyLeft, tcell.KeyRight:
				return nil
			default:
				return ev
			}
		}
		return mapDialogArrowKeyToFocusCycle(ev)
	})
	form.SetFocus(0)
	modal := centeredPrimitive(form, 60, 10)
	a.pages.AddPage("create-session", modal, true, true)
	a.ui.SetFocus(form)
}

const providerEditOption = "[edit]"
const providerFieldErrorColor = tcell.ColorDarkRed

var providerTypeOptions = []string{"OpenAI", "DeepSeek", "Human"}

type providerDropDownState struct {
	realOptions []string
	display     []string
	selected    string
}

func newProviderDropDownState(options []string, preferred string) providerDropDownState {
	state := providerDropDownState{
		realOptions: make([]string, 0, len(options)),
		selected:    strings.TrimSpace(preferred),
	}
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" || option == providerEditOption {
			continue
		}
		state.realOptions = append(state.realOptions, option)
	}
	if len(state.realOptions) == 0 {
		state.display = []string{providerEditOption}
		state.selected = ""
		return state
	}
	state.display = append(state.display, state.realOptions...)
	state.display = append(state.display, providerEditOption)
	valid := false
	for _, option := range state.realOptions {
		if option == state.selected {
			valid = true
			break
		}
	}
	if !valid {
		state.selected = state.realOptions[0]
	}
	return state
}

func (s providerDropDownState) hasRealOptions() bool {
	return len(s.realOptions) > 0
}

func (s providerDropDownState) hasValidSelection(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == providerEditOption {
		return false
	}
	for _, option := range s.realOptions {
		if option == name {
			return true
		}
	}
	return false
}

func (s providerDropDownState) selectedIndex() int {
	for i, option := range s.display {
		if option == s.selected {
			return i
		}
	}
	return -1
}

func (s providerDropDownState) fallbackSelection(previous string) string {
	previous = strings.TrimSpace(previous)
	if s.hasValidSelection(previous) {
		return previous
	}
	if len(s.realOptions) == 0 {
		return ""
	}
	return s.realOptions[0]
}

func (s providerDropDownState) selectedOrDefault() string {
	if s.hasValidSelection(s.selected) {
		return s.selected
	}
	return s.fallbackSelection("")
}

func (s providerDropDownState) optionAt(index int) string {
	if index < 0 || index >= len(s.display) {
		return ""
	}
	return s.display[index]
}

func (a *App) providerChoices() ([]string, map[string]string) {
	options := []string{}
	models := map[string]string{}
	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "load providers failed: " + err.Error()})
		options = append(options, providerEditOption)
		return options, models
	}
	for _, provider := range providers {
		if strings.TrimSpace(provider.Name) == "" {
			continue
		}
		options = append(options, provider.Name)
		models[provider.Name] = provider.Model
	}
	options = append(options, providerEditOption)
	return options, models
}

func (a *App) openProviderManagerDialog(onSaved func(selected string, selectedModel string)) {
	if a == nil || a.pages == nil {
		return
	}
	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "load providers failed: " + err.Error()})
		return
	}
	selected := 0
	list := tview.NewList()
	list.SetBorder(true).SetTitle("Providers")
	list.ShowSecondaryText(true)
	nameField := tview.NewInputField().SetLabel("Name: ")
	modelField := tview.NewInputField().SetLabel("Model: ")
	baseURLField := tview.NewInputField().SetLabel("Base URL: ")
	apiKeyField := tview.NewInputField().SetLabel("API Key: ")
	typeField := tview.NewDropDown().SetLabel("Type: ").SetOptions(providerTypeOptions, nil)
	typeField.SetFieldTextColor(tcell.ColorWhite)
	typeField.SetListStyles(
		tcell.StyleDefault.Foreground(tcell.ColorWhite),
		tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(tcell.Color237),
	)
	apiKeyField.SetMaskCharacter('*')
	var form *tview.Form
	fieldErrors := map[string]string{}
	var (
		applyFieldErrorState     func()
		applyFieldErrorText      func()
		refreshList              func()
		persistProviders         func() error
		collectForm              func() noxconfig.ProviderConfig
		saveCurrentProvider      func()
		resetCurrentProvider     func()
		moveCurrentProviderToTop func()
		deleteCurrentProvider    func()
		setFieldError            func(key string, message string)
		loadIntoForm             func(idx int)
	)
	const (
		providerManagerNameIndex = iota
		providerManagerTypeIndex
		providerManagerModelIndex
		providerManagerBaseURLIndex
		providerManagerAPIKeyIndex
		providerManagerSaveButtonIndex
		providerManagerResetButtonIndex
		providerManagerDeleteButtonIndex
	)
	focusProviderManagerIndex := func(index int) {
		if form == nil {
			return
		}
		form.SetFocus(index)
		a.ui.SetFocus(form)
	}
	moveProviderManagerFocus := func(current int, delta int) {
		target := current
		if delta > 0 {
			target = providerManagerNextFormIndex(current)
		} else if delta < 0 {
			target = providerManagerPrevFormIndex(current)
		}
		focusProviderManagerIndex(target)
	}
	saveCurrentProvider = func() {
		item := collectForm()
		fieldErrors = validateProviderForm(item)
		if len(fieldErrors) > 0 {
			applyFieldErrorState()
			applyFieldErrorText()
			return
		}
		for idx, provider := range providers {
			if idx != selected && provider.Name == item.Name {
				fieldErrors = map[string]string{}
				setFieldError("name", "duplicate provider name")
				focusProviderManagerIndex(providerManagerNameIndex)
				return
			}
		}
		fieldErrors = map[string]string{}
		applyFieldErrorState()
		applyFieldErrorText()
		if len(providers) == 0 || selected < 0 || selected >= len(providers) {
			providers = append(providers, item)
			selected = len(providers) - 1
		} else {
			providers[selected] = item
		}
		refreshList()
		list.SetCurrentItem(selected + 1)
		if err := persistProviders(); err != nil {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "save providers failed: " + err.Error()})
			return
		}
		if loadIntoForm != nil {
			loadIntoForm(selected)
		}
		focusProviderManagerIndex(providerManagerSaveButtonIndex)
	}
	resetCurrentProvider = func() {
		fieldErrors = map[string]string{}
		applyFieldErrorState()
		applyFieldErrorText()
		if len(providers) == 0 || selected < 0 || selected >= len(providers) {
			nameField.SetText("")
			typeField.SetCurrentOption(-1)
			modelField.SetText("")
			baseURLField.SetText("")
			apiKeyField.SetText("")
			focusProviderManagerIndex(providerManagerNameIndex)
			return
		}
		if loadIntoForm != nil {
			loadIntoForm(selected)
		}
		focusProviderManagerIndex(providerManagerSaveButtonIndex + 1)
	}
	deleteCurrentProvider = func() {
		if len(providers) == 0 || selected < 0 || selected >= len(providers) {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "delete provider failed: no provider selected"})
			focusProviderManagerIndex(providerManagerDeleteButtonIndex)
			return
		}
		providers = append(providers[:selected], providers[selected+1:]...)
		fieldErrors = map[string]string{}
		applyFieldErrorState()
		if selected >= len(providers) && len(providers) > 0 {
			selected = len(providers) - 1
		}
		refreshList()
		if len(providers) > 0 {
			list.SetCurrentItem(selected + 1)
		} else {
			list.SetCurrentItem(0)
			selected = 0
		}
		if err := persistProviders(); err != nil {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "save providers failed: " + err.Error()})
			return
		}
		if len(providers) > 0 && loadIntoForm != nil {
			loadIntoForm(selected)
			focusProviderManagerIndex(providerManagerNameIndex)
		}
	}
	moveCurrentProviderToTop = func() {
		if len(providers) == 0 || selected < 0 || selected >= len(providers) {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "move provider failed: no provider selected"})
			focusProviderManagerIndex(providerManagerSaveButtonIndex + 1)
			return
		}
		if selected == 0 {
			focusProviderManagerIndex(providerManagerSaveButtonIndex + 1)
			return
		}
		current := providers[selected]
		copy(providers[1:selected+1], providers[0:selected])
		providers[0] = current
		selected = 0
		fieldErrors = map[string]string{}
		applyFieldErrorState()
		applyFieldErrorText()
		refreshList()
		list.SetCurrentItem(1)
		if loadIntoForm != nil {
			loadIntoForm(selected)
		}
		if err := persistProviders(); err != nil {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "save providers failed: " + err.Error()})
			return
		}
		focusProviderManagerIndex(providerManagerSaveButtonIndex + 1)
	}

	setInputFieldErrorState := func(field *tview.InputField, hasError bool) {
		color := tcell.ColorBlack
		if hasError {
			color = providerFieldErrorColor
		}
		field.SetFieldBackgroundColor(color)
	}
	setDropDownErrorState := func(field *tview.DropDown, hasError bool) {
		color := tcell.ColorBlack
		if hasError {
			color = providerFieldErrorColor
		}
		field.SetFieldBackgroundColor(color)
	}
	applyFieldErrorState = func() {
		setInputFieldErrorState(nameField, fieldErrors["name"] != "")
		setDropDownErrorState(typeField, fieldErrors["type"] != "")
		setInputFieldErrorState(modelField, fieldErrors["model"] != "")
		setInputFieldErrorState(baseURLField, fieldErrors["base_url"] != "")
		setInputFieldErrorState(apiKeyField, fieldErrors["api_key"] != "")
	}
	providerFieldPlaceholder := func(key string) string {
		if msg := strings.TrimSpace(fieldErrors[key]); msg != "" {
			return msg
		}
		return ""
	}
	providerFieldPlaceholderStyle := func(key string) tcell.Style {
		if strings.TrimSpace(fieldErrors[key]) != "" {
			return tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(providerFieldErrorColor)
		}
		return tcell.StyleDefault.Foreground(tcell.ColorGray)
	}
	applyFieldErrorText = func() {
		typeLabel := "Type:"
		if msg := strings.TrimSpace(fieldErrors["type"]); msg != "" {
			typeLabel = "Type: [red]" + msg + "[-]"
		}
		typeField.SetLabel(typeLabel)
		nameField.SetPlaceholder(providerFieldPlaceholder("name"))
		nameField.SetPlaceholderStyle(providerFieldPlaceholderStyle("name"))
		modelField.SetPlaceholder(providerFieldPlaceholder("model"))
		modelField.SetPlaceholderStyle(providerFieldPlaceholderStyle("model"))
		baseURLField.SetPlaceholder(providerFieldPlaceholder("base_url"))
		baseURLField.SetPlaceholderStyle(providerFieldPlaceholderStyle("base_url"))
		apiKeyField.SetPlaceholder(providerFieldPlaceholder("api_key"))
		apiKeyField.SetPlaceholderStyle(providerFieldPlaceholderStyle("api_key"))
	}
	setFieldError = func(key string, message string) {
		fieldErrors[key] = strings.TrimSpace(message)
		applyFieldErrorState()
		applyFieldErrorText()
	}
	clearFieldError := func(key string) {
		delete(fieldErrors, key)
		applyFieldErrorState()
		applyFieldErrorText()
	}
	nameField.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerDeleteButtonIndex)
		}
	})
	nameField.SetChangedFunc(func(_ string) {
		clearFieldError("name")
	})
	nameField.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyTAB:
			focusProviderManagerIndex(providerManagerTypeIndex)
			return nil
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerDeleteButtonIndex)
			return nil
		case tcell.KeyDown:
			moveProviderManagerFocus(providerManagerNameIndex, 1)
			return nil
		case tcell.KeyUp:
			moveProviderManagerFocus(providerManagerNameIndex, -1)
			return nil
		default:
			return ev
		}
	})
	typeField.SetSelectedFunc(func(_ string, _ int) {
		clearFieldError("type")
	})
	typeField.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		if typeField.IsOpen() {
			return ev
		}
		switch ev.Key() {
		case tcell.KeyDown:
			moveProviderManagerFocus(providerManagerTypeIndex, 1)
			return nil
		case tcell.KeyUp:
			moveProviderManagerFocus(providerManagerTypeIndex, -1)
			return nil
		default:
			return ev
		}
	})
	typeField.SetDoneFunc(func(key tcell.Key) {
		if typeField.IsOpen() {
			return
		}
		switch key {
		case tcell.KeyEnter, tcell.KeyTAB:
			focusProviderManagerIndex(providerManagerModelIndex)
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerNameIndex)
		case tcell.KeyDown:
			moveProviderManagerFocus(providerManagerTypeIndex, 1)
		case tcell.KeyUp:
			moveProviderManagerFocus(providerManagerTypeIndex, -1)
		}
	})
	modelField.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerTypeIndex)
		}
	})
	modelField.SetChangedFunc(func(_ string) {
		clearFieldError("model")
	})
	modelField.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyTAB:
			focusProviderManagerIndex(providerManagerBaseURLIndex)
			return nil
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerTypeIndex)
			return nil
		case tcell.KeyDown:
			moveProviderManagerFocus(providerManagerModelIndex, 1)
			return nil
		case tcell.KeyUp:
			moveProviderManagerFocus(providerManagerModelIndex, -1)
			return nil
		default:
			return ev
		}
	})
	baseURLField.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerModelIndex)
		}
	})
	baseURLField.SetChangedFunc(func(_ string) {
		clearFieldError("base_url")
	})
	baseURLField.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyTAB:
			focusProviderManagerIndex(providerManagerAPIKeyIndex)
			return nil
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerModelIndex)
			return nil
		case tcell.KeyDown:
			moveProviderManagerFocus(providerManagerBaseURLIndex, 1)
			return nil
		case tcell.KeyUp:
			moveProviderManagerFocus(providerManagerBaseURLIndex, -1)
			return nil
		default:
			return ev
		}
	})
	apiKeyField.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerBaseURLIndex)
		}
	})
	apiKeyField.SetChangedFunc(func(_ string) {
		clearFieldError("api_key")
	})
	apiKeyField.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyTAB:
			focusProviderManagerIndex(providerManagerSaveButtonIndex)
			return nil
		case tcell.KeyBacktab:
			focusProviderManagerIndex(providerManagerBaseURLIndex)
			return nil
		case tcell.KeyDown:
			moveProviderManagerFocus(providerManagerAPIKeyIndex, 1)
			return nil
		case tcell.KeyUp:
			moveProviderManagerFocus(providerManagerAPIKeyIndex, -1)
			return nil
		default:
			return ev
		}
	})

	loadIntoForm = func(idx int) {
		fieldErrors = map[string]string{}
		applyFieldErrorState()
		applyFieldErrorText()
		if len(providers) == 0 || idx < 0 || idx >= len(providers) {
			nameField.SetText("")
			typeField.SetCurrentOption(-1)
			modelField.SetText("")
			baseURLField.SetText("")
			apiKeyField.SetText("")
			return
		}
		selected = idx
		item := providers[idx]
		nameField.SetText(item.Name)
		typeIndex := providerTypeOptionIndex(item.Type)
		typeField.SetCurrentOption(typeIndex)
		modelField.SetText(item.Model)
		baseURLField.SetText(item.BaseURL)
		apiKeyField.SetText(item.APIKey)
	}
	refreshList = func() {
		list.Clear()
		list.AddItem("+ add", "", 0, func() {
			providers = append(providers, noxconfig.ProviderConfig{})
			selected = len(providers) - 1
			refreshList()
			list.SetCurrentItem(selected + 1)
			a.ui.SetFocus(nameField)
		})
		for idx, provider := range providers {
			title := provider.Name
			if strings.TrimSpace(title) == "" {
				title = "(unnamed)"
			}
			secondary := provider.Type
			if strings.TrimSpace(provider.Model) != "" {
				secondary = secondary + " / " + provider.Model
			}
			current := idx
			list.AddItem(title, secondary, 0, func() {
				loadIntoForm(current)
			})
		}
		if selected >= len(providers) && len(providers) > 0 {
			selected = len(providers) - 1
		}
		loadIntoForm(selected)
	}
	notifyProviderManagerClosed := func() {
		if onSaved == nil {
			return
		}
		chosen := "default"
		chosenModel := ""
		if len(providers) > 0 && selected >= 0 && selected < len(providers) {
			item := providers[selected].Normalize()
			chosen = item.Name
			chosenModel = item.Model
		}
		onSaved(chosen, chosenModel)
	}
	closeDialog := func() {
		notifyProviderManagerClosed()
		a.pages.RemovePage("provider-manager")
		a.pages.ShowPage("create-session")
		if a.pages.HasPage("create-session") {
			page, primitive := a.pages.GetFrontPage()
			_ = page
			if primitive != nil {
				a.ui.SetFocus(primitive)
			}
		}
	}
	persistProviders = func() error {
		normalized := make([]noxconfig.ProviderConfig, 0, len(providers))
		for _, provider := range providers {
			normalized = append(normalized, provider.Normalize())
		}
		if err := noxconfig.SaveUserProviders(normalized); err != nil {
			return err
		}
		if a.ctrl != nil {
			if err := a.ctrl.SyncProviders(); err != nil {
				return err
			}
		}
		return nil
	}
	collectForm = func() noxconfig.ProviderConfig {
		_, providerType := typeField.GetCurrentOption()
		return noxconfig.ProviderConfig{
			Name:    nameField.GetText(),
			Type:    providerType,
			Model:   modelField.GetText(),
			BaseURL: baseURLField.GetText(),
			APIKey:  apiKeyField.GetText(),
		}.Normalize()
	}

	list.SetChangedFunc(func(index int, _, _ string, _ rune) {
		if index == 0 {
			fieldErrors = map[string]string{}
			applyFieldErrorState()
			applyFieldErrorText()
			nameField.SetText("")
			typeField.SetCurrentOption(-1)
			modelField.SetText("")
			baseURLField.SetText("")
			apiKeyField.SetText("")
			return
		}
		idx := index - 1
		if idx >= 0 && idx < len(providers) {
			loadIntoForm(idx)
		}
	})
	focusProviderFormStart := func() {
		focusProviderManagerIndex(providerManagerNameIndex)
	}
	list.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		if index == 0 {
			providers = append(providers, noxconfig.ProviderConfig{})
			selected = len(providers) - 1
			refreshList()
			list.SetCurrentItem(selected + 1)
			focusProviderFormStart()
			return
		}
		idx := index - 1
		if idx >= 0 && idx < len(providers) {
			loadIntoForm(idx)
			focusProviderFormStart()
		}
	})
	list.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEsc:
			closeDialog()
			return nil
		case tcell.KeyTAB:
			index := list.GetCurrentItem()
			if index == 0 {
				providers = append(providers, noxconfig.ProviderConfig{})
				selected = len(providers) - 1
				refreshList()
				list.SetCurrentItem(selected + 1)
			} else {
				idx := index - 1
				if idx >= 0 && idx < len(providers) {
					loadIntoForm(idx)
				}
			}
			a.ui.SetFocus(form)
			focusProviderFormStart()
			return nil
		case tcell.KeyEnter:
			index := list.GetCurrentItem()
			if index == 0 {
				providers = append(providers, noxconfig.ProviderConfig{})
				selected = len(providers) - 1
				refreshList()
				list.SetCurrentItem(selected + 1)
			} else {
				idx := index - 1
				if idx >= 0 && idx < len(providers) {
					loadIntoForm(idx)
				}
			}
			focusProviderFormStart()
			return nil
		default:
			return ev
		}
	})

	form = tview.NewForm().
		AddFormItem(nameField).
		AddFormItem(typeField).
		AddFormItem(modelField).
		AddFormItem(baseURLField).
		AddFormItem(apiKeyField)
	form.AddButton("Save", func() {
		saveCurrentProvider()
	})
	form.AddButton("Reset", func() {
		resetCurrentProvider()
	})
	form.AddButton("Top", func() {
		moveCurrentProviderToTop()
	})
	form.AddButton("Delete", func() {
		deleteCurrentProvider()
	})
	form.SetButtonActivatedStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(tcell.Color237))
	form.SetButtonStyle(tcell.StyleDefault.Foreground(tcell.ColorWhite))
	buttonCount := form.GetButtonCount()
	for i := 0; i < buttonCount; i++ {
		button := form.GetButton(i)
		if button == nil {
			continue
		}
		current := i
		button.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
			if ev == nil {
				return nil
			}
			currentFormIndex := form.GetFormItemCount() + current
			switch ev.Key() {
			case tcell.KeyTAB, tcell.KeyRight:
				moveProviderManagerFocus(currentFormIndex, 1)
				return nil
			case tcell.KeyBacktab, tcell.KeyLeft:
				moveProviderManagerFocus(currentFormIndex, -1)
				return nil
			case tcell.KeyDown:
				moveProviderManagerFocus(currentFormIndex, 1)
				return nil
			case tcell.KeyUp:
				moveProviderManagerFocus(currentFormIndex, -1)
				return nil
			case tcell.KeyEnter:
				switch current {
				case 0:
					saveCurrentProvider()
				case 1:
					resetCurrentProvider()
				case 2:
					moveCurrentProviderToTop()
				case 3:
					deleteCurrentProvider()
				}
				return nil
			case tcell.KeyEsc:
				closeDialog()
				return nil
			default:
				return ev
			}
		})
	}
	form.SetBorder(true).SetTitle("Edit providers").SetTitleAlign(tview.AlignLeft)
	form.SetCancelFunc(closeDialog)
	form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev == nil {
			return nil
		}
		if typeField.IsOpen() {
			return ev
		}
		switch ev.Key() {
		case tcell.KeyEsc:
			closeDialog()
			return nil
		case tcell.KeyTAB:
			a.ui.SetFocus(list)
			return nil
		case tcell.KeyDown:
			index, _ := form.GetFocusedItemIndex()
			if index >= 0 {
				moveProviderManagerFocus(index, 1)
				return nil
			}
		case tcell.KeyUp:
			index, _ := form.GetFocusedItemIndex()
			if index >= 0 {
				moveProviderManagerFocus(index, -1)
				return nil
			}
		}
		return ev
	})
	form.SetFocus(0)
	refreshList()
	if len(providers) > 0 {
		list.SetCurrentItem(selected + 1)
	} else {
		list.SetCurrentItem(0)
	}
	layout := tview.NewFlex().
		AddItem(list, 0, 2, true).
		AddItem(form, 0, 3, false)
	layout.SetBorder(true).SetTitle("Provider manager")
	modal := centeredPrimitive(layout, 100, 18)
	a.pages.HidePage("create-session")
	a.pages.AddPage("provider-manager", modal, true, true)
	a.ui.SetFocus(list)
}

func providerTypeOptionIndex(value string) int {
	normalized := normalizeProviderType(value)
	for i, option := range providerTypeOptions {
		if normalizeProviderType(option) == normalized {
			return i
		}
	}
	return -1
}

func normalizeProviderType(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func validateProviderForm(item noxconfig.ProviderConfig) map[string]string {
	item = item.Normalize()
	fieldErrors := map[string]string{}
	if item.Name == "" {
		fieldErrors["name"] = "required"
	}
	if item.Type == "" {
		fieldErrors["type"] = "required"
	}
	switch normalizeProviderType(item.Type) {
	case "":
		return fieldErrors
	case "human":
		if item.Model == "" {
			item.Model = "human"
		}
	default:
		if item.Model == "" {
			fieldErrors["model"] = "required"
		}
		if item.BaseURL == "" {
			fieldErrors["base_url"] = "required"
		}
		if item.APIKey == "" {
			fieldErrors["api_key"] = "required"
		}
	case "mock":
		if item.Model == "" {
			fieldErrors["model"] = "required"
		}
		if item.BaseURL == "" {
			fieldErrors["base_url"] = "required"
		}
		if item.APIKey == "" {
			fieldErrors["api_key"] = "required"
		}
	}
	return fieldErrors
}

func normalizeProviderForm(item noxconfig.ProviderConfig) noxconfig.ProviderConfig {
	item = item.Normalize()
	if normalizeProviderType(item.Type) == "human" && item.Model == "" {
		item.Model = "human"
	}
	return item
}

func firstProviderFormError(fieldErrors map[string]string) string {
	for _, key := range []string{"name", "type", "model", "api_key", "base_url"} {
		if msg := strings.TrimSpace(fieldErrors[key]); msg != "" {
			return msg
		}
	}
	return "provider form is invalid"
}

func providerManagerNextFormIndex(current int) int {
	switch current {
	case 0:
		return 1
	case 1:
		return 2
	case 2:
		return 3
	case 3:
		return 4
	case 4:
		return 5
	case 5:
		return 6
	case 6:
		return 7
	case 7:
		return 8
	default:
		return 0
	}
}

func providerManagerPrevFormIndex(current int) int {
	switch current {
	case 0:
		return 8
	case 1:
		return 0
	case 2:
		return 1
	case 3:
		return 2
	case 4:
		return 3
	case 5:
		return 4
	case 6:
		return 5
	case 7:
		return 6
	case 8:
		return 7
	default:
		return 0
	}
}

func (a *App) createSessionAndSelect(ctx context.Context, role session.Role, providerName string, model string) error {
	if strings.TrimSpace(providerName) == "" || strings.TrimSpace(providerName) == providerEditOption {
		providerName = ""
		model = ""
	}
	sid, err := a.ctrl.CreateSession(ctx, "", role, providerName, model)
	if err != nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "create session failed: " + err.Error()})
		return err
	}
	if !a.syncProjectionFromControllerOverview() && a.proj != nil {
		a.proj.ApplyLocalSessionCreate(session.Session{
			ID:      sid,
			Role:    role.Normalize(),
			Status:  session.StatusPending,
			Summary: "",
		})
	}
	a.pendingSelectedSession = sid
	a.setSelectedSession(sid)
	a.bindSelectedSessionLiveStream()
	a.refreshLeft()
	a.refreshCmdLogView()
	a.refreshRight()
	a.focusInputFromLog()
	return nil
}

func (a *App) seedProjectionFromOverview(overview *session.Overview) {
	if a == nil || a.proj == nil {
		return
	}
	a.proj.SeedOverview(overview)
	if a.selectedSession == 0 {
		a.selectedSession = a.proj.SelectedSession()
	}
}

func (a *App) syncProjectionFromControllerOverview() bool {
	if a == nil || a.ctrl == nil {
		return false
	}
	src, ok := a.ctrl.(overviewSource)
	if !ok {
		return false
	}
	overview := src.Overview()
	if overview == nil {
		return false
	}
	a.seedProjectionFromOverview(overview)
	return true
}

func (a *App) shouldSyncProjectionFromOverviewForEvent(evt event.Event) bool {
	if a == nil {
		return false
	}
	switch evt.Type {
	case event.TypeSessionCreated, event.TypeSessionDeleted, event.TypePatchApplied:
		return true
	default:
		return false
	}
}

func (a *App) loadSelectedSessionHistory(sid session.ID) {
	if a == nil || sid == 0 {
		return
	}
	a.proj.SetSessionDataIssue(sid, "")
	src, ok := a.ctrl.(sessionHistoricalEventSource)
	if !ok {
		return
	}
	evts, err := src.SessionHistoricalEvents(sid)
	if err != nil {
		issue := "session data is invalid: " + err.Error()
		a.proj.SetSessionDataIssue(sid, issue)
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: sid, Text: issue})
		a.refreshLeft()
		return
	}
	for _, evt := range evts {
		if !a.proj.ApplyIfNew(evt) {
			continue
		}
		a.appendCmdLogs(a.proj.EventToCmdLogEntries(evt))
	}
	a.syncPendingInputsFromProjection(sid)
}

func (a *App) bindSelectedSessionLiveStream() {
	if a == nil {
		return
	}
	if a.sessionEventUnsub != nil {
		a.sessionEventUnsub()
		a.sessionEventUnsub = nil
	}
	sid := a.currentSelectedSession()
	if sid == 0 {
		return
	}
	src, ok := a.ctrl.(sessionEventSource)
	if !ok {
		a.loadSelectedSessionHistory(sid)
		return
	}
	ch, unsub := src.SubscribeSessionEvents(sid, 128)
	a.sessionEventUnsub = unsub
	a.loadSelectedSessionHistory(sid)
	boundSID := sid
	eventCh := ch
	a.goSafe("session-live-stream", func() {
		for evt := range eventCh {
			a.uiUpdates.EnqueueProjectionEvent(projectionEventUpdate{
				sessionID: boundSID,
				evt:       evt,
			})
		}
	})
}

func (a *App) bindControlLiveStream() {
	if a == nil {
		return
	}
	if a.controlEventUnsub != nil {
		a.controlEventUnsub()
		a.controlEventUnsub = nil
	}
	src, ok := a.ctrl.(controlEventSource)
	if !ok {
		return
	}
	ch, unsub := src.SubscribeControlEvents(128)
	a.controlEventUnsub = unsub
	eventCh := ch
	a.goSafe("control-live-stream", func() {
		for evt := range eventCh {
			a.uiUpdates.EnqueueProjectionEvent(projectionEventUpdate{
				syncOverview: a.shouldSyncProjectionFromOverviewForEvent(evt),
				evt:          evt,
			})
		}
	})
}

func (a *App) applyProjectionEventUpdate(update projectionEventUpdate) bool {
	if a == nil || a.proj == nil {
		return false
	}
	if update.sessionID != 0 && a.currentSelectedSession() != update.sessionID {
		return false
	}
	if update.syncOverview {
		_ = a.syncProjectionFromControllerOverview()
	}
	if !a.proj.ApplyIfNew(update.evt) {
		return false
	}
	a.reconcileSelectedSession()
	if update.sessionID != 0 {
		a.syncPendingInputsFromProjection(update.sessionID)
	}
	logDirty := false
	if text := a.proj.PendingUserMessage(update.evt); text != "" {
		if a.clearPendingInputByText(text) {
			logDirty = true
		}
	}
	if entries := a.proj.EventToCmdLogEntries(update.evt); len(entries) > 0 {
		a.appendCmdLogs(entries)
		logDirty = true
	}
	a.refreshLeft()
	a.refreshRight()
	return logDirty
}

func (a *App) refreshCmdLogView() {
	if a == nil || a.cmdlog == nil || a.cmdlogView == nil {
		return
	}
	prevRow, _ := a.cmdlogView.GetSelection()
	prevItem := a.cmdlogEntryIndexForRow(prevRow)
	prevItemOffset := 0
	if prevRow >= 0 && prevItem >= 0 && prevRow < len(a.cmdlogRowToItem) {
		prevItemOffset = prevRow - a.cmdlogStartRowForItem(prevItem)
		if prevItemOffset < 0 {
			prevItemOffset = 0
		}
	}
	selected := a.currentSelectedSession()
	a.cmdlogItems = filterCmdLogEntriesForSession(a.cmdlog.Snapshot(), selected)
	a.cmdlogRowToItem = a.cmdlogRowToItem[:0]
	a.cmdlogView.Clear()
	_, _, width, _ := a.cmdlogView.GetInnerRect()
	if width <= 0 {
		width = a.cmdlogRenderWidth
	}
	if width <= 0 {
		width = 120
	}
	a.cmdlogRenderWidth = width
	row := 0
	startRows := make([]int, len(a.cmdlogItems))
	for i, entry := range a.cmdlogItems {
		startRows[i] = row
		lines := FormatCmdLogEntryLines(entry, width)
		style := tcell.StyleDefault.Foreground(tcell.ColorWhite)
		if entry.Discarded {
			style = style.Foreground(tcell.ColorGray).Attributes(tcell.AttrStrikeThrough)
		}
		for _, line := range lines {
			a.cmdlogView.SetCell(row, 0, tview.NewTableCell(line).
				SetExpansion(1).
				SetStyle(style))
			a.cmdlogRowToItem = append(a.cmdlogRowToItem, i)
			row++
		}
	}
	for _, pending := range a.pendingInputs {
		if !cmdLogEntryMatchesSession(pending, selected) {
			continue
		}
		lines := FormatCmdLogEntryLines(pending, width)
		style := tcell.StyleDefault.Foreground(tcell.ColorWhite)
		if pending.Discarded {
			style = style.Foreground(tcell.ColorGray).Attributes(tcell.AttrStrikeThrough)
		}
		for _, line := range lines {
			a.cmdlogView.SetCell(row, 0, tview.NewTableCell(line).
				SetExpansion(1).
				SetStyle(style))
			a.cmdlogRowToItem = append(a.cmdlogRowToItem, -1)
			row++
		}
	}
	if len(a.cmdlogRowToItem) == 0 {
		return
	}
	switch {
	case a.cmdlogFollowTail:
		a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
	case prevItem >= 0 && prevItem < len(startRows):
		row := startRows[prevItem] + prevItemOffset
		nextStart := len(a.cmdlogRowToItem)
		if prevItem+1 < len(startRows) {
			nextStart = startRows[prevItem+1]
		}
		if row >= nextStart {
			row = nextStart - 1
		}
		if row < startRows[prevItem] {
			row = startRows[prevItem]
		}
		a.cmdlogView.Select(row, 0)
	case prevRow >= 0 && prevRow < len(a.cmdlogRowToItem):
		a.cmdlogView.Select(prevRow, 0)
	default:
		a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
	}
}

func (a *App) cmdlogStartRowForItem(item int) int {
	if a == nil || item < 0 || item >= len(a.cmdlogItems) {
		return -1
	}
	for row, rowItem := range a.cmdlogRowToItem {
		if rowItem == item {
			return row
		}
	}
	return -1
}

func (a *App) tryAppendCmdLogViewEntry(entry CmdLogEntry, result CmdLogAppendResult) bool {
	if a == nil || a.cmdlogView == nil {
		return false
	}
	selected := a.currentSelectedSession()
	if !cmdLogEntryMatchesSession(entry, selected) {
		return false
	}
	if result.Replaced || result.Evicted {
		return false
	}
	for _, pending := range a.pendingInputs {
		if cmdLogEntryMatchesSession(pending, selected) {
			return false
		}
	}
	if result.Index != len(a.cmdlogItems) {
		return false
	}
	_, _, width, _ := a.cmdlogView.GetInnerRect()
	if width <= 0 {
		width = a.cmdlogRenderWidth
	}
	if width <= 0 {
		return false
	}
	lines := FormatCmdLogEntryLines(entry, width)
	row := len(a.cmdlogRowToItem)
	style := tcell.StyleDefault.Foreground(tcell.ColorWhite)
	if entry.Discarded {
		style = style.Foreground(tcell.ColorGray).Attributes(tcell.AttrStrikeThrough)
	}
	for _, line := range lines {
		a.cmdlogView.SetCell(row, 0, tview.NewTableCell(line).
			SetExpansion(1).
			SetStyle(style))
		a.cmdlogRowToItem = append(a.cmdlogRowToItem, result.Index)
		row++
	}
	a.cmdlogItems = append(a.cmdlogItems, entry)
	if a.cmdlogFollowTail && len(a.cmdlogRowToItem) > 0 {
		a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
	}
	return true
}

func (a *App) shouldQueuePendingInput(cmd Command) bool {
	if a == nil || a.proj == nil || cmd.Kind != CmdSAY || cmd.SID == 0 {
		return false
	}
	status := a.proj.SnapshotAgentStatus(cmd.SID)
	return status.State == "working"
}

func (a *App) setPendingInput(cmd Command) {
	if a == nil {
		return
	}
	text := strings.TrimSpace(cmd.Text)
	if text == "" {
		a.refreshCmdLogView()
		return
	}
	a.pendingInputs = append(a.pendingInputs, a.sanitizeCmdLogEntryForDisplay(CmdLogEntry{
		Kind: CmdLogPending,
		SID:  cmd.SID,
		Text: text,
	}))
	a.refreshCmdLogView()
}

func (a *App) syncPendingInputsFromProjection(sid session.ID) {
	if a == nil || a.proj == nil || sid == 0 {
		return
	}
	items := a.proj.SnapshotPendingUserMessages(sid)
	filtered := a.pendingInputs[:0]
	for _, entry := range a.pendingInputs {
		if entry.SID != sid {
			filtered = append(filtered, entry)
		}
	}
	a.pendingInputs = filtered
	for _, msg := range items {
		msg = strings.TrimSpace(msg)
		if msg == "" {
			continue
		}
		a.pendingInputs = append(a.pendingInputs, a.sanitizeCmdLogEntryForDisplay(CmdLogEntry{
			Kind: CmdLogPending,
			SID:  sid,
			Text: msg,
		}))
	}
}

func (a *App) clearPendingInputByText(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || len(a.pendingInputs) == 0 {
		return false
	}
	for i, entry := range a.pendingInputs {
		if strings.TrimSpace(entry.Text) != text {
			continue
		}
		a.pendingInputs = append(a.pendingInputs[:i], a.pendingInputs[i+1:]...)
		return true
	}
	return false
}

func filterCmdLogEntriesForSession(entries []CmdLogEntry, selected session.ID) []CmdLogEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make([]CmdLogEntry, 0, len(entries))
	for _, entry := range entries {
		if cmdLogEntryMatchesSession(entry, selected) {
			out = append(out, entry)
		}
	}
	return out
}

func cmdLogEntryMatchesSession(entry CmdLogEntry, selected session.ID) bool {
	if selected == 0 {
		return entry.SID == 0
	}
	return entry.SID == selected && entry.SID != 0
}

func (a *App) openCmdLogPreview(index int) {
	if a == nil || a.pages == nil || a.ui == nil || index < 0 || index >= len(a.cmdlogItems) {
		return
	}
	entry := a.cmdlogItems[index]
	if !a.cmdLogEntryPreviewable(index) {
		return
	}
	view := tview.NewTextView().SetDynamicColors(true)
	view.SetBorder(true).SetTitle("Detail")
	view.SetScrollable(true)
	view.SetWrap(true)
	view.SetWordWrap(true)
	tabs := buildCmdLogPreviewTabs(entry)
	tabIndex := 0
	currentDisplay := func() string {
		content := strings.TrimSpace(tabs[tabIndex].display)
		if content == "" {
			return "(empty)"
		}
		return content
	}
	currentCopy := func() string {
		content := strings.TrimSpace(tabs[tabIndex].copy)
		if content == "" {
			return "(empty)"
		}
		return content
	}
	render := func(note string) {
		text := sanitizePreviewText(currentDisplay())
		if note != "" {
			text += "\n\n[gray]" + note + "[-]"
		}
		text += fmt.Sprintf("\n\n[gray]C copy current page, Tab switch page, Enter/Esc close[-]\n[gray]Current page: %s[-]", tabs[tabIndex].name)
		view.SetText(text)
		view.SetTitle("Detail - " + tabs[tabIndex].name)
	}
	render("")
	view.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyEsc:
			a.pages.RemovePage("cmdlog-preview")
			a.ui.SetFocus(a.cmdlogView)
			return nil
		case tcell.KeyTAB:
			tabIndex = (tabIndex + 1) % len(tabs)
			render("")
			return nil
		}
		switch ev.Rune() {
		case 'c', 'C':
			if err := clipboard.WriteAll(currentCopy()); err != nil {
				render("copy failed: " + err.Error())
			} else {
				render(strings.ToLower(tabs[tabIndex].name) + " copied")
			}
			return nil
		default:
			return ev
		}
	})
	modal := centeredPrimitive(view, 110, 28)
	a.pages.AddPage("cmdlog-preview", modal, true, true)
	a.ui.SetFocus(view)
}

func (a *App) cmdLogEntryPreviewable(index int) bool {
	if a == nil || index < 0 || index >= len(a.cmdlogItems) {
		return false
	}
	return len(buildCmdLogPreviewTabs(a.cmdlogItems[index])) > 0
}

func buildCmdLogPreviewTabs(entry CmdLogEntry) []cmdLogPreviewTab {
	tabs := make([]cmdLogPreviewTab, 0, 3)
	if body := strings.TrimSpace(cmdLogPreviewBody(entry)); body != "" {
		tabs = append(tabs, cmdLogPreviewTab{
			name:    "Text",
			display: tview.Escape(body),
			copy:    body,
		})
	}
	if detail := strings.TrimSpace(entry.Detail); detail != "" {
		name := "Detail"
		if entry.Kind == CmdLogLLM {
			name = "Meta"
		}
		tabs = append(tabs, cmdLogPreviewTab{
			name:    name,
			display: tview.Escape(detail),
			copy:    detail,
		})
	}
	if prompt := strings.TrimSpace(entry.Prompt); prompt != "" {
		tabs = append(tabs, cmdLogPreviewTab{
			name:    "Prompt",
			display: tview.Escape(prompt),
			copy:    prompt,
		})
	}
	if reply := strings.TrimSpace(entry.Reply); reply != "" {
		display := renderMarkdownForTUIView(reply)
		if entry.Kind == CmdLogLLM {
			display = tview.Escape(reply)
		}
		tabs = append(tabs, cmdLogPreviewTab{
			name:    "Reply",
			display: display,
			copy:    reply,
		})
	}
	return tabs
}

func cmdLogPreviewBody(entry CmdLogEntry) string {
	if body := strings.TrimSpace(entry.Body); body != "" {
		return body
	}
	body := strings.TrimSpace(entry.Text)
	switch entry.Kind {
	case CmdLogInput, CmdLogPending:
		if strings.HasPrefix(body, "User:") {
			return strings.TrimSpace(strings.TrimPrefix(body, "User:"))
		}
	case CmdLogReply:
		if strings.HasPrefix(body, "Agent:") {
			return strings.TrimSpace(strings.TrimPrefix(body, "Agent:"))
		}
	}
	return body
}

func (a *App) renderPendingApprovals(selected session.ID) {
	if a.approvals == nil {
		return
	}
	items := a.proj.SnapshotPendingApprovals()
	a.approvals.Clear()
	var current *PendingApproval
	if selected != 0 {
		for i := range items {
			if items[i].SessionID == selected {
				current = &items[i]
				break
			}
		}
	}
	if current == nil && len(items) > 0 {
		current = &items[0]
	}
	if current != nil {
		contentLines := 1
		label := fmt.Sprintf("session %d", current.SessionID)
		if current.SessionID == 0 {
			label = "session ?"
		}
		target := strings.TrimSpace(current.Target)
		if target == "" {
			target = "user"
		}
		requestType := "approval"
		if !strings.EqualFold(target, "user") {
			requestType = "permission"
		}
		line := fmt.Sprintf("[yellow]%s[-]  [white]%s %s[-]  [gray](%s)[-]", label, requestType, current.Tool, target)
		if actionText := strings.TrimSpace(current.Action); actionText != "" {
			for _, part := range strings.Split(actionText, "\n") {
				part = sanitizeApprovalText(strings.TrimSpace(part))
				if part == "" {
					continue
				}
				line += fmt.Sprintf("\n  [white]%s[-]", part)
				contentLines++
			}
		}
		if strings.TrimSpace(current.Reason) != "" {
			line += fmt.Sprintf("\n  [white]reason:[-] %s", sanitizeApprovalText(strings.TrimSpace(current.Reason)))
			contentLines++
		}
		if workspacePath := approvalWorkspacePath(*current); workspacePath != "" {
			line += fmt.Sprintf("\n  [white]workspace:[-] %s", sanitizeApprovalText(workspacePath))
			contentLines++
		}
		line += "\n  [green]" + tview.Escape("/approve [reason]") + "[-]  |  [red]" + tview.Escape("/reject [reason]") + "[-]\n"
		contentLines++
		_, _ = fmt.Fprint(a.approvals, line)
		// Height tracks rendered content lines plus border/padding so the footer is not clipped.
		a.setApprovalsHeight(contentLines + 2)
	}
	if current == nil {
		a.approvals.SetTitle("Pending approval")
		a.setApprovalsHeight(0)
		return
	}
	remaining := len(items)
	title := "Pending approval"
	if current.SessionID != 0 {
		title = fmt.Sprintf("Pending approval for session %d", current.SessionID)
	}
	if remaining > 1 {
		title = fmt.Sprintf("%s (%d queued)", title, remaining)
	}
	a.approvals.SetTitle(title)
}

func approvalWorkspacePath(item PendingApproval) string {
	if len(item.Input) > 0 {
		if raw, ok := item.Input["__workspace_root"].(string); ok {
			raw = strings.TrimSpace(raw)
			if raw != "" {
				return raw
			}
		}
	}
	for _, path := range item.Scope.Paths {
		path = strings.TrimSpace(path)
		if path != "" {
			return path
		}
	}
	return ""
}

func (a *App) setApprovalsHeight(height int) {
	if a == nil || a.rightColumn == nil || a.approvals == nil {
		return
	}
	if height < 0 {
		height = 0
	}
	a.approvalsHeight = height
	a.rightColumn.ResizeItem(a.approvals, height, 0)
}

func (a *App) handleCommand(line string) {
	a.handleCommandWithMode(line, false)
}

func (a *App) handleCommandWithMode(line string, async bool) {
	debugPrintf("parseCommand begin line=%q", line)
	selected := a.currentCommandSession()
	cmd, err := ParseCommandInContext(line, selected)
	if err != nil {
		debugPrintf("parseCommand end line=%q err=%v", line, err)
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: selected, Text: fmt.Sprintf("parse error: %v (type '?' or 'help')", err)})
		return
	}
	debugPrintf("parseCommand end line=%q err=nil kind=%s sid=%d", line, cmd.Kind, cmd.SID)

	// Local TUI commands (do not require a controller).
	switch cmd.Kind {
	case CmdHELP:
		for _, line := range tuiHelpLines() {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogHint, SID: selected, Text: line})
		}
		return
	case CmdEXIT:
		a.requestExit("user exited tui")
		return
	}

	if a.ctrl == nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: selected, Text: "no controller connected"})
		return
	}
	if cmd.SID == 0 {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: selected, Text: "no session selected"})
		return
	}
	if issue := strings.TrimSpace(a.proj.SessionDataIssue(cmd.SID)); issue != "" {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: cmd.SID, Text: issue})
		return
	}

	queuePending := a.shouldQueuePendingInput(cmd)
	if queuePending {
		a.setPendingInput(cmd)
	}

	if async {
		a.executeCommandAsync(cmd, queuePending)
		return
	}
	a.finishCommand(cmd, queuePending, a.executeControllerCommand(cmd))
}

func (a *App) executeControllerCommand(cmd Command) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var callErr error
	switch cmd.Kind {
	case CmdSAY:
		callErr = a.ctrl.SaySession(ctx, cmd.SID, cmd.Text)
	case CmdCONTINUE:
		callErr = a.ctrl.ContinueSession(ctx, cmd.SID)
	case CmdPATCH:
		callErr = a.ctrl.PatchSession(ctx, cmd.SID, *cmd.Patch)
	case CmdSTOP:
		callErr = a.ctrl.StopSession(ctx, cmd.SID, cmd.Text)
	case CmdINTERRUPT:
		callErr = a.ctrl.InterruptSession(ctx, cmd.SID, cmd.Text)
	case CmdAPPROVE:
		callErr = a.ctrl.ApproveUserTool(ctx, cmd.SID, 0, cmd.Text)
	case CmdREJECT:
		callErr = a.ctrl.RejectUserTool(ctx, cmd.SID, 0, cmd.Text)
	case CmdCHECK:
		callErr = a.ctrl.CheckSession(ctx, cmd.SID)
	case CmdCOMPRESS:
		callErr = a.ctrl.CompressSession(ctx, cmd.SID, cmd.TargetTokens)
	case CmdDELETE:
		callErr = a.ctrl.DeleteSession(ctx, cmd.SID, cmd.Recursive)
	default:
		callErr = fmt.Errorf("unsupported command: %s", cmd.Kind)
	}
	return callErr
}

func (a *App) executeCommandAsync(cmd Command, queuePending bool) {
	if a == nil {
		return
	}
	done := make(chan struct{})
	a.goSafe("command-"+strings.ToLower(string(cmd.Kind)), func() {
		if a.crash != nil {
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			go func() {
				select {
				case <-done:
					return
				case <-timer.C:
					a.crash.RecordWatchdog("controller-command-stall", map[string]any{
						"command": string(cmd.Kind),
						"session": uint64(cmd.SID),
						"text":    strings.TrimSpace(cmd.Text),
					})
				}
			}()
		}
		err := a.executeControllerCommand(cmd)
		close(done)
		result := commandResultUpdate{
			cmd:          cmd,
			queuePending: queuePending,
		}
		if err != nil {
			result.errText = err.Error()
		}
		a.uiUpdates.EnqueueCommandResult(result)
	})
}

func (a *App) applyCommandResult(update commandResultUpdate) bool {
	if a == nil {
		return false
	}
	a.finishCommand(update.cmd, update.queuePending, errorFromString(update.errText))
	return true
}

func (a *App) finishCommand(cmd Command, queuePending bool, callErr error) {
	if callErr != nil {
		if queuePending {
			if text := strings.TrimSpace(cmd.Text); text != "" {
				_ = a.clearPendingInputByText(text)
			}
			a.refreshCmdLogView()
		}
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: cmd.SID, Text: callErr.Error()})
		return
	}
	if cmd.Kind == CmdDELETE && a.proj != nil {
		synced := a.syncProjectionFromControllerOverview()
		if !synced {
			synced = a.proj.ApplyLocalSessionDelete(cmd.SID, cmd.Recursive)
		}
		if synced {
			if !a.proj.HasSession(a.currentSelectedSession()) {
				a.setSelectedSession(0)
			}
			a.bindSelectedSessionLiveStream()
			a.refreshCmdLogView()
			a.refreshLeft()
			a.refreshRight()
			if a.ui != nil && a.sessions != nil {
				a.ui.SetFocus(a.sessions)
			}
		}
	}
}

func errorFromString(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return fmt.Errorf("%s", text)
}

func (a *App) currentCommandSession() session.ID {
	if a == nil {
		return 0
	}
	if selected := a.currentSelectedSession(); selected != 0 {
		return selected
	}
	if a.sessions == nil {
		return 0
	}
	row, _ := a.sessions.GetSelection()
	selected := a.sessionIDForRow(row)
	if selected != 0 {
		a.setSelectedSession(selected)
	}
	return selected
}

func (a *App) submitInput() {
	debugPrintf("input.submit text=%q", a.inputSubmitText())

	// Watchdog: if the UI thread gets stuck after Enter, dump goroutines.
	if debugEnabled() {
		go func() {
			t := time.NewTimer(800 * time.Millisecond)
			defer t.Stop()
			<-t.C
			debugDumpGoroutines("enter watchdog")
		}()
	}

	// Always clear to avoid repeated Enter triggers on whitespace-only input.
	lineRaw := a.inputSubmitText()
	a.setInputPlainText("", true)
	a.hideInputHints()
	a.refreshInputHeight()
	debugPrintf("input.enter raw=%q", lineRaw)

	line := strings.TrimSpace(lineRaw)
	debugPrintf("input.enter trimmed=%q", line)
	if line == "" {
		return
	}
	debugPrintf("handleCommand begin line=%q", line)
	a.handleCommandWithMode(line, true)
	debugPrintf("handleCommand returned line=%q", line)
}

func (a *App) SetRuntimeLogLevel(min LogLevel) {
	a.minRuntimeLevel = min
}

func tuiHelpLines() []string {
	return []string{
		"Input:",
		"  <message>                 send a message to the selected session",
		"  /continue                 continue the selected session without a new message",
		"  /help                     show this help",
		"  /exit                     quit the TUI",
		"  /patch <json>             patch the selected session",
		"  /stop [reason]            pause after the current LLM request finishes",
		"  /interrupt [reason]       interrupt current work and cancel the in-flight LLM request",
		"  /check                    run a readiness/status check for the selected session",
		"  /compress [target_tokens] compact the selected session context",
		"  /delete [recursive]       delete the selected session; recursive deletes its subtree",
		"  /to <sid> run <cmd>       run a command against another session without changing selection",
		"  /approve [reason]         approve the current pending session approval",
		"  /reject [reason]          reject the current pending session approval",
		"Keys: Enter sends; Alt+Enter inserts newline; Tab returns to input, then switches to Sessions; Ctrl+L=log",
		"Keys: Up/Down/PgUp/PgDn browse log, End or scroll-bottom=back to input",
	}
}

type slashCommandHint struct {
	command string
	usage   string
	detail  string
}

func availableSlashCommandHints() []slashCommandHint {
	return []slashCommandHint{
		{command: "/continue", usage: "/continue", detail: "continue the selected session"},
		{command: "/help", usage: "/help", detail: "show this help"},
		{command: "/exit", usage: "/exit", detail: "quit the TUI"},
		{command: "/patch", usage: "/patch", detail: "patch the selected session with JSON"},
		{command: "/stop", usage: "/stop", detail: "pause after the current LLM request finishes"},
		{command: "/interrupt", usage: "/interrupt", detail: "interrupt current work immediately"},
		{command: "/check", usage: "/check", detail: "run a readiness/status check"},
		{command: "/compress", usage: "/compress", detail: "compact the selected session context"},
		{command: "/delete", usage: "/delete", detail: "delete the selected session"},
		{command: "/to", usage: "/to <sid> run <cmd>", detail: "run a command against another session"},
		{command: "/approve", usage: "/approve", detail: "approve the current pending request"},
		{command: "/reject", usage: "/reject", detail: "reject the current pending request"},
	}
}

func (a *App) inputHintsVisible() bool {
	return a != nil && len(a.inputHintActive) > 0
}

func (a *App) refreshInputHints() {
	if a == nil || a.input == nil || a.inputHints == nil {
		return
	}
	text := a.inputVisibleText()
	hints := matchSlashCommandHints(text)
	a.inputHintActive = hints
	if len(hints) == 0 {
		a.inputHintPreviewed = false
	}
	a.inputHints.Clear()
	for _, hint := range hints {
		a.inputHints.AddItem(fmt.Sprintf("%-12s %s", hint.command, hint.detail), "", 0, nil)
	}
	if len(hints) == 0 {
		a.resizeInputArea(currentInputHeight(a.input))
		return
	}
	current := a.inputHints.GetCurrentItem()
	if current < 0 || current >= len(hints) {
		current = 0
	}
	a.inputHints.SetCurrentItem(current)
	a.resizeInputArea(currentInputHeight(a.input))
}

func (a *App) hideInputHints() {
	if a == nil {
		return
	}
	a.inputHintActive = nil
	a.inputHintPreviewed = false
	if a.inputHints != nil {
		a.inputHints.Clear()
	}
	a.resizeInputArea(currentInputHeight(a.input))
}

func (a *App) moveInputHintSelection(delta int) bool {
	if a == nil || len(a.inputHintActive) == 0 || a.inputHints == nil || delta == 0 {
		return false
	}
	index := a.inputHints.GetCurrentItem()
	if index < 0 {
		index = 0
	}
	index += delta
	last := len(a.inputHintActive) - 1
	if last < 0 {
		return false
	}
	if index < 0 {
		index = last
	}
	if index > last {
		index = 0
	}
	a.inputHints.SetCurrentItem(index)
	return true
}

func (a *App) applyInputHint(index int) {
	if a == nil || a.input == nil || index < 0 || index >= len(a.inputHintActive) {
		return
	}
	a.setInputPlainText(a.inputHintActive[index].usage, true)
	a.inputHintPreviewed = false
	a.hideInputHints()
	a.refreshInputHeight()
}

func (a *App) applyInputHintOnEnter() bool {
	if a == nil || !a.inputHintsVisible() || a.inputHints == nil {
		return false
	}
	index := a.inputHints.GetCurrentItem()
	if index < 0 || index >= len(a.inputHintActive) {
		index = 0
	}
	if strings.EqualFold(strings.TrimSpace(a.inputVisibleText()), strings.TrimSpace(a.inputHintActive[index].usage)) {
		a.hideInputHints()
		return false
	}
	a.applyInputHint(index)
	return true
}

func (a *App) applyInputHintOnTab() bool {
	if a == nil || !a.inputHintsVisible() || a.input == nil || a.inputHints == nil {
		return false
	}
	index := a.inputHints.GetCurrentItem()
	if index < 0 || index >= len(a.inputHintActive) {
		index = 0
	}
	currentText := strings.TrimSpace(a.inputVisibleText())
	currentUsage := strings.TrimSpace(a.inputHintActive[index].usage)
	if strings.EqualFold(currentText, currentUsage) && len(a.inputHintActive) > 1 {
		index++
		if index >= len(a.inputHintActive) {
			index = 0
		}
	}
	usage := a.inputHintActive[index].usage
	hints := append([]slashCommandHint(nil), a.inputHintActive...)
	a.setInputPlainText(usage, true)
	a.inputHintPreviewed = true
	a.refreshInputHeight()
	a.inputHintActive = hints
	a.inputHints.Clear()
	for _, hint := range hints {
		a.inputHints.AddItem(fmt.Sprintf("%-12s %s", hint.command, hint.detail), "", 0, nil)
	}
	a.resizeInputArea(currentInputHeight(a.input))
	a.inputHints.SetCurrentItem(index)
	return true
}

func (a *App) resizeInputArea(inputHeight int) {
	if a == nil || a.logInputArea == nil {
		return
	}
	hintHeight := 0
	if len(a.inputHintActive) > 0 {
		hintHeight = len(a.inputHintActive)
		if hintHeight > 6 {
			hintHeight = 6
		}
		hintHeight += 2
	}
	if a.inputHints != nil {
		a.logInputArea.ResizeItem(a.inputHints, hintHeight, 0)
	}
	if a.input != nil {
		a.logInputArea.ResizeItem(a.input, inputHeight, 0)
	}
}

func currentInputHeight(input *inputTextArea) int {
	if input == nil {
		return 1
	}
	app := &App{input: input}
	height := app.inputVisualLineCount()
	if height < 1 {
		return 1
	}
	if height > 8 {
		return 8
	}
	return height
}

func (a *App) inputVisibleText() string {
	if a == nil {
		return ""
	}
	if a.inputBuf != nil {
		return a.inputBuf.VisibleText()
	}
	if a.input == nil {
		return ""
	}
	return a.input.GetText()
}

func (a *App) inputPlaceholderSpans() []inputPlaceholderSpan {
	if a == nil || a.inputBuf == nil {
		return nil
	}
	return a.inputBuf.PlaceholderSpans()
}

func (a *App) inputRenderSegments() []inputRenderSegment {
	if a == nil || a.inputBuf == nil {
		return nil
	}
	return a.inputBuf.RenderSegments()
}

func (a *App) inputRuneInPlaceholder(index int) bool {
	if a == nil || a.inputBuf == nil {
		return false
	}
	for _, span := range a.inputBuf.PlaceholderSpans() {
		if index >= span.start && index < span.end {
			return true
		}
	}
	return false
}

func (a *App) inputSubmitText() string {
	if a == nil {
		return ""
	}
	if a.inputBuf != nil {
		return a.inputBuf.SubmitText()
	}
	if a.input == nil {
		return ""
	}
	return a.input.GetText()
}

func (a *App) handleInputPaste(text string) {
	if a == nil || a.input == nil {
		return
	}
	if a.inputBuf == nil {
		a.inputBuf = newInputBuffer()
	}
	_, start, end := a.input.GetSelection()
	a.inputBuf.ReplaceRangeWithPaste(start, end, text)
	a.setInputFromBuffer()
	a.refreshInputHeight()
	a.refreshInputHints()
}

func (a *App) handleInputDeleteBackward() bool {
	if a == nil || a.input == nil || a.inputBuf == nil {
		return false
	}
	if !a.inputBuf.HasPlaceholder() {
		return false
	}
	_, start, end := a.input.GetSelection()
	if end != start {
		return false
	}
	if !a.inputBuf.DeleteBackwardAt(start) {
		return false
	}
	a.setInputFromBuffer()
	a.refreshInputHeight()
	a.refreshInputHints()
	return true
}

func (a *App) handleInputDeleteForward() bool {
	if a == nil || a.input == nil || a.inputBuf == nil {
		return false
	}
	if !a.inputBuf.HasPlaceholder() {
		return false
	}
	_, start, end := a.input.GetSelection()
	if end != start {
		return false
	}
	if !a.inputBuf.DeleteForwardAt(start) {
		return false
	}
	a.setInputFromBuffer()
	a.refreshInputHeight()
	a.refreshInputHints()
	return true
}

func (a *App) handleInputRune(r rune) bool {
	if a == nil || a.input == nil || a.inputBuf == nil {
		return false
	}
	if !a.inputBuf.HasPlaceholder() {
		return false
	}
	_, start, end := a.input.GetSelection()
	a.inputBuf.ReplaceRange(start, end, string(r))
	a.setInputFromBuffer()
	a.refreshInputHeight()
	a.refreshInputHints()
	return true
}

func (a *App) handleInputMoveLeft() bool {
	if a == nil || a.input == nil || a.inputBuf == nil || !a.inputBuf.HasPlaceholder() {
		return false
	}
	_, start, end := a.input.GetSelection()
	if end != start {
		a.input.Select(start, start)
		a.inputCursor = start
		return true
	}
	next := a.inputBuf.MoveCursorLeft(start)
	if next == start {
		return false
	}
	a.input.Select(next, next)
	a.inputCursor = next
	return true
}

func (a *App) handleInputMoveRight() bool {
	if a == nil || a.input == nil || a.inputBuf == nil || !a.inputBuf.HasPlaceholder() {
		return false
	}
	_, start, end := a.input.GetSelection()
	if end != start {
		a.input.Select(end, end)
		a.inputCursor = end
		return true
	}
	next := a.inputBuf.MoveCursorRight(start)
	if next == start {
		return false
	}
	a.input.Select(next, next)
	a.inputCursor = next
	return true
}

func (a *App) normalizeInputCursor() {
	if a == nil || a.input == nil || a.inputBuf == nil || !a.inputBuf.HasPlaceholder() {
		return
	}
	_, start, end := a.input.GetSelection()
	if start != end {
		a.inputCursor = start
		return
	}
	preferRight := start >= a.inputCursor
	next := a.inputBuf.NormalizeCursor(start, preferRight)
	if next != start {
		a.input.Select(next, next)
		start = next
	}
	a.inputCursor = start
}

func (a *App) setInputPlainText(text string, cursorAtEnd bool) {
	if a == nil || a.input == nil {
		return
	}
	if a.inputBuf != nil {
		a.inputBuf.SetPlainText(text)
		a.inputCursor = a.inputBuf.Cursor()
	}
	a.setInputVisibleText(text, cursorAtEnd)
}

func (a *App) setInputFromBuffer() {
	if a == nil || a.input == nil || a.inputBuf == nil {
		return
	}
	cursor := a.inputBuf.Cursor()
	// Reset the underlying TextArea cursor state first, then place our
	// logical cursor. This avoids visible cursor drift after large placeholder
	// edits where TextArea keeps stale row/column state.
	a.setInputVisibleText(a.inputBuf.VisibleText(), true)
	a.input.Select(cursor, cursor)
	a.inputCursor = cursor
}

func (a *App) setInputVisibleText(text string, cursorAtEnd bool) {
	if a == nil || a.input == nil {
		return
	}
	a.inputSync = true
	a.input.SetText(text, cursorAtEnd)
	a.inputSync = false
	if cursorAtEnd {
		a.inputCursor = utf8.RuneCountInString(text)
	}
}

func (a *App) syncInputBufferFromVisibleText() {
	if a == nil || a.input == nil || a.inputBuf == nil || a.inputSync {
		return
	}
	a.inputBuf.SetPlainText(a.input.GetText())
	a.inputCursor = a.inputBuf.Cursor()
}

func matchSlashCommandHints(text string) []slashCommandHint {
	trimmedLeft := strings.TrimLeft(text, " \t")
	if !strings.HasPrefix(trimmedLeft, "/") {
		return nil
	}
	trimmed := strings.TrimSpace(trimmedLeft)
	if trimmed == "" || trimmed == "/" {
		return availableSlashCommandHints()
	}
	if strings.Contains(trimmed[1:], " ") {
		return nil
	}
	for _, hint := range availableSlashCommandHints() {
		if strings.EqualFold(hint.command, trimmed) {
			return nil
		}
	}
	query := strings.ToLower(trimmed)
	var hints []slashCommandHint
	for _, hint := range availableSlashCommandHints() {
		if strings.HasPrefix(strings.ToLower(hint.command), query) {
			hints = append(hints, hint)
		}
	}
	return hints
}

// RuntimeLogWriter returns an io.Writer suitable for stdlib log.SetOutput.
// Level is the level assigned to each write (stdlib log doesn't carry levels).
func (a *App) RuntimeLogWriter(level LogLevel) io.Writer {
	return &appLogWriter{a: a, level: level}
}

func (a *App) cmdlogEntryIndexForRow(row int) int {
	if a == nil || row < 0 || row >= len(a.cmdlogRowToItem) {
		return -1
	}
	return a.cmdlogRowToItem[row]
}

type appLogWriter struct {
	a     *App
	level LogLevel
}

func (w *appLogWriter) Write(p []byte) (int, error) {
	if w == nil || w.a == nil {
		return len(p), nil
	}
	// Filter by configured minimum level.
	if w.level < w.a.minRuntimeLevel {
		return len(p), nil
	}

	msg := strings.TrimRight(string(p), "\r\n")
	if strings.TrimSpace(msg) == "" {
		return len(p), nil
	}

	entry := CmdLogEntry{Kind: CmdLogRuntime, Level: w.level, Text: msg}
	w.a.runtimeLog.Append(entry)
	return len(p), nil
}

func parseSessionIDFromMain(main string) session.ID {
	main = stripTUIViewTags(main)
	start := -1
	for i, r := range main {
		if r >= '0' && r <= '9' {
			start = i
			break
		}
	}
	if start < 0 {
		return 0
	}
	end := start
	for end < len(main) && main[end] >= '0' && main[end] <= '9' {
		end++
	}
	idPart := main[start:end]
	var id uint64
	_, _ = fmt.Sscanf(idPart, "%d", &id)
	return session.ID(id)
}

func stripTUIViewTags(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '[':
			inTag = true
		case r == ']':
			if inTag {
				inTag = false
				continue
			}
			b.WriteRune(r)
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func centeredPrimitive(p tview.Primitive, width, height int) tview.Primitive {
	if width <= 0 {
		width = 100
	}
	return tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(
			tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(p, height, 1, true).
				AddItem(nil, 0, 1, false),
			width, 1, true,
		).
		AddItem(nil, 0, 1, false)
}

func mapDialogArrowKeyToFocusCycle(ev *tcell.EventKey) *tcell.EventKey {
	if ev == nil {
		return nil
	}
	switch ev.Key() {
	case tcell.KeyRight, tcell.KeyDown:
		return tcell.NewEventKey(tcell.KeyTab, 0, ev.Modifiers())
	case tcell.KeyLeft, tcell.KeyUp:
		return tcell.NewEventKey(tcell.KeyBacktab, 0, ev.Modifiers())
	default:
		return ev
	}
}

func (a *App) frontPageIsOverlay() bool {
	if a == nil || a.pages == nil {
		return false
	}
	name, _ := a.pages.GetFrontPage()
	return name != "" && name != "main"
}
