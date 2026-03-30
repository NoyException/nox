package tui

import "testing"

func TestWrapPlainText_UsesDisplayWidthForWideChars(t *testing.T) {
	lines := wrapPlainText("我先定位代码", 8)
	if got, want := len(lines), 2; got != want {
		t.Fatalf("len=%d want=%d lines=%q", got, want, lines)
	}
	if lines[0] != "我先定位" || lines[1] != "代码" {
		t.Fatalf("lines=%q", lines)
	}
}

func TestRenderInputLines_UsesDisplayWidthForWideChars(t *testing.T) {
	lines := renderInputLines([]inputRenderSegment{{text: "我先定位代码"}}, 8)
	if got, want := len(lines), 2; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if got := joinStyledGlyphs(lines[0]); got != "我先定位" {
		t.Fatalf("first=%q want=%q", got, "我先定位")
	}
	if got := joinStyledGlyphs(lines[1]); got != "代码" {
		t.Fatalf("second=%q want=%q", got, "代码")
	}
}

func TestWrappedCursorPosition_UsesDisplayWidthForWideChars(t *testing.T) {
	x, y, ok := wrappedCursorPosition("我先定位代码", len([]rune("我先定位")), 8)
	if !ok {
		t.Fatal("expected cursor position")
	}
	if x != 0 || y != 1 {
		t.Fatalf("cursor=(%d,%d) want (0,1)", x, y)
	}
}

func TestDisplayWidth_TabUsesSingleCellWidth(t *testing.T) {
	if got, want := displayWidth("\t"), 4; got != want {
		t.Fatalf("displayWidth(tab)=%d want=%d", got, want)
	}
}

func TestWrappedCursorPosition_TabMatchesRenderWidth(t *testing.T) {
	x, y, ok := wrappedCursorPosition("ab\tc", len([]rune("ab\t")), 4)
	if !ok {
		t.Fatal("expected cursor position")
	}
	if x != 0 || y != 2 {
		t.Fatalf("cursor=(%d,%d) want (0,2)", x, y)
	}
}

func TestWordWrapTagged_UsesDisplayWidthForWideChars(t *testing.T) {
	lines := wordWrapTagged("[green]我先定位代码[-]", 8)
	if got, want := len(lines), 2; got != want {
		t.Fatalf("len=%d want=%d lines=%q", got, want, lines)
	}
	if got := plainTUIViewText(lines[0]); got != "我先定位" {
		t.Fatalf("first=%q want=%q", got, "我先定位")
	}
	if got := plainTUIViewText(lines[1]); got != "代码" {
		t.Fatalf("second=%q want=%q", got, "代码")
	}
}

func joinStyledGlyphs(line []styledGlyph) string {
	out := ""
	for _, glyph := range line {
		out += glyph.text
	}
	return out
}

func TestTruncateDisplayText_DropsResidualTailWhenReplacingLongerLine(t *testing.T) {
	if got := truncateDisplayText("abcdefghijkl", 12); got != "abcdefghijkl" {
		t.Fatalf("first=%q want=%q", got, "abcdefghijkl")
	}
	if got := truncateDisplayText("short", 12); got != "short" {
		t.Fatalf("second=%q want=%q", got, "short")
	}
}
