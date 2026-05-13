package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/session"
)

type attachmentCaptureController struct {
	imported   []string
	discard    []string
	partsCh    chan []content.Part
	failSend   bool
	failImport error
	hints      []string
	hintErr    error
}

func (c *attachmentCaptureController) SafeExit(ctx context.Context, reason string) ([]session.ID, error) {
	return nil, nil
}
func (c *attachmentCaptureController) ForceExit(ctx context.Context, reason string) ([]session.ID, error) {
	return nil, nil
}
func (c *attachmentCaptureController) SaySession(ctx context.Context, sid session.ID, message string) error {
	return nil
}
func (c *attachmentCaptureController) SaySessionParts(ctx context.Context, sid session.ID, parts []content.Part) error {
	if c.failSend {
		return context.Canceled
	}
	if c.partsCh != nil {
		c.partsCh <- content.CloneParts(parts)
	}
	return nil
}
func (c *attachmentCaptureController) ImportSessionAttachment(ctx context.Context, sid session.ID, path string) (content.Part, string, error) {
	if c.failImport != nil {
		return content.Part{}, "", c.failImport
	}
	c.imported = append(c.imported, path)
	return content.FilePart("asset-spec", "application/pdf", filepath.Base(path)), "@attachment-spec", nil
}
func (c *attachmentCaptureController) DescribeSessionInputParts(ctx context.Context, sid session.ID, parts []content.Part) ([]string, error) {
	if c.hintErr != nil {
		return nil, c.hintErr
	}
	return append([]string(nil), c.hints...), nil
}
func (c *attachmentCaptureController) DiscardSessionAttachment(ctx context.Context, sid session.ID, refName string) error {
	c.discard = append(c.discard, refName)
	return nil
}
func (c *attachmentCaptureController) ContinueSession(ctx context.Context, sid session.ID) error {
	return nil
}
func (c *attachmentCaptureController) CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	return 0, nil
}
func (c *attachmentCaptureController) SetSessionProvider(ctx context.Context, sid session.ID, providerName string, model string) error {
	return nil
}
func (c *attachmentCaptureController) SyncProviders() error { return nil }
func (c *attachmentCaptureController) StopSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}
func (c *attachmentCaptureController) InterruptSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}
func (c *attachmentCaptureController) CheckSession(ctx context.Context, sid session.ID) error {
	return nil
}
func (c *attachmentCaptureController) CompressSession(ctx context.Context, sid session.ID, targetTokens int) error {
	return nil
}
func (c *attachmentCaptureController) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	return nil
}
func (c *attachmentCaptureController) ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}
func (c *attachmentCaptureController) RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func TestBracketedPasteInputPreservesNewlinesWithoutSubmitting(t *testing.T) {
	ctrl := &slashCompletionControllerStub{sayCh: make(chan string, 1)}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 5

	app.handleEvent(context.Background(), tcell.NewEventPaste(true))
	app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyRune, "hello", tcell.ModNone))
	app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyRune, "world", tcell.ModNone))
	app.handleEvent(context.Background(), tcell.NewEventPaste(false))

	if got := app.inputBuf.VisibleText(); got != "hello\nworld" {
		t.Fatalf("visible=%q want %q", got, "hello\nworld")
	}
	if got := app.inputBuf.SubmitText(); got != "hello\nworld" {
		t.Fatalf("submit=%q want %q", got, "hello\nworld")
	}

	select {
	case msg := <-ctrl.sayCh:
		t.Fatalf("unexpected say submission during paste: %q", msg)
	default:
	}
}

func TestBracketedPasteInputLargePasteUsesPlaceholder(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	large := strings.Repeat("a", largePasteThreshold+1)

	app.handleEvent(context.Background(), tcell.NewEventPaste(true))
	app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyRune, large, tcell.ModNone))
	app.handleEvent(context.Background(), tcell.NewEventPaste(false))

	if got := app.inputBuf.VisibleText(); got != "[Pasted 501 runes]" {
		t.Fatalf("visible=%q", got)
	}
	if got := app.inputBuf.SubmitText(); got != large {
		t.Fatal("submit text mismatch")
	}
}

