package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v3"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

type sessionHistoricalEventSource interface {
	SessionHistoricalEvents(sid session.ID) ([]event.Event, error)
}

type sessionEventSource interface {
	SubscribeSessionEvents(sid session.ID, buffer int) (<-chan event.Event, func())
}

type controlEventSource interface {
	SubscribeControlEvents(buffer int) (<-chan event.Event, func())
}

type defaultProviderSource interface {
	DefaultLLMProvider() string
	DefaultLLMModel() string
}

type runtimeLogBuffer struct {
	mu     sync.Mutex
	items  []CmdLogEntry
	max    int
	queued bool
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

func (b *runtimeLogBuffer) QueueInterrupt() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.queued {
		return false
	}
	b.queued = true
	return true
}

func (b *runtimeLogBuffer) Drain() []CmdLogEntry {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queued = false
	if len(b.items) == 0 {
		return nil
	}
	out := make([]CmdLogEntry, len(b.items))
	copy(out, b.items)
	b.items = nil
	return out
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

type sessionCreateResultUpdate struct {
	sid     session.ID
	summary string
	errText string
}

type safeExitResultUpdate struct {
	lines      []string
	errText    string
	shouldQuit bool
}

type appUpdate struct {
	projection *projectionEventUpdate
	command    *commandResultUpdate
	create     *sessionCreateResultUpdate
	safeExit   *safeExitResultUpdate
}

type focusPane int

const (
	focusSessions focusPane = iota
	focusLog
	focusInput
)

type sessionListItem struct {
	ID     session.ID
	Text   string
	Create bool
}

type logRenderLine struct {
	Text       string
	EntryIndex int
	Style      tcell.Style
}

type styledGlyph struct {
	text  string
	width int
	style tcell.Style
}

type createSessionField int

const (
	createFieldRole createSessionField = iota
	createFieldProvider
	createFieldModel
	createFieldCreate
)

type providerChoice struct {
	Label        string
	ProviderName string
	Model        string
}

type createSessionDialogState struct {
	open          bool
	field         createSessionField
	summary       string
	model         *inputBuffer
	roles         []session.Role
	roleIndex     int
	providers     []providerChoice
	providerIndex int
	dropdownOpen  bool
	dropdownField createSessionField
	dropdownIndex int
}

type providerEditorField int

const (
	providerEditorSelect providerEditorField = iota
	providerEditorName
	providerEditorType
	providerEditorProtocol
	providerEditorModel
	providerEditorBaseURL
	providerEditorAPIKey
	providerEditorSave
	providerEditorReset
	providerEditorTop
)

type providerEditorDialogState struct {
	open          bool
	field         providerEditorField
	providers     []noxconfig.ProviderConfig
	baseProviders []noxconfig.ProviderConfig
	selected      int
	name          *inputBuffer
	model         *inputBuffer
	baseURL       *inputBuffer
	apiKey        *inputBuffer
	types         []string
	typeIndex     int
	protocols     []string
	protocolIndex int
	errorText     string
	invalidFields map[providerEditorField]bool
	dropdownOpen  bool
	dropdownField providerEditorField
	dropdownIndex int
}

type providerEditorValidationError struct {
	index   int
	name    string
	fields  []providerEditorField
	message string
}

type pasteTarget int

const (
	pasteTargetNone pasteTarget = iota
	pasteTargetInput
	pasteTargetCreateModel
	pasteTargetProviderName
	pasteTargetProviderModel
	pasteTargetProviderBaseURL
	pasteTargetProviderAPIKey
)

func (e *providerEditorValidationError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

type App struct {
	ctrl   Controller
	proj   *Projection
	cmdlog *CmdLog

	cmdlogMu   sync.Mutex
	runtimeLog *runtimeLogBuffer
	crash      *crashLogger
	closing    atomic.Bool

	screenMu sync.RWMutex
	screen   tcell.Screen

	updateCh chan appUpdate

	minRuntimeLevel LogLevel
	workDir         string
	selectedSession session.ID
	sessionRows     []sessionListItem
	sessionCursor   int
	sessionScroll   int
	logCursor       int
	logViewStart    int
	focus           focusPane

	inputBuf *inputBuffer

	slashCompletion slashCompletionState

	pendingInputs     []CmdLogEntry
	sessionEventUnsub func()
	controlEventUnsub func()

	previewOpen     bool
	previewTitle    string
	previewTabs     []cmdLogPreviewTab
	previewTabIndex int
	previewScroll   int

	createDialog createSessionDialogState
	providerEdit providerEditorDialogState

	pasteActive bool
	pasteTarget pasteTarget
	pasteBuf    strings.Builder

	exitMu         sync.Mutex
	exitDone       chan struct{}
	exitLines      []string
	exitErr        error
	exitInProgress bool
}

type cmdLogPreviewTab struct {
	name    string
	display string
	copy    string
}

var clipboardWriteText = writeClipboardText
var newScreen = tcell.NewScreen

type appLayout struct {
	showSessions bool
	leftW        int
	rightX       int
	rightW       int
	contentY     int
	contentH     int
	logBoxY      int
	logBoxH      int
	approvalBoxY int
	approvalBoxH int
	inputBoxY    int
	inputBoxH    int
}

func NewApp(ctrl Controller, proj *Projection) *App {
	if proj == nil {
		proj = NewProjection(300, 0)
	}
	workDir, err := os.Getwd()
	if err != nil {
		workDir = "(unknown)"
	}
	a := &App{
		ctrl:       ctrl,
		proj:       proj,
		cmdlog:     NewCmdLog(800),
		runtimeLog: newRuntimeLogBuffer(800),
		updateCh:   make(chan appUpdate, 512),
		inputBuf:   newInputBuffer(),
		focus:      focusInput,
		logCursor:  0,
		workDir:    workDir,
	}
	if proj != nil {
		a.selectedSession = proj.SelectedSession()
	}
	a.rebuildSessionRows()
	return a
}

func (a *App) Run(ctx context.Context, eventLogPath string) (runErr error) {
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
			runErr = fmt.Errorf("tui panic: %v", recovered)
		}
	}()

	screen, err := newScreen()
	if err != nil {
		return err
	}
	if err := screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnablePaste()
	screen.SetStyle(tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite))

	a.screenMu.Lock()
	a.screen = screen
	a.screenMu.Unlock()
	defer func() {
		a.screenMu.Lock()
		a.screen = nil
		a.screenMu.Unlock()
	}()

	if a.ctrl != nil {
		if src, ok := a.ctrl.(session.OverviewSource); ok {
			if overview := src.Overview(); overview != nil {
				a.proj.SeedOverview(overview)
				a.rebuildSessionRows()
			}
		}
	}
	a.ensureSelectedSession()
	a.sessionCursor = a.selectedSessionIndex()
	a.loadSelectedSessionHistory(a.selectedSession)
	a.bindSelectedSessionLiveStream()
	a.bindControlLiveStream()

	a.redraw()
	for {
		select {
		case <-ctx.Done():
			a.closing.Store(true)
			return ctx.Err()
		case ev, ok := <-screen.EventQ():
			if !ok {
				return nil
			}
			if a.handleEvent(ctx, ev) {
				return nil
			}
		}
	}
}

func (a *App) handleEvent(ctx context.Context, ev tcell.Event) bool {
	switch e := ev.(type) {
	case *tcell.EventResize:
		a.redraw()
	case *tcell.EventInterrupt:
		a.drainUpdates()
		if a.closing.Load() {
			return true
		}
		a.redraw()
	case *tcell.EventPaste:
		a.handlePasteEvent(e)
		if a.closing.Load() {
			return true
		}
		a.redraw()
	case *tcell.EventKey:
		if a.handleKey(ctx, e) {
			return true
		}
		if a.closing.Load() {
			return true
		}
		if a.pasteActive {
			return false
		}
		a.redraw()
	}
	return false
}

func (a *App) handleKey(ctx context.Context, ev *tcell.EventKey) bool {
	if ev == nil {
		return false
	}
	if a.pasteActive {
		a.handlePasteKey(ev)
		return false
	}
	if a.providerEdit.open {
		return a.handleProviderEditorKey(ev)
	}
	if a.createDialog.open {
		return a.handleCreateDialogKey(ctx, ev)
	}
	if a.previewOpen {
		return a.handlePreviewKey(ev)
	}
	if ev.Key() == tcell.KeyCtrlC {
		if a.inputBuf != nil && a.inputBuf.Len() > 0 {
			a.inputBuf.Clear()
			a.refreshSlashCompletion()
			a.focus = focusInput
			return false
		}
		return a.forceExit("user interrupted")
	}
	if ev.Key() == tcell.KeyCtrlL {
		a.drainUpdates()
		return false
	}
	switch ev.Key() {
	case tcell.KeyTAB:
		if a.focus == focusInput && a.cycleSlashCompletion(1) {
			return false
		}
		if a.focus == focusSessions {
			a.focus = focusInput
			a.moveLogCursorToEnd()
		} else {
			a.focus = focusSessions
		}
		return false
	case tcell.KeyEscape:
		a.focus = focusInput
		return false
	}

	switch a.focus {
	case focusSessions:
		return a.handleSessionsKey(ctx, ev)
	case focusLog:
		return a.handleLogKey(ev)
	default:
		return a.handleInputKey(ctx, ev)
	}
}

func (a *App) handleSessionsKey(ctx context.Context, ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyUp:
		a.moveSelectedSession(-1)
	case tcell.KeyDown:
		a.moveSelectedSession(1)
	case tcell.KeyEnter:
		if a.currentSessionRow().Create {
			a.openCreateSessionDialog()
			return false
		}
		a.focus = focusInput
	case tcell.KeyRune:
		if ev.Str() == "+" {
			a.openCreateSessionDialog()
		}
	}
	return false
}

func (a *App) handlePreviewKey(ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyEscape, tcell.KeyEnter:
		a.closePreview()
	case tcell.KeyLeft:
		if a.previewTabIndex > 0 {
			a.previewTabIndex--
			a.resetPreviewScrollForCurrentTab()
		}
	case tcell.KeyRight:
		if a.previewTabIndex < len(a.previewTabs)-1 {
			a.previewTabIndex++
			a.resetPreviewScrollForCurrentTab()
		}
	case tcell.KeyUp:
		if a.previewScroll > 0 {
			a.previewScroll--
		}
	case tcell.KeyDown:
		a.previewScroll++
	case tcell.KeyPgUp:
		a.previewScroll -= 10
		if a.previewScroll < 0 {
			a.previewScroll = 0
		}
	case tcell.KeyPgDn:
		a.previewScroll += 10
	case tcell.KeyHome:
		a.previewScroll = 0
	case tcell.KeyEnd:
		a.previewScroll = 1 << 20
	case tcell.KeyRune:
		if strings.EqualFold(ev.Str(), "c") {
			a.copyPreviewCurrentTab()
		}
	}
	return false
}

func (a *App) handleCreateDialogKey(ctx context.Context, ev *tcell.EventKey) bool {
	if a.createDialog.dropdownOpen {
		a.handleCreateDialogDropdownKey(ev)
		return false
	}
	switch ev.Key() {
	case tcell.KeyEscape:
		a.closeCreateSessionDialog()
	case tcell.KeyTAB, tcell.KeyDown:
		a.moveCreateDialogField(1)
	case tcell.KeyUp:
		a.moveCreateDialogField(-1)
	case tcell.KeyLeft:
		a.handleCreateDialogLeft()
	case tcell.KeyRight:
		a.handleCreateDialogRight()
	case tcell.KeyEnter:
		a.handleCreateDialogEnter(ctx)
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		a.handleCreateDialogDeleteBackward()
	case tcell.KeyDelete, tcell.KeyCtrlD:
		a.handleCreateDialogDeleteForward()
	case tcell.KeyRune:
		if ev.Modifiers() == tcell.ModNone || ev.Modifiers() == tcell.ModShift {
			a.handleCreateDialogRune(ev.Str())
		}
	}
	return false
}

func (a *App) handleCreateDialogDropdownKey(ev *tcell.EventKey) {
	options := a.currentCreateDialogDropdownOptions()
	if len(options) == 0 {
		a.createDialog.dropdownOpen = false
		return
	}
	switch ev.Key() {
	case tcell.KeyEscape:
		a.createDialog.dropdownOpen = false
	case tcell.KeyUp:
		if a.createDialog.dropdownIndex > 0 {
			a.createDialog.dropdownIndex--
		}
	case tcell.KeyDown:
		if a.createDialog.dropdownIndex < len(options)-1 {
			a.createDialog.dropdownIndex++
		}
	case tcell.KeyEnter:
		a.applyCreateDialogDropdownSelection()
	}
}

func (a *App) handleProviderEditorKey(ev *tcell.EventKey) bool {
	if a.providerEdit.dropdownOpen {
		a.handleProviderEditorDropdownKey(ev)
		return false
	}
	switch ev.Key() {
	case tcell.KeyEscape:
		a.closeProviderEditorDialog()
	case tcell.KeyTAB, tcell.KeyDown:
		a.moveProviderEditorField(1)
	case tcell.KeyUp:
		a.moveProviderEditorField(-1)
	case tcell.KeyLeft:
		a.handleProviderEditorLeft()
	case tcell.KeyRight:
		a.handleProviderEditorRight()
	case tcell.KeyEnter:
		a.handleProviderEditorEnter()
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		a.handleProviderEditorDeleteBackward()
	case tcell.KeyDelete, tcell.KeyCtrlD:
		a.handleProviderEditorDeleteForward()
	case tcell.KeyRune:
		if ev.Modifiers() == tcell.ModNone || ev.Modifiers() == tcell.ModShift {
			a.handleProviderEditorRune(ev.Str())
		}
	}
	return false
}

func (a *App) handleProviderEditorDropdownKey(ev *tcell.EventKey) {
	options := a.currentProviderEditorDropdownOptions()
	if len(options) == 0 {
		a.providerEdit.dropdownOpen = false
		return
	}
	switch ev.Key() {
	case tcell.KeyEscape:
		a.providerEdit.dropdownOpen = false
	case tcell.KeyUp:
		if a.providerEdit.dropdownIndex > 0 {
			a.providerEdit.dropdownIndex--
		}
	case tcell.KeyDown:
		if a.providerEdit.dropdownIndex < len(options)-1 {
			a.providerEdit.dropdownIndex++
		}
	case tcell.KeyEnter:
		a.applyProviderEditorDropdownSelection()
	}
}

