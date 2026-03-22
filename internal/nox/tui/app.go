package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/atotto/clipboard"
	"github.com/gdamore/tcell/v2"
	log "github.com/nox/internal/nox/action/log"
	"github.com/rivo/tview"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

type actionSource interface {
	log.Source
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
	refreshLeft       bool
	refreshRight      bool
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

	pages           *tview.Pages
	ui              *tview.Application
	rightColumn     *tview.Flex
	approvalsHeight int

	tasks     *tview.Table
	input     *tview.InputField
	approvals *tview.TextView
	taskRows  []task.TaskID

	cmdlogView        *tview.Table
	cmdlog            *CmdLog
	pendingInput      *CmdLogEntry
	cmdlogItems       []CmdLogEntry
	cmdlogRowToItem   []int
	cmdlogRenderWidth int
	cmdlogFollowTail  bool

	minRuntimeLevel LogLevel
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

	a := &App{ctrl: ctrl, proj: proj, actionsBuf: NewActionBuffer(300), runtimeLog: newRuntimeLogBuffer(800), uiUpdates: &uiUpdateBuffer{}}
	a.ui = tview.NewApplication()
	a.pages = tview.NewPages()

	a.cmdlog = NewCmdLog(800)
	a.cmdlogFollowTail = true

	a.tasks = tview.NewTable()
	a.tasks.SetBorder(true).SetTitle("Tasks")
	a.tasks.SetSelectable(true, false)
	a.tasks.SetSelectedStyle(tcell.StyleDefault.Background(tcell.ColorDefault).Foreground(tcell.ColorDefault))
	a.tasks.SetSelectionChangedFunc(func(row, _ int) {
		if row >= 0 && row < len(a.taskRows) {
			a.proj.SelectTask(a.taskRows[row])
		} else {
			a.proj.SelectTask(0)
		}
		a.refreshRight()
	})

	a.input = tview.NewInputField().SetLabel("> ")
	a.input.SetPlaceholderTextColor(tcell.ColorWhite)
	a.input.SetDoneFunc(func(key tcell.Key) {
		debugPrintf("input.done key=%v text=%q", key, a.input.GetText())
		if key != tcell.KeyEnter {
			return
		}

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
		lineRaw := a.input.GetText()
		a.input.SetText("")
		debugPrintf("input.enter raw=%q", lineRaw)

		line := strings.TrimSpace(lineRaw)
		debugPrintf("input.enter trimmed=%q", line)
		if line == "" {
			return
		}
		debugPrintf("handleCommand begin line=%q", line)
		a.handleCommand(line)
		debugPrintf("handleCommand returned line=%q", line)
	})

	a.cmdlogView = tview.NewTable()
	a.cmdlogView.SetBorder(true).SetTitle("Log")
	a.cmdlogView.SetSelectable(true, false)
	a.cmdlogView.SetSelectedStyle(tcell.StyleDefault.Background(tcell.Color237).Foreground(tcell.ColorWhite))
	a.cmdlogView.SetSelectedFunc(func(row, _ int) {
		a.openCmdLogPreview(a.cmdlogEntryIndexForRow(row))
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

	a.rightColumn = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.cmdlogView, 0, 1, false).
		AddItem(a.approvals, 0, 0, false).
		AddItem(a.input, 1, 0, true)

	root := tview.NewFlex().
		AddItem(a.tasks, 0, 1, false).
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

	// Default focus on input so keyboard works out of the box.
	a.ui.SetFocus(a.input)

	// Global key bindings.
	a.ui.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		// Preview pages own their local key handling. Do not let global focus
		// switching swallow their Tab/Ctrl bindings.
		if a.pages != nil && a.pages.HasPage("cmdlog-preview") {
			switch ev.Key() {
			case tcell.KeyTAB, tcell.KeyCtrlL:
				return ev
			}
		}

		// When the input field is focused, Ctrl+C clears the current input
		// instead of propagating to the default application interrupt path.
		if ev.Key() == tcell.KeyCtrlC && a.ui.GetFocus() == a.input {
			if a.input.GetText() != "" {
				a.input.SetText("")
			} else {
				a.ui.Stop()
			}
			return nil
		}

		// Tab cycles between input and command log.
		if ev.Key() == tcell.KeyTAB {
			a.focusNextPane()
			return nil
		}

		// Ctrl+L focuses the command log.
		if ev.Key() == tcell.KeyCtrlL {
			a.ui.SetFocus(a.cmdlogView)
			return nil
		}
		// When command log is focused, switch between follow-tail and manual selection.
		if a.ui.GetFocus() == a.cmdlogView {
			switch ev.Key() {
			case tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyUp, tcell.KeyDown:
				a.cmdlogFollowTail = false
			case tcell.KeyHome:
				a.cmdlogFollowTail = false
				if len(a.cmdlogRowToItem) > 0 {
					a.cmdlogView.Select(0, 0)
				}
				return nil
			case tcell.KeyEnd:
				a.cmdlogFollowTail = true
				if len(a.cmdlogRowToItem) > 0 {
					a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
				}
				return nil
			default:
				// no-op
			}
		}

		return ev
	})

	a.minRuntimeLevel = LogInfo

	return a
}

