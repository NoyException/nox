package tui

import (
	"context"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/session"
)

type slashCompletionControllerStub struct {
	checkCh chan session.ID
	sayCh   chan string
	stopCh  chan string
}

func (c *slashCompletionControllerStub) SaySession(ctx context.Context, sid session.ID, message string) error {
	if c != nil && c.sayCh != nil {
		c.sayCh <- message
	}
	return nil
}

func (c *slashCompletionControllerStub) SaySessionParts(ctx context.Context, sid session.ID, parts []content.Part) error {
	if c != nil && c.sayCh != nil {
		c.sayCh <- content.PartsSummary(parts)
	}
	return nil
}

func (c *slashCompletionControllerStub) ImportSessionAttachment(ctx context.Context, sid session.ID, path string) (content.Part, string, error) {
	return content.FilePart("asset-test", "text/plain", path), "@attachment-test", nil
}

func (c *slashCompletionControllerStub) DiscardSessionAttachment(ctx context.Context, sid session.ID, refName string) error {
	return nil
}

func (c *slashCompletionControllerStub) ContinueSession(ctx context.Context, sid session.ID) error {
	return nil
}

func (c *slashCompletionControllerStub) CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	return 0, nil
}

func (c *slashCompletionControllerStub) SetSessionProvider(ctx context.Context, sid session.ID, providerName string, model string) error {
	return nil
}

func (c *slashCompletionControllerStub) SyncProviders() error {
	return nil
}

func (c *slashCompletionControllerStub) SafeExit(ctx context.Context, reason string) ([]session.ID, error) {
	return nil, nil
}

func (c *slashCompletionControllerStub) ForceExit(ctx context.Context, reason string) ([]session.ID, error) {
	return nil, nil
}

func (c *slashCompletionControllerStub) StopSession(ctx context.Context, sid session.ID, reason string) error {
	if c != nil && c.stopCh != nil {
		c.stopCh <- reason
	}
	return nil
}

func (c *slashCompletionControllerStub) InterruptSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}

func (c *slashCompletionControllerStub) CheckSession(ctx context.Context, sid session.ID) error {
	if c != nil && c.checkCh != nil {
		c.checkCh <- sid
	}
	return nil
}

func (c *slashCompletionControllerStub) CompressSession(ctx context.Context, sid session.ID, targetTokens int) error {
	return nil
}

func (c *slashCompletionControllerStub) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	return nil
}

func (c *slashCompletionControllerStub) ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func (c *slashCompletionControllerStub) RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func TestBuildSlashCompletion_ShowsCommandsForSlash(t *testing.T) {
	state := buildSlashCompletion("/", 1)
	if !state.visible {
		t.Fatal("expected slash completion to be visible")
	}
	if len(state.items) == 0 {
		t.Fatal("expected slash completion items")
	}
	if got := state.items[0].display; got != "/approve [reason]" {
		t.Fatalf("first completion=%q want /approve [reason]", got)
	}
	if got, want := len(state.items), len(slashCompletionCatalog()); got != want {
		t.Fatalf("items=%d want %d", got, want)
	}
}

func TestSlashCompletionCatalog_SortedByName(t *testing.T) {
	items := slashCompletionCatalog()
	if len(items) < 2 {
		t.Fatalf("catalog too small: %d", len(items))
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].name > items[i].name {
			t.Fatalf("catalog not sorted at %d: %q > %q", i, items[i-1].name, items[i].name)
		}
	}
}

func TestBuildSlashCompletion_FullMatchDoesNotExpandToAllCommands(t *testing.T) {
	state := buildSlashCompletion("/help", len([]rune("/help")))
	if !state.visible {
		t.Fatal("expected slash completion to stay visible")
	}
	if len(state.items) != 1 {
		t.Fatalf("items=%d want 1", len(state.items))
	}
	if got := state.items[0].display; got != "/help" {
		t.Fatalf("full match=%q want /help", got)
	}
}

func TestBuildSlashCompletion_HidesWhenArgumentsExist(t *testing.T) {
	state := buildSlashCompletion("/stop later", len([]rune("/stop later")))
	if state.visible {
		t.Fatalf("expected completion to hide when editing arguments, got %+v", state)
	}
}