func (a *App) handleLogKey(ev *tcell.EventKey) bool {
	lines, height := a.currentLogLinesAndHeight()
	a.clampLogViewport(len(lines), height)
	switch ev.Key() {
	case tcell.KeyUp:
		if len(lines) > 0 && a.logCursor > 0 {
			a.logCursor--
			a.clampLogViewport(len(lines), height)
		}
	case tcell.KeyDown:
		if len(lines) == 0 || a.logCursor >= len(lines)-1 {
			a.focus = focusInput
			return false
		}
		a.logCursor++
		a.clampLogViewport(len(lines), height)
	case tcell.KeyPgUp:
		if len(lines) > 0 {
			a.logCursor -= 10
			if a.logCursor < 0 {
				a.logCursor = 0
			}
			a.clampLogViewport(len(lines), height)
		}
	case tcell.KeyPgDn:
		if len(lines) == 0 || a.logCursor >= len(lines)-1 {
			a.focus = focusInput
			return false
		}
		a.logCursor += 10
		if a.logCursor > len(lines)-1 {
			a.logCursor = len(lines) - 1
		}
		a.clampLogViewport(len(lines), height)
	case tcell.KeyEnd:
		a.moveLogCursorToEnd()
	case tcell.KeyHome:
		if len(lines) > 0 {
			a.logCursor = 0
			a.clampLogViewport(len(lines), height)
		}
	case tcell.KeyEnter:
		a.openPreviewForCurrentLogLine()
	}
	return false
}

func (a *App) handleInputKey(ctx context.Context, ev *tcell.EventKey) bool {
	if isInputNewlineKey(ev) {
		a.handleInputInsertNewline()
		return false
	}
	switch ev.Key() {
	case tcell.KeyEnter:
		a.refreshSlashCompletion()
		if a.slashCompletion.visible && !a.hasExactSlashCompletionSelection() {
			a.applySelectedSlashCompletion()
			return false
		}
		a.submitInput(ctx)
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		a.handleInputDeleteBackward()
	case tcell.KeyDelete, tcell.KeyCtrlD:
		a.handleInputDeleteForward()
	case tcell.KeyLeft:
		a.handleInputMoveLeft()
	case tcell.KeyRight:
		a.handleInputMoveRight()
	case tcell.KeyUp:
		if a.moveSlashCompletion(-1) {
			return false
		}
		if a.handleInputMoveUpLine() {
			return false
		}
		a.focusLogTail()
	case tcell.KeyDown:
		if a.moveSlashCompletion(1) {
			return false
		}
		if a.handleInputMoveDownLine() {
			return false
		}
	case tcell.KeyPgUp:
		if a.moveSlashCompletion(-1) {
			return false
		}
		a.focusLogTail()
	case tcell.KeyRune:
		if ev.Modifiers() == tcell.ModNone || ev.Modifiers() == tcell.ModShift {
			a.handleInputPaste(ev.Str())
		}
	}
	return false
}

func (a *App) redraw() {
	a.screenMu.RLock()
	screen := a.screen
	a.screenMu.RUnlock()
	if screen == nil {
		return
	}

	screen.Clear()
	screen.HideCursor()
	w, h := screen.Size()
	if w <= 0 || h <= 0 {
		screen.Show()
		return
	}

	a.ensureSelectedSession()
	a.rebuildSessionRows()
	a.clampSessionCursor()

	header := tuiHeaderText(a.workDir, a.selectedSession)
	drawText(screen, 0, 0, w, sanitizePreviewText(header), styleForFocus(a.focus == focusInput))

	layout := a.layoutForSize(w, h)

	if layout.showSessions {
		drawBox(screen, 0, layout.contentY, layout.leftW, layout.contentH, "Sessions", a.focus == focusSessions)
		a.drawSessions(screen, 1, layout.contentY+1, layout.leftW-2, layout.contentH-2)
	}
	drawBox(screen, layout.rightX, layout.logBoxY, layout.rightW, layout.logBoxH, "Log", a.focus == focusLog)
	if layout.approvalBoxH > 0 {
		drawBox(screen, layout.rightX, layout.approvalBoxY, layout.rightW, layout.approvalBoxH, "Approval", false)
	}
	drawBox(screen, layout.rightX, layout.inputBoxY, layout.rightW, layout.inputBoxH, "Input", a.focus == focusInput)

	a.drawLog(screen, layout.rightX+1, layout.logBoxY+1, layout.rightW-2, layout.logBoxH-2)
	if layout.approvalBoxH > 0 {
		a.drawApproval(screen, layout.rightX+1, layout.approvalBoxY+1, layout.rightW-2, layout.approvalBoxH-2)
	}
	a.drawInput(screen, layout.rightX+1, layout.inputBoxY+1, layout.rightW-2, layout.inputBoxH-2)
	if a.createDialog.open {
		a.drawCreateSessionDialog(screen, w, h)
	}
	if a.providerEdit.open {
		a.drawProviderEditorDialog(screen, w, h)
	}
	if a.previewOpen {
		a.drawPreview(screen, w, h)
	}
	screen.Show()
}

func tuiHeaderText(workDir string, currentSession session.ID) string {
	workDir = strings.TrimSpace(workDir)
	if workDir == "" {
		workDir = "(unknown)"
	}
	return fmt.Sprintf("nox  wd=%s  session=%d", workDir, currentSession)
}

func (a *App) drawSessions(screen tcell.Screen, x, y, width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	if len(a.sessionRows) == 0 {
		drawText(screen, x, y, width, "(no sessions)", tcell.StyleDefault.Foreground(tcell.ColorGray))
		return
	}
	if a.sessionCursor < a.sessionScroll {
		a.sessionScroll = a.sessionCursor
	}
	if a.sessionCursor >= a.sessionScroll+height {
		a.sessionScroll = a.sessionCursor - height + 1
	}
	if a.sessionScroll < 0 {
		a.sessionScroll = 0
	}
	for row := 0; row < height; row++ {
		idx := a.sessionScroll + row
		if idx >= len(a.sessionRows) {
			return
		}
		item := a.sessionRows[idx]
		prefix := "  "
		style := tcell.StyleDefault
		if idx == a.sessionCursor {
			prefix = "> "
			style = style.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite)
		} else if !item.Create && item.ID == a.selectedSession {
			prefix = "* "
		}
		drawText(screen, x, y+row, width, prefix+sanitizePreviewText(item.Text), style)
	}
}

func (a *App) drawLog(screen tcell.Screen, x, y, width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	view := a.renderLogView(width)
	if len(view) == 0 {
		drawText(screen, x, y, width, "(no log entries)", tcell.StyleDefault.Foreground(tcell.ColorGray))
		return
	}
	a.clampLogViewport(len(view), height)
	start := a.logViewStart
	end := start + height
	if end > len(view) {
		end = len(view)
	}
	row := 0
	for idx, line := range view[start:end] {
		style := normalizeTUIStyle(line.Style)
		if a.focus == focusLog && start+idx == a.logCursor {
			style = style.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite)
		}
		drawTaggedText(screen, x, y+row, width, sanitizePreviewText(line.Text), style)
		row++
	}
}

func (a *App) drawInput(screen tcell.Screen, x, y, width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	visible := a.inputBuf.VisibleText()
	if visible == "" {
		visible = "Type a message or /help"
		drawText(screen, x, y, width, visible, tcell.StyleDefault.Foreground(tcell.ColorGray))
		if a.shouldShowInputCursor() {
			screen.ShowCursor(x, y)
		}
		return
	}
	lines := renderInputLines(a.inputBuf.RenderSegments(), width)
	for row := 0; row < height && row < len(lines); row++ {
		drawStyledInputLine(screen, x, y+row, width, lines[row])
	}
	a.drawSlashCompletion(screen, x, y, width)
	if a.shouldShowInputCursor() {
		cursorX, cursorY, ok := wrappedCursorPosition(visible, a.inputBuf.Cursor(), width)
		if ok && cursorY < height {
			screen.ShowCursor(x+cursorX, y+cursorY)
		}
	}
}

func (a *App) drawApproval(screen tcell.Screen, x, y, width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	lines := a.renderApprovalLines(width)
	if len(lines) == 0 {
		return
	}
	contentHeight := max(height-1, 0)
	for row := 0; row < contentHeight; row++ {
		if row >= len(lines) {
			drawText(screen, x, y+row, width, "", tcell.StyleDefault)
			continue
		}
		drawText(screen, x, y+row, width, sanitizePreviewText(lines[row]), tcell.StyleDefault)
	}
	drawTaggedText(screen, x, y+height-1, width, approvalFooterText(), tcell.StyleDefault)
}

func approvalFooterText() string {
	return "[green:-:b]/approve [reason][-] | [red:-:b]/reject [reason][-]"
}

func (a *App) approvalPrimaryLine(current PendingApproval) string {
	switch strings.ToLower(strings.TrimSpace(current.Tool)) {
	case "terminal":
		pid, _ := numberToIntLike(current.Input["pid"])
		command, _ := current.Input["content"].(string)
		command = compactSnippet(command, 160)
		switch {
		case pid > 0 && command != "":
			return fmt.Sprintf("command (pid=%d): %s", pid, strconv.Quote(command))
		case command != "":
			return "command: " + strconv.Quote(command)
		}
	case "filesystem":
		method, _ := current.Input["method"].(string)
		path, _ := current.Input["path"].(string)
		method = strings.TrimSpace(method)
		path = strings.TrimSpace(path)
		switch {
		case method != "" && path != "":
			return fmt.Sprintf("target: %s %s", method, path)
		case path != "":
			return "target: " + path
		}
	case "code_move":
		from, _ := current.Input["from"].(string)
		to, _ := current.Input["to"].(string)
		if strings.TrimSpace(from) == "" {
			from, _ = current.Input["from_path"].(string)
		}
		if strings.TrimSpace(to) == "" {
			to, _ = current.Input["to_path"].(string)
		}
		from = strings.TrimSpace(from)
		to = strings.TrimSpace(to)
		switch {
		case from != "" && to != "":
			return fmt.Sprintf("target: %s -> %s", from, to)
		case from != "":
			return "target: " + from
		case to != "":
			return "target: " + to
		}
	case "web":
		rawURL, _ := current.Input["url"].(string)
		rawURL = strings.TrimSpace(rawURL)
		if rawURL != "" {
			return "url: " + compactSnippet(rawURL, 160)
		}
		query, _ := current.Input["query"].(string)
		query = strings.TrimSpace(query)
		if query != "" {
			return "query: " + strconv.Quote(compactSnippet(query, 160))
		}
	}
	if line := approvalScopeTargetLine(current); line != "" {
		return line
	}
	if actionText := strings.TrimSpace(current.Action); actionText != "" {
		return "action: " + compactSnippet(strings.ReplaceAll(actionText, "\n", " "), 160)
	}
	return "tool: " + fallbackApprovalField(current.Tool, "(unknown)")
}

func (a *App) renderLogLines(width int) []string {
	view := a.renderLogView(width)
	lines := make([]string, 0, len(view))
	for _, line := range view {
		lines = append(lines, plainTUIViewText(line.Text))
	}
	return lines
}

func (a *App) renderApprovalLines(width int) []string {
	if width < 1 {
		width = 1
	}
	current, ok := a.selectedPendingApproval()
	if !ok {
		return nil
	}

	parts := []string{a.approvalPrimaryLine(current)}
	if approvalLine := a.approvalModeLine(current); approvalLine != "" {
		parts = append(parts, approvalLine)
	}
	if targetLine := approvalScopeTargetLine(current); targetLine != "" && targetLine != parts[0] {
		parts = append(parts, targetLine)
	}
	parts = append(parts, fmt.Sprintf("reason: %s", fallbackApprovalField(current.Reason, "(none)")))

	lines := make([]string, 0, len(parts)*2)
	for _, part := range parts {
		lines = append(lines, wrapPlainText(part, width)...)
	}
	return lines
}