func (a *App) appendCmdLog(e CmdLogEntry) {
	if a.cmdlog == nil {
		a.cmdlog = NewCmdLog(800)
	}
	a.cmdlog.AppendTracked(e)
	a.refreshCmdLogView()
}

func (a *App) appendCmdLogNoRefresh(e CmdLogEntry) bool {
	if a.cmdlog == nil {
		a.cmdlog = NewCmdLog(800)
	}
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

func (a *App) Run(ctx context.Context, eventLogPath string) error {
	debugPrintf("app.run start log=%s", eventLogPath)
	eventCh := make(chan event.Event, 1024)
	errCh := make(chan error, 1)

	go func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runtimeEntries := a.runtimeLog.Drain()
				uiBatch := a.uiUpdates.Drain()
				if len(runtimeEntries) == 0 && len(uiBatch.cmdEntries) == 0 && !uiBatch.refreshLeft && !uiBatch.refreshRight && len(uiBatch.clearPendingTexts) == 0 {
					continue
				}
				a.ui.QueueUpdateDraw(func() {
					logDirty := false
					for _, msg := range uiBatch.clearPendingTexts {
						if msg != "" && a.pendingInput != nil && strings.TrimSpace(a.pendingInput.Text) == msg {
							a.pendingInput = nil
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
				})
			}
		}
	}()

	if src, ok := a.ctrl.(actionSource); ok {
		actionCh, unsubscribe := src.SubscribeActions(256)
		defer unsubscribe()
		go func() {
			for entry := range actionCh {
				e := entry
				a.actionsBuf.Append(e)
				a.uiUpdates.Enqueue(nil, "", false, true)
			}
		}()
	}

	go func() {
		defer close(eventCh)
		errCh <- TailEvents(ctx, eventLogPath, 200*time.Millisecond, eventCh)
	}()

	go func() {
		for evt := range eventCh {
			e := evt
			applied := a.proj.ApplyIfNew(e)
			if !applied {
				continue
			}
			a.uiUpdates.Enqueue(a.proj.EventToCmdLogEntries(e), a.proj.PendingUserMessage(e), true, true)
		}
	}()

	// stop UI on ctx cancel
	go func() {
		<-ctx.Done()
		a.ui.Stop()
	}()

	if err := a.ui.Run(); err != nil {
		return err
	}

	select {
	case err := <-errCh:
		if err == context.Canceled {
			return nil
		}
		return err
	default:
		return nil
	}
}

func (a *App) refreshLeft() {
	lines := a.proj.SnapshotTasksTreeLines()
	selected := a.proj.SelectedTask()
	prevRow, _ := a.tasks.GetSelection()
	a.taskRows = a.taskRows[:0]
	a.tasks.Clear()
	for row, line := range lines {
		tid := parseTaskIDFromMain(line)
		a.taskRows = append(a.taskRows, tid)
		cell := tview.NewTableCell(stripTUIViewTags(line)).
			SetExpansion(1).
			SetTextColor(tcell.ColorWhite)
		a.tasks.SetCell(row, 0, cell)
		target := ""
		if tid != 0 {
			target = strings.TrimSpace(a.proj.SnapshotAgentStatus(tid).Target)
		}
		a.tasks.SetCell(row, 1, tview.NewTableCell(target).
			SetExpansion(2).
			SetTextColor(tcell.ColorGray))
	}
	switch {
	case selected != 0:
		for row, tid := range a.taskRows {
			if tid == selected {
				a.tasks.Select(row, 0)
				return
			}
		}
	case prevRow >= 0 && prevRow < len(a.taskRows):
		a.tasks.Select(prevRow, 0)
		return
	}
	if len(a.taskRows) > 0 {
		a.tasks.Select(0, 0)
	}
}

func (a *App) refreshRight() {
	selected := a.proj.SelectedTask()

	a.renderPendingApprovals(selected)

	// Command log is append-only; don't Clear()/rewrite it here.
	// We keep selection info as a hint entry when the selected task changes.
	if selected != 0 {
		// This is called often; only add the hint if it differs from the last line.
		// Best-effort: avoid extra state, just add a lightweight hint occasionally.
	}
}

