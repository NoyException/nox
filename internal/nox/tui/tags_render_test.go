package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
)

func TestRenderTaggedTextLine_AppliesMarkdownStyles(t *testing.T) {
	base := tcell.StyleDefault
	line := renderTaggedTextLine("[cyan::b]Agent:[-:-:-] [green::b]code[-:-:-]", 80, base)
	if got := joinStyledGlyphs(line); got != "Agent: code" {
		t.Fatalf("text=%q", got)
	}

	agentStyle := glyphStyleAtText(line, "A")
	if agentStyle.GetForeground() != tcell.GetColor("cyan") {
		t.Fatalf("agent fg=%v", agentStyle.GetForeground())
	}
	if !agentStyle.HasBold() {
		t.Fatal("expected Agent prefix to be bold")
	}

	codeStyle := glyphStyleAtText(line, "c")
	if codeStyle.GetForeground() != tcell.GetColor("green") {
		t.Fatalf("code fg=%v", codeStyle.GetForeground())
	}
	if !codeStyle.HasBold() {
		t.Fatal("expected code span to be bold")
	}
}

func TestRenderTaggedTextLine_ResetRestoresBaseStyle(t *testing.T) {
	base := tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(tcell.ColorDarkCyan)
	line := renderTaggedTextLine("[yellow::b]hi[-:-:-] there", 80, base)
	spaceStyle := glyphStyleAtText(line, " ")
	if spaceStyle.GetForeground() != base.GetForeground() {
		t.Fatalf("space fg=%v want=%v", spaceStyle.GetForeground(), base.GetForeground())
	}
	if spaceStyle.GetBackground() != base.GetBackground() {
		t.Fatalf("space bg=%v want=%v", spaceStyle.GetBackground(), base.GetBackground())
	}
	if spaceStyle.HasBold() != base.HasBold() {
		t.Fatalf("space bold=%v want=%v", spaceStyle.HasBold(), base.HasBold())
	}
}

func TestNormalizeTUIStyle_FillsDefaultBackgroundWithBlack(t *testing.T) {
	style := normalizeTUIStyle(tcell.StyleDefault.Foreground(tcell.ColorDarkCyan))
	if style.GetBackground() != tcell.ColorBlack {
		t.Fatalf("bg=%v want=%v", style.GetBackground(), tcell.ColorBlack)
	}
	if style.GetForeground() != tcell.ColorDarkCyan {
		t.Fatalf("fg=%v want=%v", style.GetForeground(), tcell.ColorDarkCyan)
	}
}

func TestRenderLogView_PreservesTaggedAgentMarkdown(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.cmdlog.Append(CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogReply,
		Text: "Agent: # Title\n`code`",
	})

	view := app.renderLogView(80)
	if len(view) == 0 {
		t.Fatal("expected rendered log lines")
	}
	joined := strings.Join(func() []string {
		out := make([]string, 0, len(view))
		for _, line := range view {
			out = append(out, line.Text)
		}
		return out
	}(), "\n")
	if !strings.Contains(joined, "[yellow::b]Title") {
		t.Fatalf("joined=%q", joined)
	}
	if !strings.Contains(joined, "[green::b]code") {
		t.Fatalf("joined=%q", joined)
	}
}

func TestRenderTaggedTextLine_RendersEscapedBracketLiteral(t *testing.T) {
	line := renderTaggedTextLine(tuiEscape("请看 [file:spec.pdf] 然后继续"), 80, tcell.StyleDefault)
	if got := joinStyledGlyphs(line); got != "请看 [file:spec.pdf] 然后继续" {
		t.Fatalf("text=%q", got)
	}
}

func glyphStyleAtText(line []styledGlyph, text string) tcell.Style {
	for _, glyph := range line {
		if glyph.text == text {
			return glyph.style
		}
	}
	return tcell.StyleDefault
}