func fallbackApprovalField(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func (a *App) selectedPendingApproval() (PendingApproval, bool) {
	if a == nil || a.proj == nil {
		return PendingApproval{}, false
	}
	approvals := a.proj.SnapshotPendingApprovals()
	if len(approvals) == 0 {
		return PendingApproval{}, false
	}
	if a.selectedSession != 0 {
		for _, approval := range approvals {
			if approval.SessionID == a.selectedSession {
				return approval, true
			}
		}
	}
	return PendingApproval{}, false
}

func (a *App) approvalModeLine(current PendingApproval) string {
	switch {
	case a.isSingleUseNetworkApproval(current):
		return "approval: single-use network access"
	case strings.EqualFold(strings.TrimSpace(current.Target), "supervisor"):
		return "approval: persistent scope expansion"
	case strings.EqualFold(strings.TrimSpace(current.Target), "user"):
		return "approval: direct user approval"
	default:
		return ""
	}
}

func (a *App) isSingleUseNetworkApproval(current PendingApproval) bool {
	if strings.Contains(strings.ToLower(strings.TrimSpace(current.Reason)), "network denied by scope") {
		if sess, ok := a.selectedApprovalSessionSnapshot(current.SessionID); ok {
			return sess.Scope.Network != session.NetworkAllow && current.Scope.Network == session.NetworkAllow &&
				sess.Scope.Perms == current.Scope.Perms && stringSlicesEqual(sess.Scope.Paths, current.Scope.Paths)
		}
		return current.Scope.Network == session.NetworkAllow
	}
	if sess, ok := a.selectedApprovalSessionSnapshot(current.SessionID); ok {
		return sess.Scope.Network != session.NetworkAllow && current.Scope.Network == session.NetworkAllow &&
			sess.Scope.Perms == current.Scope.Perms && stringSlicesEqual(sess.Scope.Paths, current.Scope.Paths)
	}
	return false
}

func (a *App) selectedApprovalSessionSnapshot(sid session.ID) (*session.Session, bool) {
	if a == nil || a.proj == nil || sid == 0 {
		return nil, false
	}
	for _, item := range a.proj.SnapshotSessions() {
		if item != nil && item.ID == sid {
			return item, true
		}
	}
	return nil, false
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func approvalScopeTargetLine(current PendingApproval) string {
	if rawURL, _ := current.Input["url"].(string); strings.TrimSpace(rawURL) != "" {
		return ""
	}
	if query, _ := current.Input["query"].(string); strings.TrimSpace(query) != "" {
		return ""
	}
	if cwd, _ := current.Input["cwd"].(string); strings.TrimSpace(cwd) != "" {
		return "pwd: " + compactSnippet(strings.TrimSpace(cwd), 160)
	}
	for _, path := range current.Scope.Paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		return "pwd: " + compactSnippet(path, 160)
	}
	return ""
}

func drawStyledInputLine(screen tcell.Screen, x, y, width int, line []styledGlyph) {
	if screen == nil || width <= 0 {
		return
	}
	for i := 0; i < width; i++ {
		screen.SetContent(x+i, y, ' ', nil, tcell.StyleDefault)
	}
	col := 0
	for _, glyph := range line {
		if col >= width {
			break
		}
		_, drawnWidth := screen.Put(x+col, y, glyph.text, glyph.style)
		if drawnWidth <= 0 {
			drawnWidth = glyph.width
		}
		if drawnWidth <= 0 {
			drawnWidth = 1
		}
		col += drawnWidth
	}
}

func renderInputLines(segments []inputRenderSegment, width int) [][]styledGlyph {
	if width <= 0 {
		return nil
	}
	lines := [][]styledGlyph{nil}
	col := 0
	for _, seg := range segments {
		style := styleForInputSegment(seg)
		forEachDisplayCluster(seg.text, func(cluster displayCluster) bool {
			if cluster.text == "\n" {
				lines = append(lines, nil)
				col = 0
				return true
			}
			if cluster.width > 0 && col+cluster.width > width && col > 0 {
				lines = append(lines, nil)
				col = 0
			}
			lines[len(lines)-1] = append(lines[len(lines)-1], styledGlyph{text: cluster.text, width: cluster.width, style: style})
			col += cluster.width
			if col >= width {
				lines = append(lines, nil)
				col = 0
			}
			return true
		})
	}
	if len(lines) > 1 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func styleForInputSegment(seg inputRenderSegment) tcell.Style {
	if seg.placeholder {
		return tcell.StyleDefault.Foreground(tcell.ColorDarkCyan)
	}
	return tcell.StyleDefault
}

func (a *App) renderLogView(width int) []logRenderLine {
	a.cmdlogMu.Lock()
	defer a.cmdlogMu.Unlock()
	return a.renderLogViewLocked(width)
}

func (a *App) renderLogViewLocked(width int) []logRenderLine {
	entries := a.logEntriesForSelection()
	view := make([]logRenderLine, 0, len(entries)*2)
	for idx, entry := range entries {
		lineStyle := styleForCmdLogEntry(entry)
		for _, line := range FormatCmdLogEntryLines(entry, width) {
			view = append(view, logRenderLine{
				Text:       line,
				EntryIndex: idx,
				Style:      lineStyle,
			})
		}
	}
	return view
}

func styleForCmdLogEntry(entry CmdLogEntry) tcell.Style {
	style := tcell.StyleDefault
	switch entry.Kind {
	case CmdLogDiscarded:
		style = style.Foreground(tcell.ColorGray).StrikeThrough(true)
	}
	return style
}

func normalizeTUIStyle(style tcell.Style) tcell.Style {
	base := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	if style.GetForeground() == tcell.ColorDefault {
		style = style.Foreground(base.GetForeground())
	}
	if style.GetBackground() == tcell.ColorDefault {
		style = style.Background(base.GetBackground())
	}
	return style
}

func (a *App) logEntriesForSelection() []CmdLogEntry {
	entries := make([]CmdLogEntry, 0, 64)
	for _, entry := range filterCmdLogEntriesForSession(a.cmdlog.Snapshot(), a.selectedSession) {
		entries = append(entries, entry)
	}
	for _, pending := range a.pendingInputs {
		if cmdLogEntryMatchesSession(pending, a.selectedSession) {
			entries = append(entries, pending)
		}
	}
	return entries
}

func (a *App) focusLabel() string {
	switch a.focus {
	case focusSessions:
		return "sessions"
	case focusLog:
		return "log"
	default:
		return "input"
	}
}

func (a *App) requestSafeExit(reason string) bool {
	if a == nil {
		return true
	}
	if a.ctrl != nil {
		a.startManagedSafeExit(reason)
		return false
	}
	a.closing.Store(true)
	return true
}

func (a *App) forceExit(reason string) bool {
	if a == nil {
		return true
	}
	if a.ctrl != nil {
		a.startManagedForceExit(reason)
		return false
	}
	a.closing.Store(true)
	return true
}

func (a *App) RequestForceExit(reason string) {
	if a.forceExit(reason) {
		a.interrupt()
	}
}

func formatExitBlockerLines(ids []session.ID) []string {
	if len(ids) == 0 {
		return nil
	}
	lines := make([]string, 0, len(ids))
	for _, sid := range ids {
		if sid == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("session %d", sid))
	}
	return lines
}

func (a *App) startManagedForceExit(reason string) {
	if a == nil || a.ctrl == nil {
		return
	}
	a.exitMu.Lock()
	if a.exitInProgress {
		a.exitMu.Unlock()
		return
	}
	done := make(chan struct{})
	a.exitInProgress = true
	a.exitDone = done
	a.exitLines = nil
	a.exitErr = nil
	a.exitMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		blockers, err := a.ctrl.ForceExit(ctx, reason)
		a.exitMu.Lock()
		a.exitLines = formatExitBlockerLines(blockers)
		a.exitErr = err
		a.exitInProgress = false
		a.exitMu.Unlock()
		a.closing.Store(true)
		a.interrupt()
		close(done)
	}()
}

func (a *App) startManagedSafeExit(reason string) {
	if a == nil || a.ctrl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		blockers, err := a.ctrl.SafeExit(ctx, reason)
		update := safeExitResultUpdate{
			lines: formatExitBlockerLines(blockers),
		}
		if err != nil {
			update.errText = err.Error()
		} else if len(blockers) == 0 {
			update.shouldQuit = true
		}
		a.postUpdate(appUpdate{safeExit: &update})
	}()
}

func (a *App) WaitForPendingExit() ([]string, error) {
	if a == nil {
		return nil, nil
	}
	a.exitMu.Lock()
	done := a.exitDone
	a.exitMu.Unlock()
	if done == nil {
		return nil, nil
	}
	<-done
	a.exitMu.Lock()
	defer a.exitMu.Unlock()
	return append([]string(nil), a.exitLines...), a.exitErr
}

func (a *App) bindSelectedSessionLiveStream() {
	if a == nil {
		return
	}
	if a.sessionEventUnsub != nil {
		a.sessionEventUnsub()
		a.sessionEventUnsub = nil
	}
	sid := a.selectedSession
	if sid == 0 {
		return
	}
	src, ok := a.ctrl.(sessionEventSource)
	if !ok {
		return
	}
	ch, unsub := src.SubscribeSessionEvents(sid, 128)
	a.sessionEventUnsub = unsub
	go func(bound session.ID, eventCh <-chan event.Event) {
		for evt := range eventCh {
			a.postUpdate(appUpdate{projection: &projectionEventUpdate{sessionID: bound, evt: evt}})
		}
	}(sid, ch)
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
	go func(eventCh <-chan event.Event) {
		for evt := range eventCh {
			a.postUpdate(appUpdate{projection: &projectionEventUpdate{syncOverview: a.shouldSyncProjectionFromOverviewForEvent(evt), evt: evt}})
		}
	}(ch)
}

func (a *App) postUpdate(update appUpdate) {
	select {
	case a.updateCh <- update:
	default:
	}
	a.interrupt()
}

func (a *App) interrupt() {
	a.screenMu.RLock()
	screen := a.screen
	a.screenMu.RUnlock()
	if screen == nil {
		return
	}
	select {
	case screen.EventQ() <- tcell.NewEventInterrupt(nil):
	default:
	}
}

func (a *App) drainUpdates() {
	for _, entry := range a.runtimeLog.Drain() {
		a.appendCmdLogNoRefresh(entry)
	}
	for {
		select {
		case update := <-a.updateCh:
			if update.projection != nil {
				a.applyProjectionEventUpdate(*update.projection)
			}
			if update.command != nil {
				a.applyCommandResult(*update.command)
			}
			if update.create != nil {
				a.applySessionCreateResult(*update.create)
			}
			if update.safeExit != nil {
				a.applySafeExitResult(*update.safeExit)
			}
		default:
			return
		}
	}
}

func (a *App) applyProjectionEventUpdate(update projectionEventUpdate) {
	if a == nil || a.proj == nil {
		return
	}
	if update.syncOverview {
		a.syncProjectionFromControllerOverview()
	}
	if !a.proj.ApplyIfNew(update.evt) {
		return
	}
	if text := a.proj.PendingUserMessage(update.evt); text != "" {
		a.clearPendingInputByText(text)
	}
	if update.sessionID != 0 {
		a.syncPendingInputsFromProjection(update.sessionID)
	}
	a.appendCmdLogs(a.proj.EventToCmdLogEntries(update.evt))
	a.rebuildSessionRows()
}

func (a *App) syncProjectionFromControllerOverview() {
	if a == nil || a.proj == nil {
		return
	}
	if src, ok := a.ctrl.(session.OverviewSource); ok {
		if overview := src.Overview(); overview != nil {
			a.proj.SeedOverview(overview)
		}
	}
}

func (a *App) loadSelectedSessionHistory(sid session.ID) {
	if a == nil || a.proj == nil || sid == 0 {
		return
	}
	src, ok := a.ctrl.(sessionHistoricalEventSource)
	if !ok {
		return
	}
	events, err := src.SessionHistoricalEvents(sid)
	if err != nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: sid, Text: err.Error()})
		return
	}
	for _, evt := range events {
		if a.proj.ApplyIfNew(evt) {
			a.appendCmdLogs(a.proj.EventToCmdLogEntries(evt))
		}
	}
	a.syncPendingInputsFromProjection(sid)
}

func (a *App) shouldSyncProjectionFromOverviewForEvent(evt event.Event) bool {
	switch evt.Type {
	case event.TypeSessionCreated,
		event.TypeSessionDeleted,
		event.TypePatchApplied,
		event.TypeSessionStatusChanged:
		return true
	default:
		return false
	}
}

func (a *App) ensureSelectedSession() {
	if a == nil || a.proj == nil {
		return
	}
	if a.selectedSession != 0 && a.proj.HasSession(a.selectedSession) {
		return
	}
	items := a.snapshotSessionsSorted()
	if len(items) == 0 {
		a.selectedSession = 0
		a.proj.SelectSession(0)
		return
	}
	a.selectedSession = items[0].ID
	a.proj.SelectSession(a.selectedSession)
}

func (a *App) selectedSessionIndex() int {
	for i, item := range a.sessionRows {
		if !item.Create && item.ID == a.selectedSession {
			return i
		}
	}
	return 0
}

func (a *App) clampSessionCursor() {
	if len(a.sessionRows) == 0 {
		a.sessionCursor = 0
		return
	}
	if a.sessionCursor < 0 {
		a.sessionCursor = 0
	}
	if a.sessionCursor >= len(a.sessionRows) {
		a.sessionCursor = len(a.sessionRows) - 1
	}
}

func (a *App) currentSessionRow() sessionListItem {
	if len(a.sessionRows) == 0 {
		return sessionListItem{}
	}
	a.clampSessionCursor()
	return a.sessionRows[a.sessionCursor]
}

func (a *App) moveSelectedSession(delta int) {
	if len(a.sessionRows) == 0 {
		return
	}
	nextCursor := a.sessionCursor + delta
	if nextCursor < 0 {
		nextCursor = 0
	}
	if nextCursor >= len(a.sessionRows) {
		nextCursor = len(a.sessionRows) - 1
	}
	a.sessionCursor = nextCursor
	row := a.sessionRows[nextCursor]
	if row.Create {
		return
	}
	next := row.ID
	if next == a.selectedSession {
		return
	}
	a.selectedSession = next
	a.proj.SelectSession(next)
	a.resetLogViewport()
	a.loadSelectedSessionHistory(next)
	a.bindSelectedSessionLiveStream()
}

func (a *App) rebuildSessionRows() {
	keepCreateCursor := false
	if len(a.sessionRows) > 0 && a.sessionCursor >= 0 && a.sessionCursor < len(a.sessionRows) && a.sessionRows[a.sessionCursor].Create {
		keepCreateCursor = true
	}
	items := a.snapshotSessionsSorted()
	rows := make([]sessionListItem, 0, len(items)+1)
	rows = append(rows, sessionListItem{Text: "+ session", Create: true})
	for _, sess := range items {
		state := string(sess.Status)
		status := a.proj.SnapshotAgentStatus(sess.ID)
		if sess.Status == session.StatusRunning && status.State != "" {
			state = string(status.State)
		}
		text := fmt.Sprintf("%d [%s] %s", sess.ID, state, strings.TrimSpace(sess.Summary))
		rows = append(rows, sessionListItem{ID: sess.ID, Text: text})
	}
	a.sessionRows = rows
	if a.selectedSession != 0 {
		found := false
		for _, row := range rows {
			if !row.Create && row.ID == a.selectedSession {
				found = true
				break
			}
		}
		if !found {
			a.selectedSession = 0
			if a.proj != nil {
				a.proj.SelectSession(0)
			}
		}
	}
	a.ensureSelectedSession()
	if keepCreateCursor {
		a.sessionCursor = 0
	} else {
		a.sessionCursor = a.selectedSessionIndex()
	}
}

func (a *App) snapshotSessionsSorted() []*session.Session {
	if a == nil || a.proj == nil {
		return nil
	}
	return a.proj.SnapshotSessions()
}

func (a *App) appendCmdLog(e CmdLogEntry) {
	e = a.sanitizeCmdLogEntryForDisplay(e)
	a.cmdlogMu.Lock()
	defer a.cmdlogMu.Unlock()
	prevViewLen := len(a.renderLogViewLocked(a.currentLogWidth()))
	atTail := a.isLogAtTailForTotal(prevViewLen)
	a.cmdlog.AppendTracked(e)
	if a.focus != focusLog || atTail {
		a.moveLogCursorToEndLocked()
	}
}

func (a *App) appendCmdLogNoRefresh(e CmdLogEntry) bool {
	a.appendCmdLog(e)
	return true
}

