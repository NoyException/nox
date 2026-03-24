package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type inputTextArea struct {
	*tview.TextArea
	app          *App
	inputCapture func(event *tcell.EventKey) *tcell.EventKey
}

func newInputTextArea(app *App) *inputTextArea {
	return &inputTextArea{
		TextArea: tview.NewTextArea(),
		app:      app,
	}
}

func (i *inputTextArea) PasteHandler() func(text string, setFocus func(p tview.Primitive)) {
	if i == nil || i.TextArea == nil {
		return nil
	}
	return i.WrapPasteHandler(func(text string, setFocus func(p tview.Primitive)) {
		if i.app == nil {
			return
		}
		i.app.handleInputPaste(text)
		if setFocus != nil {
			setFocus(i)
		}
	})
}

func (i *inputTextArea) captureInput(ev *tcell.EventKey) *tcell.EventKey {
	if i == nil || i.app == nil || ev == nil {
		return ev
	}
	switch ev.Key() {
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if i.app.handleInputDeleteBackward() {
			return nil
		}
	case tcell.KeyDelete, tcell.KeyCtrlD:
		if i.app.handleInputDeleteForward() {
			return nil
		}
	case tcell.KeyRune:
		if ev.Modifiers() == tcell.ModNone || ev.Modifiers() == tcell.ModShift {
			if i.app.handleInputRune(ev.Rune()) {
				return nil
			}
		}
	case tcell.KeyLeft:
		if i.app.handleInputMoveLeft() {
			return nil
		}
	case tcell.KeyRight:
		if i.app.handleInputMoveRight() {
			return nil
		}
	}
	return ev
}

func (i *inputTextArea) SetInputCapture(capture func(event *tcell.EventKey) *tcell.EventKey) *inputTextArea {
	if i == nil || i.TextArea == nil {
		return i
	}
	i.inputCapture = capture
	i.TextArea.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		next := i.captureInput(event)
		if next == nil {
			return nil
		}
		if i.inputCapture != nil {
			return i.inputCapture(next)
		}
		return next
	})
	return i
}

func (i *inputTextArea) Draw(screen tcell.Screen) {
	if i == nil || i.TextArea == nil {
		return
	}
	i.TextArea.Draw(screen)
	i.drawPlaceholderSpans(screen)
}

func (i *inputTextArea) Select(start, end int) {
	if i == nil || i.TextArea == nil {
		return
	}
	text := i.TextArea.GetText()
	i.TextArea.Select(runeIndexToByte(text, start), runeIndexToByte(text, end))
}

func (i *inputTextArea) GetSelection() (string, int, int) {
	if i == nil || i.TextArea == nil {
		return "", 0, 0
	}
	selected, start, end := i.TextArea.GetSelection()
	text := i.TextArea.GetText()
	return selected, byteIndexToRune(text, start), byteIndexToRune(text, end)
}

func (i *inputTextArea) Replace(start, end int, text string) {
	if i == nil || i.TextArea == nil {
		return
	}
	current := i.TextArea.GetText()
	i.TextArea.Replace(runeIndexToByte(current, start), runeIndexToByte(current, end), text)
}

func (i *inputTextArea) drawPlaceholderSpans(screen tcell.Screen) {
	if i == nil || i.app == nil || screen == nil {
		return
	}
	segments := i.app.inputRenderSegments()
	if len(segments) == 0 {
		return
	}
	text := i.GetText()
	if text == "" {
		return
	}
	_, _, width, height := i.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}
	x, y, _, _ := i.GetInnerRect()
	labelWidth := i.GetLabelWidth()
	if labelWidth == 0 {
		labelWidth = tview.TaggedStringWidth(i.GetLabel())
	}
	textX := x + labelWidth
	textWidth := width - labelWidth
	if textWidth <= 0 {
		textWidth = 1
	}

	type renderedRune struct {
		r           rune
		placeholder bool
	}
	sequence := make([]renderedRune, 0, len([]rune(text)))
	for _, seg := range segments {
		for _, r := range []rune(seg.text) {
			sequence = append(sequence, renderedRune{r: r, placeholder: seg.placeholder})
		}
	}

	pos := 0
	for row := 0; row < height && pos < len(sequence); row++ {
		col := 0
		for col < textWidth && pos < len(sequence) {
			item := sequence[pos]
			if item.r == '\n' {
				pos++
				break
			}
			cellWidth := 1
			if w := tview.TaggedStringWidth(string(item.r)); w > 0 {
				cellWidth = w
			}
			if col+cellWidth > textWidth {
				break
			}
			mainc, combc, baseStyle, _ := screen.GetContent(textX+col, y+row)
			if mainc != item.r {
				break
			}
			if item.placeholder {
				style := baseStyle.Foreground(tcell.ColorPurple).Bold(true)
				screen.SetContent(textX+col, y+row, mainc, combc, style)
				for w := 1; w < cellWidth && col+w < textWidth; w++ {
					mainc2, combc2, baseStyle2, _ := screen.GetContent(textX+col+w, y+row)
					screen.SetContent(textX+col+w, y+row, mainc2, combc2, baseStyle2.Foreground(tcell.ColorPurple).Bold(true))
				}
			}
			col += cellWidth
			pos++
		}
	}
}