func (a *App) focusNextPane() {
	switch a.ui.GetFocus() {
	case a.input:
		a.ui.SetFocus(a.cmdlogView)
	case a.cmdlogView:
		a.ui.SetFocus(a.input)
		a.cmdlogFollowTail = true
		if len(a.cmdlogRowToItem) > 0 {
			a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
		}
	default:
		a.ui.SetFocus(a.input)
	}
}

func (a *App) refreshCmdLogView() {
	if a == nil || a.cmdlog == nil || a.cmdlogView == nil {
		return
	}
	prevRow, _ := a.cmdlogView.GetSelection()
	prevItem := a.cmdlogEntryIndexForRow(prevRow)
	a.cmdlogItems = a.cmdlog.Snapshot()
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
		for _, line := range lines {
			a.cmdlogView.SetCell(row, 0, tview.NewTableCell(line).
				SetExpansion(1).
				SetTextColor(tcell.ColorWhite))
			a.cmdlogRowToItem = append(a.cmdlogRowToItem, i)
			row++
		}
	}
	if a.pendingInput != nil {
		lines := FormatCmdLogEntryLines(*a.pendingInput, width)
		for _, line := range lines {
			a.cmdlogView.SetCell(row, 0, tview.NewTableCell(line).
				SetExpansion(1).
				SetTextColor(tcell.ColorWhite))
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
		a.cmdlogView.Select(startRows[prevItem], 0)
	case prevRow >= 0 && prevRow < len(a.cmdlogRowToItem):
		a.cmdlogView.Select(prevRow, 0)
	default:
		a.cmdlogView.Select(len(a.cmdlogRowToItem)-1, 0)
	}
}