func (a *App) appendCmdLogs(entries []CmdLogEntry) {
	for _, entry := range entries {
		a.appendCmdLog(entry)
	}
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

func (a *App) shouldQueuePendingInput(cmd Command) bool {
	if a == nil || a.proj == nil || cmd.Kind != CmdSAY || cmd.SID == 0 {
		return false
	}
	status := a.proj.SnapshotAgentStatus(cmd.SID)
	return status.State == "working"
}

func (a *App) setPendingInput(cmd Command) {
	text := strings.TrimSpace(cmd.Text)
	if text == "" {
		return
	}
	a.pendingInputs = append(a.pendingInputs, a.sanitizeCmdLogEntryForDisplay(CmdLogEntry{
		Kind: CmdLogPending,
		SID:  cmd.SID,
		Text: "User: " + text,
		Body: text,
	}))
}

func (a *App) clearPendingInputByText(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	for i, entry := range a.pendingInputs {
		if strings.TrimSpace(entry.Text) == text {
			a.pendingInputs = append(a.pendingInputs[:i], a.pendingInputs[i+1:]...)
			return true
		}
	}
	return false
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

func (a *App) submitInput(ctx context.Context) {
	if a.inputBuf.HasAttachmentPlaceholder() {
		a.submitInputWithAttachments(ctx)
		return
	}
	text := strings.TrimSpace(a.inputBuf.SubmitText())
	if text == "" {
		return
	}
	cmd, err := ParseCommandInContext(text, a.selectedSession)
	if err != nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: fmt.Sprintf("parse error: %v", err)})
		return
	}
	if cmd.Kind == CmdHELP {
		for _, line := range helpLines() {
			a.appendCmdLog(CmdLogEntry{Kind: CmdLogHint, SID: a.selectedSession, Text: line})
		}
		a.inputBuf.Clear()
		a.refreshSlashCompletion()
		return
	}
	if cmd.Kind == CmdEXIT {
		if cmd.Force {
			a.forceExit("user forced exit")
		} else {
			a.requestSafeExit("user requested exit")
		}
		a.inputBuf.Clear()
		a.refreshSlashCompletion()
		return
	}

	queuePending := a.shouldQueuePendingInput(cmd)
	if cmd.Kind == CmdSAY {
		if queuePending {
			a.setPendingInput(cmd)
		}
	}
	if a.proj != nil && cmd.SID != 0 {
		a.proj.TouchSessionOrder(cmd.SID)
		a.rebuildSessionRows()
	}

	a.inputBuf.Clear()
	a.refreshSlashCompletion()
	go func(callCtx context.Context, submitted Command, queued bool) {
		errText := a.invokeCommand(callCtx, submitted)
		a.postUpdate(appUpdate{command: &commandResultUpdate{
			cmd:          submitted,
			queuePending: queued,
			errText:      errText,
		}})
	}(ctx, cmd, queuePending)
}

func (a *App) submitInputWithAttachments(ctx context.Context) {
	if a == nil || a.inputBuf == nil {
		return
	}
	if a.ctrl == nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: "no controller connected"})
		return
	}
	if a.selectedSession == 0 {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: "no session selected"})
		return
	}
	parts, refs, err := a.inputBuf.BuildParts(func(path string) (content.Part, string, error) {
		return a.ctrl.ImportSessionAttachment(ctx, a.selectedSession, path)
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			var importErr *attachmentImportError
			if errors.As(err, &importErr) && strings.TrimSpace(importErr.Path()) != "" {
				a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: fmt.Sprintf("attachment file no longer exists: %s", strings.TrimSpace(importErr.Path()))})
			} else {
				a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: "attachment file no longer exists"})
			}
			a.inputBuf.Clear()
			a.refreshSlashCompletion()
			return
		}
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: err.Error()})
		return
	}
	if !content.HasUsableParts(parts) {
		return
	}
	type sessionInputPartDescriber interface {
		DescribeSessionInputParts(ctx context.Context, sid session.ID, parts []content.Part) ([]string, error)
	}
	if describer, ok := a.ctrl.(sessionInputPartDescriber); ok {
		hints, hintErr := describer.DescribeSessionInputParts(ctx, a.selectedSession, parts)
		if hintErr == nil {
			for _, line := range hints {
				a.appendCmdLog(CmdLogEntry{Kind: CmdLogHint, SID: a.selectedSession, Text: line})
			}
		}
	}
	cmd := Command{
		Kind: CmdSAY,
		SID:  a.selectedSession,
		Text: strings.TrimSpace(content.PartsSummary(parts)),
	}
	queuePending := a.shouldQueuePendingInput(cmd)
	if queuePending {
		a.setPendingInput(cmd)
	}
	if a.proj != nil {
		a.proj.TouchSessionOrder(cmd.SID)
		a.rebuildSessionRows()
	}
	a.inputBuf.Clear()
	a.refreshSlashCompletion()
	go func(callCtx context.Context, submitted Command, queued bool, sendParts []content.Part, cleanupRefs []string) {
		errText := ""
		if err := a.ctrl.SaySessionParts(callCtx, submitted.SID, sendParts); err != nil {
			errText = err.Error()
			for _, ref := range cleanupRefs {
				_ = a.ctrl.DiscardSessionAttachment(context.Background(), submitted.SID, ref)
			}
		}
		a.postUpdate(appUpdate{command: &commandResultUpdate{
			cmd:          submitted,
			queuePending: queued,
			errText:      errText,
		}})
	}(ctx, cmd, queuePending, content.CloneParts(parts), append([]string(nil), refs...))
}

func (a *App) invokeCommand(ctx context.Context, cmd Command) string {
	if a.ctrl == nil {
		return "no controller connected"
	}
	switch cmd.Kind {
	case CmdSAY:
		if err := a.ctrl.SaySession(ctx, cmd.SID, cmd.Text); err != nil {
			return err.Error()
		}
	case CmdCONTINUE:
		if err := a.ctrl.ContinueSession(ctx, cmd.SID); err != nil {
			return err.Error()
		}
	case CmdSTOP:
		if err := a.ctrl.StopSession(ctx, cmd.SID, cmd.Text); err != nil {
			return err.Error()
		}
	case CmdINTERRUPT:
		if err := a.ctrl.InterruptSession(ctx, cmd.SID, cmd.Text); err != nil {
			return err.Error()
		}
	case CmdCHECK:
		if err := a.ctrl.CheckSession(ctx, cmd.SID); err != nil {
			return err.Error()
		}
	case CmdCOMPRESS:
		if err := a.ctrl.CompressSession(ctx, cmd.SID, cmd.TargetTokens); err != nil {
			return err.Error()
		}
	case CmdDELETE:
		if err := a.ctrl.DeleteSession(ctx, cmd.SID, cmd.Recursive); err != nil {
			return err.Error()
		}
	case CmdPROVIDER:
		model := ""
		for _, provider := range a.availableProviderChoices() {
			if strings.EqualFold(strings.TrimSpace(provider.ProviderName), strings.TrimSpace(cmd.ProviderName)) {
				model = strings.TrimSpace(provider.Model)
				break
			}
		}
		if err := a.ctrl.SetSessionProvider(ctx, cmd.SID, cmd.ProviderName, model); err != nil {
			return err.Error()
		}
	case CmdAPPROVE:
		if err := a.ctrl.ApproveUserTool(ctx, cmd.SID, cmd.ActionID, cmd.Text); err != nil {
			return err.Error()
		}
	case CmdREJECT:
		if err := a.ctrl.RejectUserTool(ctx, cmd.SID, cmd.ActionID, cmd.Text); err != nil {
			return err.Error()
		}
	}
	return ""
}

func (a *App) applyCommandResult(update commandResultUpdate) {
	if update.errText == "" {
		return
	}
	if update.cmd.SID != 0 {
		a.syncProjectionFromControllerOverview()
		a.rebuildSessionRows()
	}
	if update.queuePending {
		a.clearPendingInputByText(update.cmd.Text)
	}
	a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: update.cmd.SID, Text: update.errText})
}

func (a *App) applySafeExitResult(update safeExitResultUpdate) {
	if a == nil {
		return
	}
	if update.shouldQuit {
		a.closing.Store(true)
		a.interrupt()
		return
	}
	if strings.TrimSpace(update.errText) != "" {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: update.errText})
		return
	}
	if len(update.lines) == 0 {
		return
	}
	a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: "cannot exit: sessions not at safe point"})
	for _, line := range update.lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, SID: a.selectedSession, Text: line})
	}
}

func (a *App) openCreateSessionDialog() {
	summary := newSessionSummaryFromInput(a.inputBuf.SubmitText())
	providers := a.availableProviderChoices()
	defaultRole := session.RoleWorker
	defaultProviderName, defaultModel := a.defaultProviderSelection()
	providerIndex := 0
	if len(providers) > 0 {
		for i, item := range providers {
			if strings.EqualFold(strings.TrimSpace(item.ProviderName), strings.TrimSpace(defaultProviderName)) {
				providerIndex = i
				break
			}
		}
	}
	model := defaultModel
	if len(providers) > 0 && providerIndex >= 0 && providerIndex < len(providers) && strings.TrimSpace(providers[providerIndex].Model) != "" {
		model = providers[providerIndex].Model
	}
	if strings.TrimSpace(model) == "" {
		model = defaultModel
	}
	a.createDialog = createSessionDialogState{
		open:          true,
		field:         createFieldRole,
		summary:       summary,
		model:         newInputBuffer(),
		roles:         []session.Role{session.RoleWorker, session.RoleReviewer, session.RoleSupervisor},
		roleIndex:     0,
		providers:     providers,
		providerIndex: providerIndex,
	}
	for i, role := range a.createDialog.roles {
		if role == defaultRole {
			a.createDialog.roleIndex = i
			break
		}
	}
	a.createDialog.model.SetPlainText(model)
}

func (a *App) closeCreateSessionDialog() {
	a.createDialog = createSessionDialogState{}
}

func providerEditorFieldLabel(field providerEditorField) string {
	switch field {
	case providerEditorName:
		return "Name"
	case providerEditorType:
		return "Type"
	case providerEditorProtocol:
		return "Protocol"
	case providerEditorModel:
		return "Model"
	case providerEditorBaseURL:
		return "BaseURL"
	case providerEditorAPIKey:
		return "API Key"
	default:
		return ""
	}
}

func (a *App) clearProviderEditorValidationState() {
	if a == nil {
		return
	}
	a.providerEdit.invalidFields = nil
}

func (a *App) markProviderEditorValidation(fields []providerEditorField) {
	if a == nil {
		return
	}
	if len(fields) == 0 {
		a.providerEdit.invalidFields = nil
		return
	}
	a.providerEdit.invalidFields = make(map[providerEditorField]bool, len(fields))
	for _, field := range fields {
		a.providerEdit.invalidFields[field] = true
	}
}

func (a *App) applyProviderEditorValidationError(err *providerEditorValidationError) {
	if a == nil || err == nil {
		return
	}
	if err.index >= 0 && err.index < len(a.providerEdit.providers) {
		a.providerEdit.selected = err.index
		a.loadProviderEditorSelection()
	}
	a.markProviderEditorValidation(err.fields)
	a.providerEdit.errorText = err.Error()
}

func (a *App) openProviderEditorDialog() {
	providers, err := noxconfig.LoadUserProviders()
	state := providerEditorDialogState{
		open:      true,
		field:     providerEditorSelect,
		name:      newInputBuffer(),
		model:     newInputBuffer(),
		baseURL:   newInputBuffer(),
		apiKey:    newInputBuffer(),
		types:     []string{"openai", "deepseek", "human", "mock"},
		protocols: []string{string(noxconfig.ProviderProtocolChatCompletions), string(noxconfig.ProviderProtocolResponses)},
	}
	if err != nil {
		state.errorText = err.Error()
	}
	if len(providers) == 0 {
		providers = []noxconfig.ProviderConfig{{}}
	}
	state.providers = providers
	state.baseProviders = append([]noxconfig.ProviderConfig(nil), providers...)
	state.selected = 0
	state.invalidFields = nil
	a.providerEdit = state
	a.loadProviderEditorSelection()
}

func (a *App) closeProviderEditorDialog() {
	a.providerEdit = providerEditorDialogState{}
}

func (a *App) createSession(ctx context.Context, summary string, role session.Role, providerName string, model string) {
	if a == nil {
		return
	}
	if a.ctrl == nil {
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: "no controller connected"})
		return
	}
	go func(callCtx context.Context, createSummary string, createRole session.Role, createProviderName string, createModel string) {
		sid, err := a.ctrl.CreateSession(callCtx, createSummary, createRole, createProviderName, createModel)
		update := sessionCreateResultUpdate{
			sid:     sid,
			summary: createSummary,
		}
		if err != nil {
			update.errText = err.Error()
		}
		a.postUpdate(appUpdate{create: &update})
	}(ctx, summary, role, providerName, model)
}

func (a *App) applySessionCreateResult(update sessionCreateResultUpdate) {
	if update.errText != "" {
		if a.createDialog.open {
			a.createDialog.summary = update.summary
		} else {
			a.inputBuf.SetPlainText(update.summary)
		}
		a.appendCmdLog(CmdLogEntry{Kind: CmdLogError, Text: update.errText})
		return
	}
	if update.sid == 0 {
		return
	}
	a.closeCreateSessionDialog()
	a.inputBuf.Clear()
	a.syncProjectionFromControllerOverview()
	a.selectedSession = update.sid
	a.proj.SelectSession(update.sid)
	a.rebuildSessionRows()
	a.sessionCursor = a.selectedSessionIndex()
	a.resetLogViewport()
	a.loadSelectedSessionHistory(update.sid)
	a.bindSelectedSessionLiveStream()
	a.focus = focusInput
}

func (a *App) moveCreateDialogField(delta int) {
	fields := int(createFieldCreate) + 1
	next := int(a.createDialog.field) + delta
	for next < 0 {
		next += fields
	}
	a.createDialog.field = createSessionField(next % fields)
}

func (a *App) handleCreateDialogLeft() {
	switch a.createDialog.field {
	case createFieldRole:
		a.openCreateDialogDropdown(createFieldRole)
	case createFieldProvider:
		a.openCreateDialogDropdown(createFieldProvider)
	case createFieldCreate:
		a.createDialog.field = createFieldCreate
	case createFieldModel:
		if a.createDialog.model != nil {
			before := a.createDialog.model.Cursor()
			a.createDialog.model.SetCursor(a.createDialog.model.MoveCursorLeft(before))
		}
	}
}

func (a *App) handleCreateDialogRight() {
	switch a.createDialog.field {
	case createFieldRole:
		a.openCreateDialogDropdown(createFieldRole)
	case createFieldProvider:
		a.openCreateDialogDropdown(createFieldProvider)
	case createFieldCreate:
		a.createDialog.field = createFieldCreate
	case createFieldModel:
		if a.createDialog.model != nil {
			before := a.createDialog.model.Cursor()
			a.createDialog.model.SetCursor(a.createDialog.model.MoveCursorRight(before))
		}
	}
}