func TestBuildSlashCompletion_HidesAfterTrailingSpace(t *testing.T) {
	state := buildSlashCompletion("/stop ", len([]rune("/stop ")))
	if state.visible {
		t.Fatalf("expected completion to hide after trailing space, got %+v", state)
	}
}

func TestBuildSlashCompletion_ShowsExitArgumentAfterTrailingSpace(t *testing.T) {
	state := buildSlashCompletion("/exit ", len([]rune("/exit ")))
	if !state.visible {
		t.Fatal("expected argument completion to be visible")
	}
	if len(state.items) != 1 {
		t.Fatalf("items=%d want 1", len(state.items))
	}
	if got := state.items[0].display; got != "force" {
		t.Fatalf("completion=%q want force", got)
	}
	if state.replaceStart != len([]rune("/exit ")) {
		t.Fatalf("replaceStart=%d want %d", state.replaceStart, len([]rune("/exit ")))
	}
	if state.replaceEnd != len([]rune("/exit ")) {
		t.Fatalf("replaceEnd=%d want %d", state.replaceEnd, len([]rune("/exit ")))
	}
}

func TestBuildSlashCompletion_FiltersExitArgumentPrefix(t *testing.T) {
	state := buildSlashCompletion("/exit fo", len([]rune("/exit fo")))
	if !state.visible {
		t.Fatal("expected argument completion to be visible")
	}
	if len(state.items) != 1 {
		t.Fatalf("items=%d want 1", len(state.items))
	}
	if got := state.items[0].display; got != "force" {
		t.Fatalf("completion=%q want force", got)
	}
}

func TestBuildSlashCompletion_HidesForUnknownSecondArgument(t *testing.T) {
	state := buildSlashCompletion("/exit nope", len([]rune("/exit nope")))
	if state.visible {
		t.Fatalf("expected completion to hide for unknown argument, got %+v", state)
	}
}

func TestBuildSlashCompletion_ShowsDeleteArgumentAfterTrailingSpace(t *testing.T) {
	state := buildSlashCompletion("/delete ", len([]rune("/delete ")))
	if !state.visible {
		t.Fatal("expected argument completion to be visible")
	}
	if len(state.items) != 1 {
		t.Fatalf("items=%d want 1", len(state.items))
	}
	if got := state.items[0].display; got != "recursive" {
		t.Fatalf("completion=%q want recursive", got)
	}
}

func TestBuildSlashCompletion_FiltersDeleteArgumentPrefix(t *testing.T) {
	state := buildSlashCompletion("/delete rec", len([]rune("/delete rec")))
	if !state.visible {
		t.Fatal("expected argument completion to be visible")
	}
	if len(state.items) != 1 {
		t.Fatalf("items=%d want 1", len(state.items))
	}
	if got := state.items[0].display; got != "recursive" {
		t.Fatalf("completion=%q want recursive", got)
	}
}

func TestBuildSlashCompletion_UsesDynamicProviderArgumentList(t *testing.T) {
	state := buildSlashCompletionWithContext("/provider d", len([]rune("/provider d")), slashCompletionContext{providerNames: []string{"openai", "deepseek", "deepseek", "  ", "anthropic"}})
	if !state.visible {
		t.Fatal("expected dynamic provider completion to be visible")
	}
	if len(state.items) != 1 {
		t.Fatalf("items=%d want 1", len(state.items))
	}
	if got := state.items[0].display; got != "deepseek" {
		t.Fatalf("completion=%q want deepseek", got)
	}
}

func TestInputTabCyclesSlashCompletions(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("/")
	app.inputBuf.SetCursor(len([]rune("/")))
	app.refreshSlashCompletion()

	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if got := app.inputBuf.VisibleText(); got != "/approve" {
		t.Fatalf("after first tab input=%q want /approve", got)
	}
	if app.focus != focusInput {
		t.Fatalf("focus=%v want focusInput", app.focus)
	}

	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if got := app.inputBuf.VisibleText(); got != "/check" {
		t.Fatalf("after second tab input=%q want /check", got)
	}
	if got := len(app.slashCompletion.items); got != len(slashCompletionCatalog()) {
		t.Fatalf("candidate count after tab=%d want %d", got, len(slashCompletionCatalog()))
	}
}

