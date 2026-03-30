package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
)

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