func (a *App) handleCreateDialogEnter(ctx context.Context) {
	switch a.createDialog.field {
	case createFieldRole, createFieldProvider:
		a.openCreateDialogDropdown(a.createDialog.field)
	case createFieldCreate:
		a.submitCreateSessionDialog(ctx)
	default:
		a.moveCreateDialogField(1)
	}
}

func (a *App) handleCreateDialogDeleteBackward() {
	switch a.createDialog.field {
	case createFieldModel:
		if a.createDialog.model != nil {
			a.createDialog.model.DeleteBackward()
		}
	}
}

func (a *App) handleCreateDialogDeleteForward() {
	switch a.createDialog.field {
	case createFieldModel:
		if a.createDialog.model != nil {
			a.createDialog.model.DeleteForward()
		}
	}
}

func (a *App) handleCreateDialogRune(text string) {
	switch a.createDialog.field {
	case createFieldModel:
		if a.createDialog.model != nil {
			a.createDialog.model.InsertPaste(text)
		}
	}
}

func (a *App) openCreateDialogDropdown(field createSessionField) {
	a.createDialog.dropdownOpen = true
	a.createDialog.dropdownField = field
	switch field {
	case createFieldRole:
		a.createDialog.dropdownIndex = a.createDialog.roleIndex
	case createFieldProvider:
		a.createDialog.dropdownIndex = a.createDialog.providerIndex + 1
	default:
		a.createDialog.dropdownIndex = 0
	}
}

func (a *App) currentCreateDialogDropdownOptions() []string {
	switch a.createDialog.dropdownField {
	case createFieldRole:
		out := make([]string, 0, len(a.createDialog.roles))
		for _, role := range a.createDialog.roles {
			out = append(out, string(role))
		}
		return out
	case createFieldProvider:
		out := []string{"[edit]"}
		for _, provider := range a.createDialog.providers {
			out = append(out, provider.Label)
		}
		return out
	default:
		return nil
	}
}

func (a *App) applyCreateDialogDropdownSelection() {
	switch a.createDialog.dropdownField {
	case createFieldRole:
		if a.createDialog.dropdownIndex >= 0 && a.createDialog.dropdownIndex < len(a.createDialog.roles) {
			a.createDialog.roleIndex = a.createDialog.dropdownIndex
		}
		a.createDialog.dropdownOpen = false
	case createFieldProvider:
		if a.createDialog.dropdownIndex == 0 {
			a.createDialog.dropdownOpen = false
			a.openProviderEditorDialog()
			return
		}
		index := a.createDialog.dropdownIndex - 1
		if index >= 0 && index < len(a.createDialog.providers) {
			a.createDialog.providerIndex = index
			a.syncCreateDialogModelToProvider()
		}
		a.createDialog.dropdownOpen = false
	default:
		a.createDialog.dropdownOpen = false
	}
}

func (a *App) submitCreateSessionDialog(ctx context.Context) {
	if a == nil {
		return
	}
	summary := newSessionSummaryFromInput(a.createDialog.summary)
	role := session.RoleWorker
	if a.createDialog.roleIndex >= 0 && a.createDialog.roleIndex < len(a.createDialog.roles) {
		role = a.createDialog.roles[a.createDialog.roleIndex]
	}
	providerName := ""
	if a.createDialog.providerIndex >= 0 && a.createDialog.providerIndex < len(a.createDialog.providers) {
		providerName = strings.TrimSpace(a.createDialog.providers[a.createDialog.providerIndex].ProviderName)
	}
	model := ""
	if a.createDialog.model != nil {
		model = strings.TrimSpace(a.createDialog.model.SubmitText())
	}
	a.createSession(ctx, summary, role, providerName, model)
}

func (a *App) syncCreateDialogModelToProvider() {
	if a == nil || a.createDialog.model == nil {
		return
	}
	if a.createDialog.providerIndex < 0 || a.createDialog.providerIndex >= len(a.createDialog.providers) {
		return
	}
	model := strings.TrimSpace(a.createDialog.providers[a.createDialog.providerIndex].Model)
	a.createDialog.model.SetPlainText(model)
}

func (a *App) moveProviderEditorField(delta int) {
	fields := int(providerEditorTop) + 1
	next := int(a.providerEdit.field) + delta
	for next < 0 {
		next += fields
	}
	a.providerEdit.field = providerEditorField(next % fields)
}

func (a *App) openProviderEditorDropdown(field providerEditorField) {
	a.providerEdit.dropdownOpen = true
	a.providerEdit.dropdownField = field
	switch field {
	case providerEditorSelect:
		a.providerEdit.dropdownIndex = a.providerEdit.selected + 1
	case providerEditorType:
		a.providerEdit.dropdownIndex = a.providerEdit.typeIndex
	case providerEditorProtocol:
		a.providerEdit.dropdownIndex = a.providerEdit.protocolIndex
	default:
		a.providerEdit.dropdownIndex = 0
	}
}

func (a *App) currentProviderEditorDropdownOptions() []string {
	switch a.providerEdit.dropdownField {
	case providerEditorSelect:
		out := []string{"[new]"}
		for _, provider := range a.providerEdit.providers {
			item := provider.Normalize()
			name := item.Name
			if name == "" {
				name = "(unnamed provider)"
			}
			out = append(out, name)
		}
		return out
	case providerEditorType:
		return append([]string(nil), a.providerEdit.types...)
	case providerEditorProtocol:
		return append([]string(nil), a.providerEdit.protocols...)
	default:
		return nil
	}
}

func (a *App) applyProviderEditorDropdownSelection() {
	switch a.providerEdit.dropdownField {
	case providerEditorSelect:
		a.stashProviderEditorSelection()
		if a.providerEdit.dropdownIndex == 0 {
			a.providerEdit.providers = append(a.providerEdit.providers, noxconfig.ProviderConfig{})
			a.providerEdit.selected = len(a.providerEdit.providers) - 1
		} else {
			index := a.providerEdit.dropdownIndex - 1
			if index >= 0 && index < len(a.providerEdit.providers) {
				a.providerEdit.selected = index
			}
		}
		a.loadProviderEditorSelection()
	case providerEditorType:
		if a.providerEdit.dropdownIndex >= 0 && a.providerEdit.dropdownIndex < len(a.providerEdit.types) {
			a.providerEdit.typeIndex = a.providerEdit.dropdownIndex
			a.providerEdit.errorText = ""
			a.clearProviderEditorValidationState()
		}
	case providerEditorProtocol:
		if a.providerEdit.dropdownIndex >= 0 && a.providerEdit.dropdownIndex < len(a.providerEdit.protocols) {
			a.providerEdit.protocolIndex = a.providerEdit.dropdownIndex
			a.providerEdit.errorText = ""
			a.clearProviderEditorValidationState()
		}
	}
	a.providerEdit.dropdownOpen = false
}

func (a *App) loadProviderEditorSelection() {
	if !a.providerEdit.open || len(a.providerEdit.providers) == 0 {
		return
	}
	if a.providerEdit.selected < 0 {
		a.providerEdit.selected = 0
	}
	if a.providerEdit.selected >= len(a.providerEdit.providers) {
		a.providerEdit.selected = len(a.providerEdit.providers) - 1
	}
	item := a.providerEdit.providers[a.providerEdit.selected].Normalize()
	a.providerEdit.name.SetPlainText(item.Name)
	a.providerEdit.model.SetPlainText(item.Model)
	a.providerEdit.baseURL.SetPlainText(item.BaseURL)
	a.providerEdit.apiKey.SetPlainText(item.APIKey)
	a.providerEdit.typeIndex = 0
	a.providerEdit.protocolIndex = 0
	for i, typ := range a.providerEdit.types {
		if strings.EqualFold(typ, item.Type) {
			a.providerEdit.typeIndex = i
			break
		}
	}
	for i, protocol := range a.providerEdit.protocols {
		if strings.EqualFold(protocol, string(item.Protocol)) {
			a.providerEdit.protocolIndex = i
			break
		}
	}
	a.clearProviderEditorValidationState()
}

func (a *App) stashProviderEditorSelection() {
	if !a.providerEdit.open || len(a.providerEdit.providers) == 0 || a.providerEdit.selected < 0 || a.providerEdit.selected >= len(a.providerEdit.providers) {
		return
	}
	item := noxconfig.ProviderConfig{}
	if a.providerEdit.name != nil {
		item.Name = a.providerEdit.name.SubmitText()
	}
	if a.providerEdit.model != nil {
		item.Model = a.providerEdit.model.SubmitText()
	}
	if a.providerEdit.baseURL != nil {
		item.BaseURL = a.providerEdit.baseURL.SubmitText()
	}
	if a.providerEdit.apiKey != nil {
		item.APIKey = a.providerEdit.apiKey.SubmitText()
	}
	if a.providerEdit.typeIndex >= 0 && a.providerEdit.typeIndex < len(a.providerEdit.types) {
		item.Type = a.providerEdit.types[a.providerEdit.typeIndex]
	}
	if a.providerEdit.protocolIndex >= 0 && a.providerEdit.protocolIndex < len(a.providerEdit.protocols) {
		item.Protocol = noxconfig.ProviderProtocol(a.providerEdit.protocols[a.providerEdit.protocolIndex])
	}
	a.providerEdit.providers[a.providerEdit.selected] = item.Normalize()
}

func (a *App) handleProviderEditorLeft() {
	switch a.providerEdit.field {
	case providerEditorSelect:
		a.openProviderEditorDropdown(providerEditorSelect)
	case providerEditorType:
		a.openProviderEditorDropdown(providerEditorType)
	case providerEditorProtocol:
		a.openProviderEditorDropdown(providerEditorProtocol)
	case providerEditorName:
		before := a.providerEdit.name.Cursor()
		a.providerEdit.name.SetCursor(a.providerEdit.name.MoveCursorLeft(before))
	case providerEditorModel:
		before := a.providerEdit.model.Cursor()
		a.providerEdit.model.SetCursor(a.providerEdit.model.MoveCursorLeft(before))
	case providerEditorBaseURL:
		before := a.providerEdit.baseURL.Cursor()
		a.providerEdit.baseURL.SetCursor(a.providerEdit.baseURL.MoveCursorLeft(before))
	case providerEditorAPIKey:
		before := a.providerEdit.apiKey.Cursor()
		a.providerEdit.apiKey.SetCursor(a.providerEdit.apiKey.MoveCursorLeft(before))
	case providerEditorSave:
		a.providerEdit.field = providerEditorTop
	case providerEditorReset:
		a.providerEdit.field = providerEditorSave
	case providerEditorTop:
		a.providerEdit.field = providerEditorReset
	}
}

func (a *App) handleProviderEditorRight() {
	switch a.providerEdit.field {
	case providerEditorSelect:
		a.openProviderEditorDropdown(providerEditorSelect)
	case providerEditorType:
		a.openProviderEditorDropdown(providerEditorType)
	case providerEditorProtocol:
		a.openProviderEditorDropdown(providerEditorProtocol)
	case providerEditorName:
		before := a.providerEdit.name.Cursor()
		a.providerEdit.name.SetCursor(a.providerEdit.name.MoveCursorRight(before))
	case providerEditorModel:
		before := a.providerEdit.model.Cursor()
		a.providerEdit.model.SetCursor(a.providerEdit.model.MoveCursorRight(before))
	case providerEditorBaseURL:
		before := a.providerEdit.baseURL.Cursor()
		a.providerEdit.baseURL.SetCursor(a.providerEdit.baseURL.MoveCursorRight(before))
	case providerEditorAPIKey:
		before := a.providerEdit.apiKey.Cursor()
		a.providerEdit.apiKey.SetCursor(a.providerEdit.apiKey.MoveCursorRight(before))
	case providerEditorSave:
		a.providerEdit.field = providerEditorReset
	case providerEditorReset:
		a.providerEdit.field = providerEditorTop
	case providerEditorTop:
		a.providerEdit.field = providerEditorSave
	}
}

func (a *App) handleProviderEditorEnter() {
	switch a.providerEdit.field {
	case providerEditorSelect, providerEditorType, providerEditorProtocol:
		a.openProviderEditorDropdown(a.providerEdit.field)
	case providerEditorSave:
		a.saveProviderEditorDialog()
	case providerEditorReset:
		a.resetProviderEditorDialog()
	case providerEditorTop:
		a.topProviderEditorDialog()
	default:
		a.moveProviderEditorField(1)
	}
}

func (a *App) handleProviderEditorDeleteBackward() {
	switch a.providerEdit.field {
	case providerEditorName:
		a.providerEdit.name.DeleteBackward()
	case providerEditorModel:
		a.providerEdit.model.DeleteBackward()
	case providerEditorBaseURL:
		a.providerEdit.baseURL.DeleteBackward()
	case providerEditorAPIKey:
		a.providerEdit.apiKey.DeleteBackward()
	}
	a.providerEdit.errorText = ""
	a.clearProviderEditorValidationState()
}

func (a *App) handleProviderEditorDeleteForward() {
	switch a.providerEdit.field {
	case providerEditorName:
		a.providerEdit.name.DeleteForward()
	case providerEditorModel:
		a.providerEdit.model.DeleteForward()
	case providerEditorBaseURL:
		a.providerEdit.baseURL.DeleteForward()
	case providerEditorAPIKey:
		a.providerEdit.apiKey.DeleteForward()
	}
	a.providerEdit.errorText = ""
	a.clearProviderEditorValidationState()
}

func (a *App) handleProviderEditorRune(text string) {
	switch a.providerEdit.field {
	case providerEditorName:
		a.providerEdit.name.InsertPaste(text)
	case providerEditorModel:
		a.providerEdit.model.InsertPaste(text)
	case providerEditorBaseURL:
		a.providerEdit.baseURL.InsertPaste(text)
	case providerEditorAPIKey:
		a.providerEdit.apiKey.InsertPaste(text)
	}
	a.providerEdit.errorText = ""
	a.clearProviderEditorValidationState()
}

func (a *App) saveProviderEditorDialog() {
	if err := a.persistProviderEditorDialog(); err != nil {
		if vErr, ok := err.(*providerEditorValidationError); ok {
			a.applyProviderEditorValidationError(vErr)
		} else {
			a.providerEdit.errorText = err.Error()
			a.clearProviderEditorValidationState()
		}
		return
	}
	a.closeProviderEditorDialog()
}