func TestInputTabAcceptsExitArgumentCompletion(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("/exit ")
	app.inputBuf.SetCursor(len([]rune("/exit ")))
	app.refreshSlashCompletion()

	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if got := app.inputBuf.VisibleText(); got != "/exit force" {
		t.Fatalf("after tab input=%q want /exit force", got)
	}
}

func TestInputTabAcceptsDeleteArgumentCompletion(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("/delete ")
	app.inputBuf.SetCursor(len([]rune("/delete ")))
	app.refreshSlashCompletion()

	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if got := app.inputBuf.VisibleText(); got != "/delete recursive" {
		t.Fatalf("after tab input=%q want /delete recursive", got)
	}
}

func TestInputTabSecondArgumentCompletionPreservesCommandPrefix(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("/exit fo")
	app.inputBuf.SetCursor(len([]rune("/exit fo")))
	app.refreshSlashCompletion()

	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if got := app.inputBuf.VisibleText(); got != "/exit force" {
		t.Fatalf("after tab input=%q want /exit force", got)
	}
}

func TestInputEnterAcceptsSlashCompletionBeforeSubmitting(t *testing.T) {
	ctrl := &slashCompletionControllerStub{stopCh: make(chan string, 1)}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 7
	app.inputBuf.SetPlainText("/sto")
	app.inputBuf.SetCursor(len([]rune("/sto")))
	app.refreshSlashCompletion()

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if got := app.inputBuf.VisibleText(); got != "/stop" {
		t.Fatalf("after first enter input=%q want /stop", got)
	}

	select {
	case reason := <-ctrl.stopCh:
		t.Fatalf("unexpected stop submission during completion accept: %q", reason)
	default:
	}
}

func TestInputEnterSubmitsExactSlashCommand(t *testing.T) {
	ctrl := &slashCompletionControllerStub{checkCh: make(chan session.ID, 1)}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 42
	app.inputBuf.SetPlainText("/check")
	app.inputBuf.SetCursor(len([]rune("/check")))
	app.refreshSlashCompletion()

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))

	select {
	case sid := <-ctrl.checkCh:
		if sid != 42 {
			t.Fatalf("session=%d want 42", sid)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for exact slash command submission")
	}
}

func TestInputCtrlEnterInsertsNewlineWithoutSubmitting(t *testing.T) {
	ctrl := &slashCompletionControllerStub{sayCh: make(chan string, 1)}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 5
	app.inputBuf.SetPlainText("hello")
	app.inputBuf.SetCursor(len([]rune("hello")))

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModCtrl))
	if got := app.inputBuf.VisibleText(); got != "hello\n" {
		t.Fatalf("after ctrl+enter input=%q want %q", got, "hello\n")
	}

	select {
	case msg := <-ctrl.sayCh:
		t.Fatalf("unexpected say submission during ctrl+enter: %q", msg)
	default:
	}
}

func TestInputAltCtrlRuneBracketInsertsNewlineWithoutSubmitting(t *testing.T) {
	ctrl := &slashCompletionControllerStub{sayCh: make(chan string, 1)}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 5
	app.inputBuf.SetPlainText("hello")
	app.inputBuf.SetCursor(len([]rune("hello")))

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyRune, "]", tcell.ModAlt|tcell.ModCtrl))
	if got := app.inputBuf.VisibleText(); got != "hello\n" {
		t.Fatalf("after alt+ctrl+rune ] input=%q want %q", got, "hello\n")
	}

	select {
	case msg := <-ctrl.sayCh:
		t.Fatalf("unexpected say submission during alt+ctrl+rune ]: %q", msg)
	default:
	}
}

func TestWrappedCursorPosition_HandlesWrapAndNewline(t *testing.T) {
	x, y, ok := wrappedCursorPosition("abcd\nef", len([]rune("abcd\ne")), 4)
	if !ok {
		t.Fatal("expected cursor position")
	}
	if x != 1 || y != 2 {
		t.Fatalf("cursor=(%d,%d) want (1,2)", x, y)
	}
}