func (a *App) tryAppendCmdLogViewEntry(entry CmdLogEntry, result CmdLogAppendResult) bool {
	if a == nil || a.cmdlogView == nil {
		return false
	}
	if result.Replaced || result.Evicted || a.pendingInput != nil {
		return false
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
	for _, line := range lines {
		a.cmdlogView.SetCell(row, 0, tview.NewTableCell(line).
			SetExpansion(1).
			SetTextColor(tcell.ColorWhite))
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
	if a == nil || a.proj == nil || cmd.Kind != CmdSAY || cmd.TaskID == 0 {
		return false
	}
	status := a.proj.SnapshotAgentStatus(cmd.TaskID)
	return status.State == "working"
}

func (a *App) setPendingInput(cmd Command) {
	if a == nil {
		return
	}
	text := strings.TrimSpace(cmd.Text)
	if text == "" {
		a.pendingInput = nil
		a.refreshCmdLogView()
		return
	}
	a.pendingInput = &CmdLogEntry{
		Kind: CmdLogPending,
		Tid:  cmd.TaskID,
		Text: text,
	}
	a.refreshCmdLogView()
}

func (a *App) openCmdLogPreview(index int) {
	if a == nil || a.pages == nil || index < 0 || index >= len(a.cmdlogItems) {
		return
	}
	entry := a.cmdlogItems[index]
	if strings.TrimSpace(entry.Detail) == "" && strings.TrimSpace(entry.Prompt) == "" && strings.TrimSpace(entry.Reply) == "" {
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
		text := currentDisplay()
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

func buildCmdLogPreviewTabs(entry CmdLogEntry) []cmdLogPreviewTab {
	tabs := make([]cmdLogPreviewTab, 0, 3)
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

func (a *App) renderPendingApprovals(selected task.TaskID) {
	if a.approvals == nil {
		return
	}
	items := a.proj.SnapshotPendingApprovals()
	a.approvals.Clear()
	visible := 0
	for _, item := range items {
		if selected != 0 && item.TaskID != selected {
			continue
		}
		visible++
		label := fmt.Sprintf("task %d", item.TaskID)
		if item.TaskID == 0 {
			label = "task ?"
		}
		target := strings.TrimSpace(item.Target)
		if target == "" {
			target = "user"
		}
		line := fmt.Sprintf("[yellow]%s[-]  [white]%s[-]  [gray](%s)[-]  [aqua]%d[-]", label, item.Tool, target, item.ActionID)
		if strings.TrimSpace(item.Action) != "" {
			line += fmt.Sprintf("\n  [white]action:[-] %s", strings.TrimSpace(item.Action))
		}
		if strings.TrimSpace(item.Reason) != "" {
			line += fmt.Sprintf("\n  [white]reason:[-] %s", strings.TrimSpace(item.Reason))
		}
		if len(item.Scope.Paths) > 0 {
			line += "\n  [white]scope paths:[-]"
			for _, path := range item.Scope.Paths {
				path = strings.TrimSpace(path)
				if path == "" {
					continue
				}
				line += fmt.Sprintf("\n    - %s", path)
			}
		}
		if strings.TrimSpace(string(item.Scope.Perms)) != "" || strings.TrimSpace(string(item.Scope.Network)) != "" {
			line += fmt.Sprintf("\n  [white]scope:[-] perms=%s network=%s", strings.TrimSpace(string(item.Scope.Perms)), strings.TrimSpace(string(item.Scope.Network)))
		}
		line += fmt.Sprintf("\n  [green]APPROVE %d %d [reason][-]  |  [red]REJECT %d %d [reason][-]\n", item.TaskID, item.ActionID, item.TaskID, item.ActionID)
		_, _ = fmt.Fprint(a.approvals, line)
	}
	if visible == 0 {
		a.approvals.SetTitle("Pending approvals")
		a.setApprovalsHeight(0)
		return
	}
	title := fmt.Sprintf("Pending approvals (%d)", visible)
	if selected != 0 {
		title = fmt.Sprintf("Pending approvals for task %d (%d)", selected, visible)
	}
	a.approvals.SetTitle(title)
	a.setApprovalsHeight(visible*4 + 2)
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
	debugPrintf("parseCommand begin line=%q", line)
	cmd, err := ParseCommand(line)
	if err != nil {
		debugPrintf("parseCommand end line=%q err=%v", line, err)
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: fmt.Sprintf("parse error: %v (type '?' or 'help')", err)})
		return
	}
	debugPrintf("parseCommand end line=%q err=nil kind=%s tid=%d", line, cmd.Kind, cmd.TaskID)

	// Local TUI commands (do not require a controller).
	switch cmd.Kind {
	case CmdHELP:
		for _, line := range tuiHelpLines() {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogHint, Text: line})
		}
		return
	case CmdEXIT:
		if a.ui != nil {
			a.ui.Stop()
		}
		return
	}

	if a.ctrl == nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "no controller connected"})
		return
	}

	queuePending := a.shouldQueuePendingInput(cmd)
	if queuePending {
		a.setPendingInput(cmd)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var callErr error
	switch cmd.Kind {
	case CmdSAY:
		callErr = a.ctrl.SayTask(ctx, cmd.TaskID, cmd.Text)
	case CmdPATCH:
		callErr = a.ctrl.PatchTask(ctx, cmd.TaskID, *cmd.Patch)
	case CmdSTOP:
		callErr = a.ctrl.StopTask(ctx, cmd.TaskID, cmd.Text)
	case CmdKILL:
		callErr = a.ctrl.KillTask(ctx, cmd.TaskID, cmd.Text)
	case CmdAPPROVE:
		callErr = a.ctrl.ApproveUserTool(ctx, cmd.TaskID, approvalActionID(cmd), cmd.Text)
	case CmdREJECT:
		callErr = a.ctrl.RejectUserTool(ctx, cmd.TaskID, approvalActionID(cmd), cmd.Text)
	case CmdCHECK:
		callErr = a.ctrl.CheckTask(ctx, cmd.TaskID)
	case CmdCOMPRESS:
		callErr = a.ctrl.CompressTask(ctx, cmd.TaskID, cmd.TargetTokens)
	default:
		callErr = fmt.Errorf("unsupported command: %s", cmd.Kind)
	}
	if callErr != nil {
		if queuePending {
			a.pendingInput = nil
			a.refreshCmdLogView()
		}
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: callErr.Error()})
		return
	}
}

func (a *App) SetRuntimeLogLevel(min LogLevel) {
	a.minRuntimeLevel = min
}

func tuiHelpLines() []string {
	return []string{
		"Commands: ? | help | exit",
		"Commands (task): SAY <tid> <msg> | PATCH <tid> <json> | STOP <tid> [reason] | KILL <tid> [reason] | CHECK <tid> | COMPRESS <tid> [target_tokens]",
		"Dangerous tools: APPROVE <tid> <action_id|ALL> [reason] | REJECT <tid> <action_id|ALL> [reason]",
		"Tip: child status is shown via Status; use :say <tid> <msg> to reply and unblock.",
		"CHECK writes agent diagnostics to the runtime log pane (or stderr if enabled). COMPRESS asks that task's agent to compact old history once, optionally down to target_tokens.",
		"Keys: Tab=input/log, Ctrl+L=log, Enter on log=preview",
		"Keys: Up/Down/PgUp/PgDn browse log, End=follow tail",
	}
}

func approvalActionID(cmd Command) uint64 {
	if cmd.AllActions {
		return 0
	}
	return cmd.ActionID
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

func parseTaskIDFromMain(main string) task.TaskID {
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
	return task.TaskID(id)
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