func (a *App) persistProviderEditorDialog() error {
	a.stashProviderEditorSelection()
	a.providerEdit.errorText = ""
	a.clearProviderEditorValidationState()
	items := make([]noxconfig.ProviderConfig, 0, len(a.providerEdit.providers))
	for index, item := range a.providerEdit.providers {
		item = item.Normalize()
		if item == (noxconfig.ProviderConfig{}) {
			continue
		}
		if err := validateProviderEditorConfig(index, item); err != nil {
			return err
		}
		items = append(items, item)
	}
	if err := noxconfig.SaveUserProviders(items); err != nil {
		return err
	}
	if a.ctrl != nil {
		_ = a.ctrl.SyncProviders()
	}
	selectedProviderName := ""
	if a.createDialog.providerIndex >= 0 && a.createDialog.providerIndex < len(a.createDialog.providers) {
		selectedProviderName = a.createDialog.providers[a.createDialog.providerIndex].ProviderName
	}
	a.createDialog.providers = a.availableProviderChoices()
	a.createDialog.providerIndex = 0
	for i, provider := range a.createDialog.providers {
		if strings.EqualFold(strings.TrimSpace(provider.ProviderName), strings.TrimSpace(selectedProviderName)) {
			a.createDialog.providerIndex = i
			break
		}
	}
	a.syncCreateDialogModelToProvider()
	a.providerEdit.baseProviders = append([]noxconfig.ProviderConfig(nil), items...)
	a.providerEdit.providers = append([]noxconfig.ProviderConfig(nil), items...)
	if len(a.providerEdit.providers) == 0 {
		a.providerEdit.providers = []noxconfig.ProviderConfig{{}}
		a.providerEdit.baseProviders = []noxconfig.ProviderConfig{{}}
		a.providerEdit.selected = 0
	} else if a.providerEdit.selected >= len(a.providerEdit.providers) {
		a.providerEdit.selected = len(a.providerEdit.providers) - 1
	}
	a.providerEdit.errorText = ""
	a.loadProviderEditorSelection()
	return nil
}

func (a *App) resetProviderEditorDialog() {
	if !a.providerEdit.open {
		return
	}
	if a.providerEdit.selected >= 0 && a.providerEdit.selected < len(a.providerEdit.baseProviders) {
		a.providerEdit.providers[a.providerEdit.selected] = a.providerEdit.baseProviders[a.providerEdit.selected]
	} else if a.providerEdit.selected >= 0 && a.providerEdit.selected < len(a.providerEdit.providers) {
		a.providerEdit.providers[a.providerEdit.selected] = noxconfig.ProviderConfig{}
	}
	a.providerEdit.errorText = ""
	a.loadProviderEditorSelection()
}

func (a *App) topProviderEditorDialog() {
	if !a.providerEdit.open || a.providerEdit.selected < 0 || a.providerEdit.selected >= len(a.providerEdit.providers) {
		return
	}
	a.stashProviderEditorSelection()
	if a.providerEdit.selected > 0 {
		item := a.providerEdit.providers[a.providerEdit.selected]
		a.providerEdit.providers = append([]noxconfig.ProviderConfig{item}, append(a.providerEdit.providers[:a.providerEdit.selected], a.providerEdit.providers[a.providerEdit.selected+1:]...)...)
		a.providerEdit.selected = 0
	}
	if err := a.persistProviderEditorDialog(); err != nil {
		if vErr, ok := err.(*providerEditorValidationError); ok {
			a.applyProviderEditorValidationError(vErr)
		} else {
			a.providerEdit.errorText = err.Error()
			a.clearProviderEditorValidationState()
		}
		return
	}
}

func validateProviderEditorConfig(index int, item noxconfig.ProviderConfig) error {
	item = item.Normalize()
	if item == (noxconfig.ProviderConfig{}) {
		return nil
	}
	missing := missingProviderEditorFields(item)
	if len(missing) == 0 {
		if _, err := item.Protocol.ReplyProtocol(); err == nil {
			return nil
		}
		missing = []providerEditorField{providerEditorProtocol}
	}
	name := item.Name
	if strings.TrimSpace(name) == "" {
		name = "(unnamed provider)"
	}
	labels := make([]string, 0, len(missing))
	for _, field := range missing {
		labels = append(labels, providerEditorFieldLabel(field))
	}
	return &providerEditorValidationError{
		index:   index,
		name:    name,
		fields:  missing,
		message: fmt.Sprintf("provider #%d %q missing required fields: %s", index+1, name, strings.Join(labels, ", ")),
	}
}

func missingProviderEditorFields(item noxconfig.ProviderConfig) []providerEditorField {
	item = item.Normalize()
	if item == (noxconfig.ProviderConfig{}) {
		return nil
	}
	fields := make([]providerEditorField, 0, 5)
	if item.Name == "" {
		fields = append(fields, providerEditorName)
	}
	if item.Type == "" {
		fields = append(fields, providerEditorType)
		return fields
	}
	typ := strings.ToLower(item.Type)
	if item.Model == "" && typ != "human" {
		fields = append(fields, providerEditorModel)
	}
	switch typ {
	case "mock", "human":
	default:
		if item.BaseURL == "" {
			fields = append(fields, providerEditorBaseURL)
		}
		if item.APIKey == "" {
			fields = append(fields, providerEditorAPIKey)
		}
	}
	return fields
}

func (a *App) handleInputPaste(text string) {
	a.inputBuf.InsertPaste(text)
	a.refreshSlashCompletion()
}

func (a *App) handlePasteEvent(ev *tcell.EventPaste) {
	if ev == nil {
		return
	}
	if ev.Start() {
		a.startPasteCapture()
		return
	}
	a.finishPasteCapture()
}

func (a *App) startPasteCapture() {
	a.pasteActive = true
	a.pasteTarget = a.currentPasteTarget()
	a.pasteBuf = strings.Builder{}
}

func (a *App) finishPasteCapture() {
	if !a.pasteActive {
		return
	}
	text := a.pasteBuf.String()
	target := a.pasteTarget
	a.pasteActive = false
	a.pasteTarget = pasteTargetNone
	a.pasteBuf = strings.Builder{}
	if text == "" {
		return
	}
	a.applyPasteText(target, text)
}

func (a *App) handlePasteKey(ev *tcell.EventKey) {
	if ev == nil {
		return
	}
	if text, ok := pasteTextForKey(ev); ok {
		a.pasteBuf.WriteString(text)
	}
}

func (a *App) currentPasteTarget() pasteTarget {
	if a == nil {
		return pasteTargetNone
	}
	if a.providerEdit.open {
		switch a.providerEdit.field {
		case providerEditorName:
			return pasteTargetProviderName
		case providerEditorModel:
			return pasteTargetProviderModel
		case providerEditorBaseURL:
			return pasteTargetProviderBaseURL
		case providerEditorAPIKey:
			return pasteTargetProviderAPIKey
		default:
			return pasteTargetNone
		}
	}
	if a.createDialog.open {
		if a.createDialog.field == createFieldModel {
			return pasteTargetCreateModel
		}
		return pasteTargetNone
	}
	if a.previewOpen {
		return pasteTargetNone
	}
	if a.focus == focusInput {
		return pasteTargetInput
	}
	return pasteTargetNone
}

func (a *App) applyPasteText(target pasteTarget, text string) {
	switch target {
	case pasteTargetInput:
		a.handleInputPaste(text)
	case pasteTargetCreateModel:
		if a.createDialog.model != nil {
			a.createDialog.model.InsertPaste(text)
		}
	case pasteTargetProviderName:
		if a.providerEdit.name != nil {
			a.providerEdit.name.InsertPaste(text)
		}
		a.providerEdit.errorText = ""
		a.clearProviderEditorValidationState()
	case pasteTargetProviderModel:
		if a.providerEdit.model != nil {
			a.providerEdit.model.InsertPaste(text)
		}
		a.providerEdit.errorText = ""
		a.clearProviderEditorValidationState()
	case pasteTargetProviderBaseURL:
		if a.providerEdit.baseURL != nil {
			a.providerEdit.baseURL.InsertPaste(text)
		}
		a.providerEdit.errorText = ""
		a.clearProviderEditorValidationState()
	case pasteTargetProviderAPIKey:
		if a.providerEdit.apiKey != nil {
			a.providerEdit.apiKey.InsertPaste(text)
		}
		a.providerEdit.errorText = ""
		a.clearProviderEditorValidationState()
	}
}

func (a *App) handleInputInsertNewline() {
	a.inputBuf.InsertText("\n")
	a.refreshSlashCompletion()
}

func (a *App) handleInputDeleteBackward() bool {
	changed := a.inputBuf.DeleteBackward()
	a.refreshSlashCompletion()
	return changed
}

func (a *App) handleInputDeleteForward() bool {
	changed := a.inputBuf.DeleteForward()
	a.refreshSlashCompletion()
	return changed
}

func (a *App) handleInputMoveLeft() bool {
	before := a.inputBuf.Cursor()
	a.inputBuf.SetCursor(a.inputBuf.MoveCursorLeft(before))
	a.refreshSlashCompletion()
	return a.inputBuf.Cursor() != before
}

func (a *App) handleInputMoveRight() bool {
	before := a.inputBuf.Cursor()
	a.inputBuf.SetCursor(a.inputBuf.MoveCursorRight(before))
	a.refreshSlashCompletion()
	return a.inputBuf.Cursor() != before
}

func (a *App) handleInputMoveUpLine() bool {
	if a == nil || a.inputBuf == nil {
		return false
	}
	next, ok := wrappedCursorMoveVertical(a.inputBuf.VisibleText(), a.inputBuf.Cursor(), a.inputContentWidth(), -1)
	if !ok || next == a.inputBuf.Cursor() {
		return false
	}
	next = a.inputBuf.NormalizeCursorNearest(next, false)
	a.inputBuf.SetCursor(next)
	a.refreshSlashCompletion()
	return true
}

func (a *App) handleInputMoveDownLine() bool {
	if a == nil || a.inputBuf == nil {
		return false
	}
	next, ok := wrappedCursorMoveVertical(a.inputBuf.VisibleText(), a.inputBuf.Cursor(), a.inputContentWidth(), 1)
	if !ok || next == a.inputBuf.Cursor() {
		return false
	}
	next = a.inputBuf.NormalizeCursorNearest(next, true)
	a.inputBuf.SetCursor(next)
	a.refreshSlashCompletion()
	return true
}

func (a *App) SetRuntimeLogLevel(min LogLevel) {
	a.minRuntimeLevel = min
}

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
	if w.level < w.a.minRuntimeLevel {
		return len(p), nil
	}
	msg := strings.TrimRight(string(p), "\r\n")
	if strings.TrimSpace(msg) == "" {
		return len(p), nil
	}
	w.a.runtimeLog.Append(CmdLogEntry{Kind: CmdLogRuntime, Level: w.level, Text: msg})
	if w.a.runtimeLog.QueueInterrupt() {
		w.a.interrupt()
	}
	return len(p), nil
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
	return entry.SID == 0 || entry.SID == selected
}

func styleForFocus(focused bool) tcell.Style {
	style := tcell.StyleDefault.Foreground(tcell.ColorWhite)
	if focused {
		style = style.Foreground(tcell.ColorYellow)
	}
	return style
}

func drawBox(screen tcell.Screen, x, y, width, height int, title string, focused bool) {
	if screen == nil || width < 2 || height < 2 {
		return
	}
	style := styleForFocus(focused)
	for col := 0; col < width; col++ {
		screen.SetContent(x+col, y, '─', nil, style)
		screen.SetContent(x+col, y+height-1, '─', nil, style)
	}
	for row := 0; row < height; row++ {
		screen.SetContent(x, y+row, '│', nil, style)
		screen.SetContent(x+width-1, y+row, '│', nil, style)
	}
	screen.SetContent(x, y, '┌', nil, style)
	screen.SetContent(x+width-1, y, '┐', nil, style)
	screen.SetContent(x, y+height-1, '└', nil, style)
	screen.SetContent(x+width-1, y+height-1, '┘', nil, style)
	if title != "" && width > 4 {
		drawText(screen, x+2, y, width-4, title, style)
	}
}

func drawText(screen tcell.Screen, x, y, width int, text string, style tcell.Style) {
	if screen == nil || width <= 0 {
		return
	}
	for i := 0; i < width; i++ {
		screen.SetContent(x+i, y, ' ', nil, style)
	}
	col := 0
	forEachDisplayCluster(truncateDisplayText(text, width), func(cluster displayCluster) bool {
		if col >= width {
			return false
		}
		drawnWidth := cluster.width
		if drawnWidth <= 0 {
			drawnWidth = 1
		}
		screen.SetContent(x+col, y, []rune(cluster.text)[0], nil, style)
		col += drawnWidth
		return col < width
	})
}