func TestRenderInputLines_StylesPlaceholderDifferently(t *testing.T) {
	buf := newInputBuffer()
	buf.InsertText("A")
	buf.InsertPaste(strings.Repeat("x", largePasteThreshold+1))

	lines := renderInputLines(buf.RenderSegments(), 80)
	if len(lines) != 1 {
		t.Fatalf("lines=%d want 1", len(lines))
	}
	if len(lines[0]) < 2 {
		t.Fatalf("rendered runes=%d want at least 2", len(lines[0]))
	}

	if got := lines[0][0].style; got != tcell.StyleDefault {
		t.Fatalf("plain style=%v want default", got)
	}
	wantPlaceholderStyle := tcell.StyleDefault.Foreground(tcell.ColorDarkCyan)
	if got := lines[0][1].style; got != wantPlaceholderStyle {
		t.Fatalf("placeholder style=%v want %v", got, wantPlaceholderStyle)
	}
}

func TestRenderInputLines_TabUsesFourCellWidth(t *testing.T) {
	lines := renderInputLines([]inputRenderSegment{{text: "ab\tc"}}, 4)
	if got, want := len(lines), 3; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if got := joinStyledGlyphs(lines[0]); got != "ab" {
		t.Fatalf("first=%q want=%q", got, "ab")
	}
	if got := joinStyledGlyphs(lines[1]); got != "\t" {
		t.Fatalf("second=%q want=%q", got, "\t")
	}
	if got := joinStyledGlyphs(lines[2]); got != "c" {
		t.Fatalf("third=%q want=%q", got, "c")
	}
}

func TestHandleInputPaste_FilePathUsesAttachmentPlaceholder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.handleInputPaste(path)

	if got := app.inputBuf.VisibleText(); got != "[Attached spec.pdf]" {
		t.Fatalf("visible=%q", got)
	}
}

func TestSubmitInput_AttachmentImportsOnSend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	ctrl := &attachmentCaptureController{partsCh: make(chan []content.Part, 1)}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 5
	app.inputBuf.InsertText("look ")
	app.inputBuf.InsertPaste(path)

	app.submitInput(context.Background())

	select {
	case parts := <-ctrl.partsCh:
		if len(ctrl.imported) != 1 || ctrl.imported[0] != path {
			t.Fatalf("imported=%v", ctrl.imported)
		}
		if len(parts) != 2 {
			t.Fatalf("parts=%d want 2", len(parts))
		}
		if parts[0].Type != content.PartTypeText || parts[0].Text != "look " {
			t.Fatalf("part0=%+v", parts[0])
		}
		if parts[1].Type != content.PartTypeFile || parts[1].AssetID != "asset-spec" {
			t.Fatalf("part1=%+v", parts[1])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for multipart send")
	}
}

func TestSubmitInput_MissingAttachmentLogsErrorAndDiscardsInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	ctrl := &attachmentCaptureController{failImport: os.ErrNotExist}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 5
	app.inputBuf.InsertText("look ")
	app.inputBuf.InsertPaste(path)
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	app.submitInput(context.Background())

	if got := app.inputBuf.Len(); got != 0 {
		t.Fatalf("input length=%d want 0", got)
	}
	entries := app.cmdlog.Snapshot()
	if len(entries) == 0 {
		t.Fatal("expected error log entry")
	}
	last := entries[len(entries)-1]
	if last.Kind != CmdLogError {
		t.Fatalf("last kind=%s want %s", last.Kind, CmdLogError)
	}
	if !strings.Contains(last.Text, "attachment file no longer exists") {
		t.Fatalf("last text=%q", last.Text)
	}
	if !strings.Contains(last.Text, path) {
		t.Fatalf("last text=%q want path %q", last.Text, path)
	}
}

func TestSubmitInput_AttachmentAddsDegradationHintBeforeSend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	ctrl := &attachmentCaptureController{
		partsCh: make(chan []content.Part, 1),
		hints: []string{
			"Attached PDF; current model will receive extracted text or a text summary.",
		},
	}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 5
	app.inputBuf.InsertPaste(path)

	app.submitInput(context.Background())

	entries := app.cmdlog.Snapshot()
	found := false
	for _, entry := range entries {
		if entry.Kind == CmdLogHint && strings.Contains(entry.Text, "current model will receive extracted text or a text summary") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected degradation hint in cmdlog, got %#v", entries)
	}
}
