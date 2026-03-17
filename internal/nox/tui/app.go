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
	"github.com/nox/internal/nox/action"
	log "github.com/nox/internal/nox/action/log"
	"github.com/nox/internal/nox/action/tool"
	"github.com/rivo/tview"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
)

type actionSource interface {
	log.Source
}

type actionSnapshotUpdater interface {
	UpdateDetachedAction(ctx context.Context, actionID uint64, input map[string]any) (tool.State, action.Rendered, error)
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

type App struct {
	ctrl Controller
	proj *Projection

	actionsBuf *ActionBuffer
	runtimeLog *runtimeLogBuffer

	pages           *tview.Pages
	ui              *tview.Application
	rightColumn     *tview.Flex
	approvalsHeight int

	tasks               *tview.Table
	actions             *tview.TextView
	detached            *tview.List
	input               *tview.InputField
	approvals           *tview.TextView
	actionSnapshotItems []ActionSnapshot
	taskRows            []task.TaskID

	cmdlogView       *tview.List
	cmdlog           *CmdLog
	cmdlogItems      []CmdLogEntry
	cmdlogFollowTail bool

	minRuntimeLevel LogLevel
}

func NewApp(ctrl Controller, proj *Projection) *App {
	if proj == nil {
		proj = NewProjection(300, 0)
	}

	a := &App{ctrl: ctrl, proj: proj, actionsBuf: NewActionBuffer(300), runtimeLog: newRuntimeLogBuffer(800)}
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

	a.actions = tview.NewTextView().SetDynamicColors(true)
	a.actions.SetBorder(true).SetTitle("Actions")
	a.actions.SetScrollable(true)

	a.detached = tview.NewList().ShowSecondaryText(true)
	a.detached.SetBorder(true).SetTitle("Action Snapshots")
	a.detached.SetSelectedTextColor(tcell.ColorDefault)
	a.detached.SetSelectedBackgroundColor(tcell.ColorDefault)
	a.detached.SetSelectedFocusOnly(true)
	a.detached.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		a.openActionSnapshotPreview(index)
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

	a.cmdlogView = tview.NewList().ShowSecondaryText(false)
	a.cmdlogView.SetBorder(true).SetTitle("Log")
	a.cmdlogView.SetSelectedTextColor(tcell.ColorDefault)
	a.cmdlogView.SetSelectedBackgroundColor(tcell.ColorDefault)
	a.cmdlogView.SetSelectedFocusOnly(true)
	a.cmdlogView.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		a.openCmdLogPreview(index)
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
		AddItem(a.actions, 0, 1, false).
		AddItem(a.detached, 0, 1, false).
		AddItem(a.cmdlogView, 0, 2, false).
		AddItem(a.approvals, 0, 0, false).
		AddItem(a.input, 1, 0, true)

	root := tview.NewFlex().
		AddItem(a.tasks, 0, 1, false).
		AddItem(a.rightColumn, 0, 2, false)

	a.pages.AddPage("main", root, true, true)
	a.ui.SetRoot(a.pages, true)

	// Default focus on input so keyboard works out of the box.
	a.ui.SetFocus(a.input)

	// Global key bindings.
	a.ui.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		// Preview pages own their local key handling. Do not let global focus
		// switching swallow their Tab/Ctrl bindings.
		if a.pages != nil && (a.pages.HasPage("cmdlog-preview") || a.pages.HasPage("action-snapshot-preview")) {
			switch ev.Key() {
			case tcell.KeyTAB, tcell.KeyCtrlD, tcell.KeyCtrlL:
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

		// Tab cycles between input, detached action list, and command log.
		if ev.Key() == tcell.KeyTAB {
			a.focusNextPane()
			return nil
		}

		// Ctrl+L focuses the command log.
		if ev.Key() == tcell.KeyCtrlL {
			a.ui.SetFocus(a.cmdlogView)
			return nil
		}
		if ev.Key() == tcell.KeyCtrlD {
			a.ui.SetFocus(a.detached)
			return nil
		}

		// When command log is focused, switch between follow-tail and manual selection.
		if a.ui.GetFocus() == a.cmdlogView {
			switch ev.Key() {
			case tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyUp, tcell.KeyDown:
				a.cmdlogFollowTail = false
			case tcell.KeyHome:
				a.cmdlogFollowTail = false
				a.cmdlogView.SetCurrentItem(0)
				return nil
			case tcell.KeyEnd:
				a.cmdlogFollowTail = true
				if len(a.cmdlogItems) > 0 {
					a.cmdlogView.SetCurrentItem(len(a.cmdlogItems) - 1)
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
	a.cmdlog.Append(e)
	a.refreshCmdLogView()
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
				entries := a.runtimeLog.Drain()
				if len(entries) == 0 {
					continue
				}
				a.ui.QueueUpdateDraw(func() {
					for _, entry := range entries {
						a.appendCmdLog(entry)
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
				a.ui.QueueUpdateDraw(func() {
					a.refreshRight()
				})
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
			a.ui.QueueUpdateDraw(func() {
				if applied {
					// Append human-facing log entries derived from events.
					for _, ce := range a.proj.EventToCmdLogEntries(e) {
						a.appendCmdLog(ce)
					}

					a.refreshLeft()
					a.refreshRight()
				}
			})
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
		summary := ""
		if tid != 0 {
			summary = strings.TrimSpace(a.proj.SnapshotAgentStatus(tid).Summary)
		}
		a.tasks.SetCell(row, 1, tview.NewTableCell(summary).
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

	// actions
	a.actions.Clear()
	for _, entry := range a.actionsBuf.Snapshot() {
		if !matchesActionTask(entry, selected) {
			continue
		}
		_, _ = fmt.Fprintln(a.actions, FormatActionEntryOneLine(entry))
	}
	a.actions.ScrollToEnd()

	a.renderActionSnapshots(selected)

	a.renderPendingApprovals(selected)

	// Command log is append-only; don't Clear()/rewrite it here.
	// We keep selection info as a hint entry when the selected task changes.
	if selected != 0 {
		// This is called often; only add the hint if it differs from the last line.
		// Best-effort: avoid extra state, just add a lightweight hint occasionally.
	}
}

func (a *App) renderActionSnapshots(selected task.TaskID) {
	if a.detached == nil {
		return
	}
	prevKey := ""
	if idx := a.detached.GetCurrentItem(); idx >= 0 && idx < len(a.actionSnapshotItems) {
		prevKey = actionSnapshotStableKey(a.actionSnapshotItems[idx])
	}
	a.actionSnapshotItems = a.actionSnapshotItems[:0]
	a.detached.Clear()
	for _, item := range a.proj.SnapshotActionSnapshots() {
		if selected != 0 && item.TaskID != selected {
			continue
		}
		a.actionSnapshotItems = append(a.actionSnapshotItems, item)
		main := formatActionSnapshotListMain(item)
		secondary := formatActionSnapshotListSecondary(item)
		a.detached.AddItem(main, secondary, 0, nil)
	}
	title := fmt.Sprintf("Action Snapshots (%d)", len(a.actionSnapshotItems))
	if selected != 0 {
		title = fmt.Sprintf("Action Snapshots for task %d (%d)", selected, len(a.actionSnapshotItems))
	}
	if len(a.actionSnapshotItems) == 0 {
		title = "Action Snapshots"
		a.detached.AddItem("(empty)", "No running action snapshots yet", 0, nil)
	}
	a.detached.SetTitle(title)
	if prevKey != "" {
		for i, item := range a.actionSnapshotItems {
			if actionSnapshotStableKey(item) == prevKey {
				a.detached.SetCurrentItem(i)
				return
			}
		}
	}
	a.detached.SetCurrentItem(0)
}

func (a *App) focusNextPane() {
	switch a.ui.GetFocus() {
	case a.input:
		a.ui.SetFocus(a.detached)
	case a.detached:
		a.ui.SetFocus(a.cmdlogView)
	case a.cmdlogView:
		a.ui.SetFocus(a.input)
		a.cmdlogFollowTail = true
		if len(a.cmdlogItems) > 0 {
			a.cmdlogView.SetCurrentItem(len(a.cmdlogItems) - 1)
		}
	default:
		a.ui.SetFocus(a.input)
	}
}

func (a *App) openActionSnapshotPreview(index int) {
	if a.pages == nil || index < 0 || index >= len(a.actionSnapshotItems) {
		return
	}
	item := a.actionSnapshotItems[index]
	if item.ActionID != 0 {
		if updater, ok := a.ctrl.(actionSnapshotUpdater); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			state, rendered, err := updater.UpdateDetachedAction(ctx, item.ActionID, nil)
			cancel()
			if err == nil {
				item.Status = strings.TrimSpace(string(state.Status))
				if summary := strings.TrimSpace(rendered.Summary); summary != "" {
					item.Summary = summary
				}
				if renderKey := strings.TrimSpace(rendered.RenderKey); renderKey != "" {
					item.RenderKey = renderKey
				}
				item.Display = strings.TrimSpace(rendered.Display)
				item.Output = cloneMap(rendered.Output)
				a.actionSnapshotItems[index] = item
				if a.detached != nil && index < a.detached.GetItemCount() {
					a.detached.SetItemText(index, formatActionSnapshotListMain(item), formatActionSnapshotListSecondary(item))
				}
			}
		}
	}
	view := tview.NewTextView().SetDynamicColors(true)
	view.SetBorder(true).SetTitle("Action Snapshot Render")
	view.SetScrollable(true)
	view.SetWrap(true)
	view.SetWordWrap(true)
	view.SetText(formatActionSnapshotPreview(item) + "\n\n[gray]Enter/Esc to close[-]")
	view.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEnter, tcell.KeyEsc:
			a.pages.RemovePage("action-snapshot-preview")
			a.ui.SetFocus(a.detached)
			return nil
		default:
			return ev
		}
	})
	modal := centeredPrimitive(view, 100, 0)
	a.pages.AddPage("action-snapshot-preview", modal, true, true)
	a.ui.SetFocus(view)
}

func (a *App) refreshCmdLogView() {
	if a == nil || a.cmdlog == nil || a.cmdlogView == nil {
		return
	}
	prev := a.cmdlogView.GetCurrentItem()
	a.cmdlogItems = a.cmdlog.Snapshot()
	a.cmdlogView.Clear()
	for _, entry := range a.cmdlogItems {
		a.cmdlogView.AddItem(FormatCmdLogEntry(entry), "", 0, nil)
	}
	if len(a.cmdlogItems) == 0 {
		return
	}
	switch {
	case a.cmdlogFollowTail:
		a.cmdlogView.SetCurrentItem(len(a.cmdlogItems) - 1)
	case prev >= 0 && prev < len(a.cmdlogItems):
		a.cmdlogView.SetCurrentItem(prev)
	default:
		a.cmdlogView.SetCurrentItem(len(a.cmdlogItems) - 1)
	}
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
	tabs := make([]struct {
		name    string
		content string
	}, 0, 3)
	if detail := strings.TrimSpace(entry.Detail); detail != "" {
		name := "Detail"
		if entry.Kind == CmdLogLLM {
			name = "Meta"
		}
		tabs = append(tabs, struct {
			name    string
			content string
		}{name: name, content: detail})
	}
	if prompt := strings.TrimSpace(entry.Prompt); prompt != "" {
		tabs = append(tabs, struct {
			name    string
			content string
		}{name: "Prompt", content: prompt})
	}
	if reply := strings.TrimSpace(entry.Reply); reply != "" {
		tabs = append(tabs, struct {
			name    string
			content string
		}{name: "Reply", content: reply})
	}
	tabIndex := 0
	currentContent := func() string {
		content := strings.TrimSpace(tabs[tabIndex].content)
		if content == "" {
			return "(empty)"
		}
		return content
	}
	render := func(note string) {
		text := currentContent()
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
			if err := clipboard.WriteAll(currentContent()); err != nil {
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
		"Keys: Tab=input/snapshots/log, Ctrl+D=snapshots, Ctrl+L=log, Enter on snapshots/log=preview",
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

func actionSnapshotStableKey(item ActionSnapshot) string {
	if item.ActionID != 0 {
		return fmt.Sprintf("A%d", item.ActionID)
	}
	if strings.TrimSpace(item.RenderKey) != "" {
		return strings.TrimSpace(item.RenderKey)
	}
	return ""
}

func formatActionSnapshotListMain(item ActionSnapshot) string {
	label := actionSnapshotStableKey(item)
	if label == "" {
		label = item.Name
	}
	status := strings.TrimSpace(item.Status)
	if status == "" {
		status = "unknown"
	}
	return fmt.Sprintf("%s [%s]", label, status)
}

func formatActionSnapshotListSecondary(item ActionSnapshot) string {
	parts := make([]string, 0, 3)
	if item.TaskID != 0 {
		parts = append(parts, fmt.Sprintf("task %d", item.TaskID))
	}
	if kind := strings.TrimSpace(item.Kind); kind != "" {
		parts = append(parts, kind)
	}
	if summary := strings.TrimSpace(item.Summary); summary != "" {
		parts = append(parts, summary)
	}
	return strings.Join(parts, " | ")
}

func formatActionSnapshotPreview(item ActionSnapshot) string {
	rendered := formatActionSnapshotRenderOutput(item.Display)
	if strings.TrimSpace(rendered) == "" {
		return "(empty render)"
	}
	return rendered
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

func formatActionSnapshotRenderOutput(display string) string {
	return strings.TrimSpace(display)
}