func wrappedCursorPosition(text string, cursor, width int) (int, int, bool) {
	positions, ok := wrappedCursorOffsets(text, width)
	if !ok || len(positions) == 0 {
		return 0, 0, false
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(positions) {
		cursor = len(positions) - 1
	}
	return positions[cursor].col, positions[cursor].row, true
}

type wrappedCursorOffset struct {
	col int
	row int
}

func wrappedCursorOffsets(text string, width int) ([]wrappedCursorOffset, bool) {
	if width <= 0 {
		return nil, false
	}
	runes := []rune(text)
	positions := make([]wrappedCursorOffset, len(runes)+1)
	col := 0
	row := 0
	positions[0] = wrappedCursorOffset{col: 0, row: 0}
	idx := 0
	forEachDisplayCluster(text, func(cluster displayCluster) bool {
		if cluster.text == "\n" {
			row++
			col = 0
			idx += cluster.runes
			for j := idx - cluster.runes + 1; j <= idx; j++ {
				positions[j] = wrappedCursorOffset{col: col, row: row}
			}
			return true
		}
		if cluster.width > 0 && col+cluster.width > width && col > 0 {
			row++
			col = 0
		}
		nextCol := col + cluster.width
		nextRow := row
		if nextCol >= width {
			nextRow++
			nextCol = 0
		}
		idx += cluster.runes
		for j := idx - cluster.runes + 1; j <= idx; j++ {
			positions[j] = wrappedCursorOffset{col: nextCol, row: nextRow}
		}
		col = nextCol
		row = nextRow
		return true
	})
	return positions, true
}

func wrappedCursorMoveVertical(text string, cursor, width, delta int) (int, bool) {
	positions, ok := wrappedCursorOffsets(text, width)
	if !ok || len(positions) == 0 || delta == 0 {
		return cursor, false
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(positions) {
		cursor = len(positions) - 1
	}
	current := positions[cursor]
	targetRow := current.row + delta
	if targetRow < 0 {
		return cursor, false
	}
	best := -1
	bestCol := -1
	for i, pos := range positions {
		if pos.row != targetRow {
			continue
		}
		if pos.col <= current.col && pos.col > bestCol {
			best = i
			bestCol = pos.col
		}
	}
	if best >= 0 {
		return best, true
	}
	for i, pos := range positions {
		if pos.row == targetRow {
			return i, true
		}
	}
	return cursor, false
}

func wrapPlainText(text string, width int) []string {
	return wrapDisplayText(text, width)
}

func (a *App) shouldShowInputCursor() bool {
	if a == nil {
		return false
	}
	if a.previewOpen || a.createDialog.open || a.providerEdit.open {
		return false
	}
	return a.focus == focusInput
}

func (a *App) inputContentWidth() int {
	layout := a.currentLayout()
	width := layout.rightW - 2
	if width < 1 {
		width = 1
	}
	return width
}

func isInputNewlineKey(ev *tcell.EventKey) bool {
	if ev == nil {
		return false
	}
	if ev.Key() == tcell.KeyCtrlJ {
		return true
	}
	if ev.Key() == tcell.KeyEnter && ev.Modifiers()&tcell.ModCtrl != 0 {
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) == (tcell.ModAlt|tcell.ModCtrl) {
		switch ev.Str() {
		case "\n", "\r", "j", "J", "m", "M", "]":
			return true
		}
	}
	return false
}

func pasteTextForKey(ev *tcell.EventKey) (string, bool) {
	if ev == nil {
		return "", false
	}
	switch ev.Key() {
	case tcell.KeyRune:
		if ev.Str() == "" {
			return "", false
		}
		return ev.Str(), true
	case tcell.KeyEnter, tcell.KeyCtrlJ, tcell.KeyCtrlM:
		return "\n", true
	case tcell.KeyTab:
		return "\t", true
	}
	if ev.Str() != "" {
		return ev.Str(), true
	}
	return "", false
}

func helpLines() []string {
	return []string{
		"select + session and press Enter to create a new top-level session",
		"/help",
		"/exit",
		"/exit force",
		"/continue",
		"/check",
		"/stop <reason>",
		"/interrupt <reason>",
		"/compress [target_tokens]",
		"/delete [recursive]",
		"/approve [reason]",
		"/reject [reason]",
		"/to <sid> run <cmd>",
	}
}

func newSessionSummaryFromInput(raw string) string {
	summary := strings.TrimSpace(raw)
	if summary != "" {
		return summary
	}
	return "new session"
}

func computeAppLayout(w, h int) appLayout {
	layout := appLayout{
		contentY: 1,
		contentH: h - 1,
	}
	if layout.contentH < 3 {
		layout.contentH = 3
	}
	layout.leftW = w / 4
	if layout.leftW < 24 {
		layout.leftW = 24
	}
	if layout.leftW > 40 {
		layout.leftW = 40
	}
	if w-layout.leftW-1 < 20 {
		layout.leftW = w - 21
	}
	if layout.leftW < 12 {
		layout.leftW = 12
	}
	layout.rightX = layout.leftW + 1
	layout.rightW = w - layout.rightX
	if layout.rightW < 10 {
		layout.rightW = 10
	}
	return layout
}

func (a *App) currentLayout() appLayout {
	a.screenMu.RLock()
	screen := a.screen
	a.screenMu.RUnlock()
	w, h := 120, 32
	if screen == nil {
		return a.layoutForSize(w, h)
	}
	w, h = screen.Size()
	if w <= 0 {
		w = 120
	}
	if h <= 0 {
		h = 32
	}
	return a.layoutForSize(w, h)
}

func (a *App) layoutForSize(w, h int) appLayout {
	layout := computeAppLayout(w, h)
	layout.showSessions = a == nil || a.focus == focusSessions
	if !layout.showSessions {
		layout.leftW = 0
		layout.rightX = 0
		layout.rightW = w
		if layout.rightW < 10 {
			layout.rightW = 10
		}
	}

	const (
		minInputBoxH    = 3
		minLogBoxH      = 3
		minApprovalBoxH = 5
	)

	inputWidth := layout.rightW - 2
	if inputWidth < 1 {
		inputWidth = 1
	}
	inputLines := a.inputRenderLineCount(inputWidth)
	inputBoxH := inputLines + 2
	if inputBoxH < minInputBoxH {
		inputBoxH = minInputBoxH
	}

	approvalLines := a.renderApprovalLines(inputWidth)
	maxInputBoxH := layout.contentH - minLogBoxH - 1
	if len(approvalLines) > 0 {
		maxInputBoxH = layout.contentH - minLogBoxH - minApprovalBoxH - 2
	}
	if maxInputBoxH < minInputBoxH {
		maxInputBoxH = minInputBoxH
	}
	if inputBoxH > maxInputBoxH {
		inputBoxH = maxInputBoxH
	}

	layout.inputBoxH = inputBoxH
	layout.approvalBoxH = 0
	if len(approvalLines) > 0 {
		desiredApprovalBoxH := len(approvalLines) + 3
		if desiredApprovalBoxH < minApprovalBoxH {
			desiredApprovalBoxH = minApprovalBoxH
		}
		maxApprovalBoxH := layout.contentH - layout.inputBoxH - minLogBoxH - 2
		if maxApprovalBoxH < 0 {
			maxApprovalBoxH = 0
		}
		if desiredApprovalBoxH > maxApprovalBoxH {
			desiredApprovalBoxH = maxApprovalBoxH
		}
		layout.approvalBoxH = desiredApprovalBoxH
		layout.logBoxH = layout.contentH - layout.inputBoxH - layout.approvalBoxH - 2
	} else {
		layout.logBoxH = layout.contentH - layout.inputBoxH - 1
	}
	if layout.logBoxH < minLogBoxH {
		layout.logBoxH = minLogBoxH
		if layout.approvalBoxH > 0 {
			layout.approvalBoxH = layout.contentH - layout.logBoxH - layout.inputBoxH - 2
			if layout.approvalBoxH < minApprovalBoxH {
				layout.approvalBoxH = 0
				layout.logBoxH = layout.contentH - layout.inputBoxH - 1
			}
		}
		if layout.logBoxH < minLogBoxH {
			layout.logBoxH = minLogBoxH
			layout.inputBoxH = layout.contentH - layout.logBoxH - 1
			if layout.inputBoxH < minInputBoxH {
				layout.inputBoxH = minInputBoxH
			}
		}
	}
	layout.logBoxY = layout.contentY
	if layout.approvalBoxH > 0 {
		layout.approvalBoxY = layout.logBoxY + layout.logBoxH + 1
		layout.inputBoxY = layout.approvalBoxY + layout.approvalBoxH + 1
	} else {
		layout.approvalBoxY = 0
		layout.inputBoxY = layout.logBoxY + layout.logBoxH + 1
	}
	return layout
}

func (a *App) inputRenderLineCount(width int) int {
	if width < 1 {
		width = 1
	}
	text := "Type a message or /help"
	if a != nil && a.inputBuf != nil {
		if visible := a.inputBuf.VisibleText(); visible != "" {
			text = visible
		}
	}
	lines := wrapPlainText(text, width)
	if len(lines) == 0 {
		return 1
	}
	return len(lines)
}

func (a *App) currentLogLinesAndHeight() ([]string, int) {
	layout := a.currentLayout()
	height := layout.logBoxH - 2
	if height < 1 {
		height = 1
	}
	return a.renderLogLines(a.logWidthFromLayout(layout)), height
}

func (a *App) currentLogWidth() int {
	return a.logWidthFromLayout(a.currentLayout())
}

func (a *App) logWidthFromLayout(layout appLayout) int {
	width := layout.rightW - 2
	if width < 1 {
		width = 1
	}
	return width
}

func (a *App) drawPreview(screen tcell.Screen, w, h int) {
	if screen == nil || !a.previewOpen || len(a.previewTabs) == 0 || w < 10 || h < 8 {
		return
	}
	pw := w * 4 / 5
	ph := h * 4 / 5
	if pw < 40 {
		pw = w - 4
	}
	if ph < 10 {
		ph = h - 2
	}
	if pw > w-2 {
		pw = w - 2
	}
	if ph > h-2 {
		ph = h - 2
	}
	px := (w - pw) / 2
	py := (h - ph) / 2

	boxStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	for row := 0; row < ph; row++ {
		drawText(screen, px, py+row, pw, "", boxStyle)
	}
	drawBox(screen, px, py, pw, ph, a.previewTitle, true)

	tabsY := py + 1
	bodyY := py + 2
	bodyH := ph - 4
	if bodyH < 1 {
		bodyH = 1
	}
	x := px + 1
	for idx, tab := range a.previewTabs {
		label := " " + tab.name + " "
		labelWidth := displayWidth(label)
		style := tcell.StyleDefault.Foreground(tcell.ColorGray)
		if idx == a.previewTabIndex {
			style = tcell.StyleDefault.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite)
		}
		drawText(screen, x, tabsY, labelWidth, label, style)
		x += labelWidth + 1
		if x >= px+pw-2 {
			break
		}
	}

	current := a.previewTabs[a.previewTabIndex]
	bodyWidth := pw - 2
	lines := previewRenderLines(current, bodyWidth)
	maxStart := len(lines) - bodyH
	if maxStart < 0 {
		maxStart = 0
	}
	if a.previewScroll > maxStart {
		a.previewScroll = maxStart
	}
	if a.previewScroll < 0 {
		a.previewScroll = 0
	}
	end := a.previewScroll + bodyH
	if end > len(lines) {
		end = len(lines)
	}
	row := 0
	for _, line := range lines[a.previewScroll:end] {
		drawText(screen, px+1, bodyY+row, bodyWidth, sanitizePreviewText(line), boxStyle)
		row++
	}
	status := previewStatusLine(current.name, a.previewScroll, bodyH, len(lines))
	drawText(screen, px+1, py+ph-2, bodyWidth, sanitizePreviewText(status), tcell.StyleDefault.Foreground(tcell.ColorGray))
}

func (a *App) clampLogViewport(totalLines, height int) {
	if totalLines <= 0 {
		a.logCursor = 0
		a.logViewStart = 0
		return
	}
	if height < 1 {
		height = 1
	}
	if a.logCursor < 0 {
		a.logCursor = 0
	}
	if a.logCursor >= totalLines {
		a.logCursor = totalLines - 1
	}
	maxStart := totalLines - height
	if maxStart < 0 {
		maxStart = 0
	}
	if a.focus != focusLog {
		a.logViewStart = maxStart
		return
	}
	if a.logViewStart < 0 {
		a.logViewStart = 0
	}
	if a.logViewStart > maxStart {
		a.logViewStart = maxStart
	}
	if a.logCursor < a.logViewStart {
		a.logViewStart = a.logCursor
	}
	if a.logCursor >= a.logViewStart+height {
		a.logViewStart = a.logCursor - height + 1
	}
}

func (a *App) moveLogCursorToEnd() {
	a.cmdlogMu.Lock()
	defer a.cmdlogMu.Unlock()
	a.moveLogCursorToEndLocked()
}

func (a *App) moveLogCursorToEndLocked() {
	layout := a.currentLayout()
	height := layout.logBoxH - 2
	if height < 1 {
		height = 1
	}
	totalLines := len(a.renderLogViewLocked(a.logWidthFromLayout(layout)))
	if totalLines == 0 {
		a.logCursor = 0
		a.logViewStart = 0
		return
	}
	a.logCursor = totalLines - 1
	a.logViewStart = totalLines - height
	if a.logViewStart < 0 {
		a.logViewStart = 0
	}
}

func (a *App) focusLogTail() {
	a.focus = focusLog
	a.moveLogCursorToEnd()
}

func (a *App) resetLogViewport() {
	a.moveLogCursorToEnd()
	if a.focus != focusLog {
		lines, height := a.currentLogLinesAndHeight()
		a.clampLogViewport(len(lines), height)
	}
}

func (a *App) isLogAtTail() bool {
	lines, _ := a.currentLogLinesAndHeight()
	return a.isLogAtTailForTotal(len(lines))
}

func (a *App) isLogAtTailForTotal(totalLines int) bool {
	if totalLines == 0 {
		return true
	}
	return a.logCursor >= totalLines-1
}

func (a *App) currentLogEntry() (CmdLogEntry, bool) {
	view, _ := a.currentLogViewAndHeight()
	if len(view) == 0 {
		return CmdLogEntry{}, false
	}
	if a.logCursor < 0 {
		a.logCursor = 0
	}
	if a.logCursor >= len(view) {
		a.logCursor = len(view) - 1
	}
	entryIndex := view[a.logCursor].EntryIndex
	entries := a.logEntriesForSelection()
	if entryIndex < 0 || entryIndex >= len(entries) {
		return CmdLogEntry{}, false
	}
	return entries[entryIndex], true
}

func (a *App) openPreviewForCurrentLogLine() {
	entry, ok := a.currentLogEntry()
	if !ok {
		return
	}
	tabs := buildCmdLogPreviewTabs(entry)
	if len(tabs) == 0 {
		return
	}
	a.previewOpen = true
	a.previewTitle = previewTitleForEntry(entry)
	a.previewTabs = tabs
	a.previewTabIndex = 0
	a.resetPreviewScrollForCurrentTab()
}

func (a *App) closePreview() {
	a.previewOpen = false
	a.previewTitle = ""
	a.previewTabs = nil
	a.previewTabIndex = 0
	a.previewScroll = 0
}

func (a *App) resetPreviewScrollForCurrentTab() {
	if a == nil || len(a.previewTabs) == 0 {
		a.previewScroll = 0
		return
	}
	if a.previewTabIndex < 0 {
		a.previewTabIndex = 0
	}
	if a.previewTabIndex >= len(a.previewTabs) {
		a.previewTabIndex = len(a.previewTabs) - 1
	}
	tab := a.previewTabs[a.previewTabIndex]
	a.previewScroll = a.defaultPreviewScroll(tab)
}

func (a *App) copyPreviewCurrentTab() {
	if a == nil || !a.previewOpen || len(a.previewTabs) == 0 {
		return
	}
	if a.previewTabIndex < 0 {
		a.previewTabIndex = 0
	}
	if a.previewTabIndex >= len(a.previewTabs) {
		a.previewTabIndex = len(a.previewTabs) - 1
	}
	tab := a.previewTabs[a.previewTabIndex]
	if err := clipboardWriteText(tab.copy); err != nil {
		a.appendCmdLog(CmdLogEntry{
			Kind:   CmdLogError,
			SID:    a.selectedSession,
			Text:   "clipboard copy failed",
			Detail: err.Error(),
		})
		return
	}
	a.appendCmdLog(CmdLogEntry{
		Kind:  CmdLogRuntime,
		Level: LogInfo,
		SID:   a.selectedSession,
		Text:  fmt.Sprintf("copied %s to clipboard", strings.ToLower(strings.TrimSpace(tab.name))),
	})
}

func (a *App) currentLogViewAndHeight() ([]logRenderLine, int) {
	layout := a.currentLayout()
	width := layout.rightW - 2
	if width < 1 {
		width = 1
	}
	height := layout.logBoxH - 2
	if height < 1 {
		height = 1
	}
	return a.renderLogView(width), height
}

func previewTitleForEntry(entry CmdLogEntry) string {
	title := strings.TrimSpace(string(entry.Kind))
	if entry.SID != 0 {
		title = fmt.Sprintf("%s s=%d", title, entry.SID)
	}
	if title == "" {
		title = "log detail"
	}
	return title
}

func (a *App) defaultPreviewScroll(tab cmdLogPreviewTab) int {
	layout := a.currentLayout()
	bodyHeight := layout.logBoxH*4/5 - 4
	if bodyHeight < 1 {
		bodyHeight = 1
	}
	lines := previewRenderLines(tab, max(layout.rightW*4/5-2, 1))
	if len(lines) <= bodyHeight {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(tab.name)) {
	case "prompt", "reply":
		return len(lines) - bodyHeight
	default:
		return 0
	}
}

func previewStatusLine(tabName string, start, pageSize, total int) string {
	if pageSize < 1 {
		pageSize = 1
	}
	if total < 0 {
		total = 0
	}
	if start < 0 {
		start = 0
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	if total == 0 {
		return "[Esc] close  [c] copy  empty"
	}
	position := fmt.Sprintf("lines %d-%d/%d", start+1, end, total)
	if end == total && total > pageSize {
		position += "  tail"
	}
	return fmt.Sprintf("[Left/Right] tabs  [Up/Down] scroll  [c] copy  [Esc] close  %s:%s", strings.ToLower(strings.TrimSpace(tabName)), position)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func previewRenderText(tab cmdLogPreviewTab) string {
	text := tab.copy
	if text == "" {
		text = plainTUIViewText(tab.display)
	}
	return text
}

func previewRenderLines(tab cmdLogPreviewTab, width int) []string {
	return wrapPlainText(previewRenderText(tab), width)
}

func (a *App) defaultProviderSelection() (string, string) {
	if src, ok := a.ctrl.(defaultProviderSource); ok && src != nil {
		return strings.TrimSpace(src.DefaultLLMProvider()), strings.TrimSpace(src.DefaultLLMModel())
	}
	def := noxconfig.DefaultGlobal()
	return strings.TrimSpace(def.LLM.Provider), strings.TrimSpace(def.LLM.Model)
}

func (a *App) availableProviderChoices() []providerChoice {
	if a != nil && a.ctrl != nil {
		_ = a.ctrl.SyncProviders()
	}
	_, defaultModel := a.defaultProviderSelection()
	choices := make([]providerChoice, 0, 8)
	if providers, err := noxconfig.LoadUserProviders(); err == nil {
		for _, provider := range providers {
			item := provider.Normalize()
			label := item.Name
			if strings.TrimSpace(item.Type) != "" {
				label = fmt.Sprintf("%s (%s)", item.Name, item.Type)
			}
			model := item.Model
			if model == "" {
				model = defaultModel
			}
			choices = append(choices, providerChoice{
				Label:        strings.TrimSpace(label),
				ProviderName: strings.TrimSpace(item.Name),
				Model:        strings.TrimSpace(model),
			})
		}
	}
	return choices
}

func (a *App) drawCreateSessionDialog(screen tcell.Screen, w, h int) {
	if screen == nil || !a.createDialog.open || w < 40 || h < 12 {
		return
	}
	pw := 72
	if pw > w-4 {
		pw = w - 4
	}
	ph := 12
	if ph > h-4 {
		ph = h - 4
	}
	px := (w - pw) / 2
	py := (h - ph) / 2
	dialogStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	for i := 0; i < ph; i++ {
		drawText(screen, px, py+i, pw, "", dialogStyle)
	}
	drawBox(screen, px, py, pw, ph, "Create Session", true)

	contentX := px + 2
	contentW := pw - 4
	row := py + 2

	a.drawCreateSessionDialogField(screen, contentX, row, contentW, "Role", a.createDialogRoleText(), a.createDialog.field == createFieldRole)
	row += 2
	a.drawCreateSessionDialogField(screen, contentX, row, contentW, "Provider", a.createDialogProviderText(), a.createDialog.field == createFieldProvider)
	row += 2
	a.drawCreateSessionDialogField(screen, contentX, row, contentW, "Model", a.createDialogModelText(), a.createDialog.field == createFieldModel)
	row = py + ph - 3

	createStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	if a.createDialog.field == createFieldCreate {
		createStyle = createStyle.Background(tcell.ColorDarkCyan)
	}
	drawText(screen, contentX, row, 12, "[ Create ]", createStyle)
	drawText(screen, contentX, py+ph-2, contentW, "Up/Down or Tab move  Enter open/select  Esc cancel", tcell.StyleDefault.Foreground(tcell.ColorGray))
	if a.createDialog.dropdownOpen {
		a.drawCreateDialogDropdown(screen, px, py, pw)
	}
}

func (a *App) drawCreateSessionDialogField(screen tcell.Screen, x, y, width int, label, value string, focused bool) {
	style := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	if focused {
		style = style.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite)
	}
	drawText(screen, x, y, 12, label+":", tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorGray))
	drawText(screen, x+12, y, max(width-12, 1), sanitizePreviewText(value), style)
}

func (a *App) drawProviderEditorDialogField(screen tcell.Screen, x, y, width int, field providerEditorField, label, value string, focused bool) {
	style := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	if focused {
		style = style.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite)
	}
	labelStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorGray)
	labelText := label
	if a != nil && a.providerEdit.invalidFields != nil && a.providerEdit.invalidFields[field] {
		labelStyle = labelStyle.Foreground(tcell.ColorRed)
		labelText += "(*)"
	}
	drawText(screen, x, y, 12, labelText+":", labelStyle)
	drawText(screen, x+12, y, max(width-12, 1), sanitizePreviewText(value), style)
}

func (a *App) createDialogRoleText() string {
	if a.createDialog.roleIndex < 0 || a.createDialog.roleIndex >= len(a.createDialog.roles) {
		return ""
	}
	return string(a.createDialog.roles[a.createDialog.roleIndex]) + " ▼"
}

func (a *App) createDialogProviderText() string {
	if a.createDialog.providerIndex < 0 || a.createDialog.providerIndex >= len(a.createDialog.providers) {
		return ""
	}
	return a.createDialog.providers[a.createDialog.providerIndex].Label + " ▼"
}

func (a *App) createDialogModelText() string {
	if a.createDialog.model == nil {
		return ""
	}
	return a.createDialog.model.VisibleText()
}

func (a *App) drawCreateDialogDropdown(screen tcell.Screen, px, py, pw int) {
	options := a.currentCreateDialogDropdownOptions()
	if len(options) == 0 {
		return
	}
	x := px + 14
	y := py + 4
	if a.createDialog.dropdownField == createFieldProvider {
		y = py + 6
	}
	boxH := len(options) + 2
	if boxH > 8 {
		boxH = 8
	}
	boxW := pw - 18
	if boxW < 20 {
		boxW = 20
	}
	bg := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	for i := 0; i < boxH; i++ {
		drawText(screen, x, y+i, boxW, "", bg)
	}
	drawBox(screen, x, y, boxW, boxH, "", true)
	start := 0
	if a.createDialog.dropdownIndex >= boxH-2 {
		start = a.createDialog.dropdownIndex - (boxH - 3)
	}
	for row := 0; row < boxH-2; row++ {
		idx := start + row
		if idx >= len(options) {
			break
		}
		style := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
		if idx == a.createDialog.dropdownIndex {
			style = style.Background(tcell.ColorDarkCyan)
		}
		drawText(screen, x+1, y+1+row, boxW-2, sanitizePreviewText(options[idx]), style)
	}
}

func (a *App) drawProviderEditorDialog(screen tcell.Screen, w, h int) {
	if screen == nil || !a.providerEdit.open || w < 50 || h < 18 {
		return
	}
	pw := 88
	if pw > w-4 {
		pw = w - 4
	}
	ph := 20
	if ph > h-4 {
		ph = h - 4
	}
	px := (w - pw) / 2
	py := (h - ph) / 2
	dialogStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	for i := 0; i < ph; i++ {
		drawText(screen, px, py+i, pw, "", dialogStyle)
	}
	drawBox(screen, px, py, pw, ph, "Edit Providers", true)
	contentX := px + 2
	contentW := pw - 4
	row := py + 2

	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorSelect, "Provider", a.providerEditorSelectText(), a.providerEdit.field == providerEditorSelect)
	row += 2
	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorName, "Name", a.providerEditorText(a.providerEdit.name), a.providerEdit.field == providerEditorName)
	row += 2
	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorType, "Type", a.providerEditorTypeText(), a.providerEdit.field == providerEditorType)
	row += 2
	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorProtocol, "Protocol", a.providerEditorProtocolText(), a.providerEdit.field == providerEditorProtocol)
	row += 2
	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorModel, "Model", a.providerEditorText(a.providerEdit.model), a.providerEdit.field == providerEditorModel)
	row += 2
	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorBaseURL, "BaseURL", a.providerEditorText(a.providerEdit.baseURL), a.providerEdit.field == providerEditorBaseURL)
	row += 2
	a.drawProviderEditorDialogField(screen, contentX, row, contentW, providerEditorAPIKey, "API Key", a.providerEditorText(a.providerEdit.apiKey), a.providerEdit.field == providerEditorAPIKey)
	row = py + ph - 3

	saveStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	resetStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	topStyle := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	if a.providerEdit.field == providerEditorSave {
		saveStyle = saveStyle.Background(tcell.ColorDarkCyan)
	}
	if a.providerEdit.field == providerEditorReset {
		resetStyle = resetStyle.Background(tcell.ColorDarkCyan)
	}
	if a.providerEdit.field == providerEditorTop {
		topStyle = topStyle.Background(tcell.ColorDarkCyan)
	}
	drawText(screen, contentX, row, 10, "[ Save ]", saveStyle)
	drawText(screen, contentX+12, row, 11, "[ Reset ]", resetStyle)
	drawText(screen, contentX+25, row, 9, "[ Top ]", topStyle)
	help := "Select/Type with Left/Right, edit fields directly, Save writes ~/.nox/providers.toml"
	if strings.TrimSpace(a.providerEdit.errorText) != "" {
		help = "Error: " + strings.TrimSpace(a.providerEdit.errorText)
	}
	drawText(screen, contentX, py+ph-2, contentW, sanitizePreviewText(help), tcell.StyleDefault.Foreground(tcell.ColorGray))
	if a.providerEdit.dropdownOpen {
		a.drawProviderEditorDropdown(screen, px, py, pw)
	}
}

func (a *App) providerEditorSelectText() string {
	if len(a.providerEdit.providers) == 0 || a.providerEdit.selected < 0 || a.providerEdit.selected >= len(a.providerEdit.providers) {
		return "(none)"
	}
	item := a.providerEdit.providers[a.providerEdit.selected].Normalize()
	name := item.Name
	if name == "" {
		name = "(new provider)"
	}
	return fmt.Sprintf("%s (%d/%d) ▼", name, a.providerEdit.selected+1, len(a.providerEdit.providers))
}

func (a *App) providerEditorTypeText() string {
	if a.providerEdit.typeIndex < 0 || a.providerEdit.typeIndex >= len(a.providerEdit.types) {
		return ""
	}
	return a.providerEdit.types[a.providerEdit.typeIndex] + " ▼"
}

func (a *App) providerEditorProtocolText() string {
	if a.providerEdit.protocolIndex < 0 || a.providerEdit.protocolIndex >= len(a.providerEdit.protocols) {
		return ""
	}
	return a.providerEdit.protocols[a.providerEdit.protocolIndex] + " ▼"
}

func (a *App) providerEditorText(buf *inputBuffer) string {
	if buf == nil {
		return ""
	}
	return buf.VisibleText()
}

func (a *App) drawProviderEditorDropdown(screen tcell.Screen, px, py, pw int) {
	options := a.currentProviderEditorDropdownOptions()
	if len(options) == 0 {
		return
	}
	x := px + 14
	y := py + 2
	if a.providerEdit.dropdownField == providerEditorType {
		y = py + 6
	}
	if a.providerEdit.dropdownField == providerEditorProtocol {
		y = py + 8
	}
	boxH := len(options) + 2
	if boxH > 8 {
		boxH = 8
	}
	boxW := pw - 18
	if boxW < 24 {
		boxW = 24
	}
	bg := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	for i := 0; i < boxH; i++ {
		drawText(screen, x, y+i, boxW, "", bg)
	}
	drawBox(screen, x, y, boxW, boxH, "", true)
	start := 0
	if a.providerEdit.dropdownIndex >= boxH-2 {
		start = a.providerEdit.dropdownIndex - (boxH - 3)
	}
	for row := 0; row < boxH-2; row++ {
		idx := start + row
		if idx >= len(options) {
			break
		}
		style := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
		if idx == a.providerEdit.dropdownIndex {
			style = style.Background(tcell.ColorDarkCyan)
		}
		drawText(screen, x+1, y+1+row, boxW-2, sanitizePreviewText(options[idx]), style)
	}
}

func writeClipboardText(text string) error {
	switch runtime.GOOS {
	case "windows":
		return runClipboardCommand("cmd", "/c", "clip", text)
	case "darwin":
		return runClipboardCommand("pbcopy", text)
	default:
		if err := runClipboardCommand("wl-copy", text); err == nil {
			return nil
		}
		if err := runClipboardCommand("xclip", "-selection", "clipboard", text); err == nil {
			return nil
		}
		return runClipboardCommand("xsel", "--clipboard", "--input", text)
	}
}

func runClipboardCommand(name string, argsAndText ...string) error {
	if len(argsAndText) == 0 {
		return fmt.Errorf("clipboard command missing text input")
	}
	text := argsAndText[len(argsAndText)-1]
	args := argsAndText[:len(argsAndText)-1]
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(text)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s: %w: %s", name, err, msg)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
