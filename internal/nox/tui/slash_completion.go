package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v3"
)

type slashCompletionItem struct {
	name    string
	display string
	insert  string
}

type slashCompletionState struct {
	visible      bool
	items        []slashCompletionItem
	selected     int
	replaceStart int
	replaceEnd   int
}

func slashCompletionCatalog() []slashCompletionItem {
	items := []slashCompletionItem{
		{name: "help", display: "/help", insert: "help"},
		{name: "exit", display: "/exit", insert: "exit"},
		{name: "exit force", display: "/exit force", insert: "exit force"},
		{name: "continue", display: "/continue", insert: "continue"},
		{name: "check", display: "/check", insert: "check"},
		{name: "stop", display: "/stop <reason>", insert: "stop "},
		{name: "interrupt", display: "/interrupt <reason>", insert: "interrupt "},
		{name: "compress", display: "/compress [target_tokens]", insert: "compress "},
		{name: "delete", display: "/delete [recursive]", insert: "delete "},
		{name: "approve", display: "/approve [reason]", insert: "approve "},
		{name: "reject", display: "/reject [reason]", insert: "reject "},
		{name: "to", display: "/to <sid> run <cmd>", insert: "to "},
	}
	slices.SortFunc(items, func(a, b slashCompletionItem) int {
		return strings.Compare(a.name, b.name)
	})
	return items
}

func buildSlashCompletion(text string, cursor int) slashCompletionState {
	runes := []rune(text)
	if len(runes) == 0 || runes[0] != '/' {
		return slashCompletionState{}
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}

	tokenEnd := len(runes)
	for i := 1; i < len(runes); i++ {
		if unicode.IsSpace(runes[i]) {
			tokenEnd = i
			break
		}
	}

	if tokenEnd < len(runes) {
		return slashCompletionState{}
	}
	if cursor > tokenEnd {
		return slashCompletionState{}
	}

	query := strings.ToLower(strings.TrimSpace(string(runes[1:tokenEnd])))
	items := filterSlashCompletionItems(query)
	if len(items) == 0 {
		return slashCompletionState{}
	}

	state := slashCompletionState{
		visible:      true,
		items:        items,
		replaceStart: 1,
		replaceEnd:   len(runes),
	}
	if idx := state.indexByName(query); idx >= 0 {
		state.selected = idx
	}
	return state
}

func filterSlashCompletionItems(query string) []slashCompletionItem {
	all := slashCompletionCatalog()
	if query == "" {
		items := make([]slashCompletionItem, len(all))
		copy(items, all)
		return items
	}
	items := make([]slashCompletionItem, 0, len(all))
	for _, item := range all {
		if strings.HasPrefix(item.name, query) {
			items = append(items, item)
		}
	}
	return items
}

func currentSlashCommandToken(text string) string {
	runes := []rune(text)
	if len(runes) == 0 || runes[0] != '/' {
		return ""
	}
	end := len(runes)
	for i := 1; i < len(runes); i++ {
		if unicode.IsSpace(runes[i]) {
			end = i
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(string(runes[1:end])))
}

func (s slashCompletionState) indexByName(name string) int {
	if name == "" {
		return -1
	}
	for i, item := range s.items {
		if strings.EqualFold(item.name, name) {
			return i
		}
	}
	return -1
}

func (a *App) refreshSlashCompletion() {
	if a == nil || a.inputBuf == nil {
		return
	}
	prevName := ""
	if item, ok := a.selectedSlashCompletionItem(); ok {
		prevName = item.name
	}
	state := buildSlashCompletion(a.inputBuf.VisibleText(), a.inputBuf.Cursor())
	if !state.visible {
		a.slashCompletion = slashCompletionState{}
		return
	}
	if current := currentSlashCommandToken(a.inputBuf.VisibleText()); current != "" {
		if idx := state.indexByName(current); idx >= 0 {
			state.selected = idx
			a.slashCompletion = state
			return
		}
	}
	if idx := state.indexByName(prevName); idx >= 0 {
		state.selected = idx
	}
	a.slashCompletion = state
}

func (a *App) selectedSlashCompletionItem() (slashCompletionItem, bool) {
	if a == nil || !a.slashCompletion.visible || len(a.slashCompletion.items) == 0 {
		return slashCompletionItem{}, false
	}
	if a.slashCompletion.selected < 0 {
		a.slashCompletion.selected = 0
	}
	if a.slashCompletion.selected >= len(a.slashCompletion.items) {
		a.slashCompletion.selected = len(a.slashCompletion.items) - 1
	}
	return a.slashCompletion.items[a.slashCompletion.selected], true
}

func (a *App) hasExactSlashCompletionSelection() bool {
	item, ok := a.selectedSlashCompletionItem()
	if !ok {
		return false
	}
	return strings.EqualFold(currentSlashCommandToken(a.inputBuf.VisibleText()), item.name)
}

func (a *App) applySelectedSlashCompletion() bool {
	item, ok := a.selectedSlashCompletionItem()
	if !ok || a.inputBuf == nil {
		return false
	}
	a.inputBuf.ReplaceRange(a.slashCompletion.replaceStart, a.slashCompletion.replaceEnd, item.insert)
	a.slashCompletion.replaceStart = 1
	a.slashCompletion.replaceEnd = a.inputBuf.Len()
	return true
}

func (a *App) cycleSlashCompletion(delta int) bool {
	if !a.slashCompletion.visible || len(a.slashCompletion.items) == 0 {
		return false
	}
	if delta != 0 && a.hasExactSlashCompletionSelection() && len(a.slashCompletion.items) > 1 {
		next := (a.slashCompletion.selected + delta) % len(a.slashCompletion.items)
		if next < 0 {
			next += len(a.slashCompletion.items)
		}
		a.slashCompletion.selected = next
	}
	return a.applySelectedSlashCompletion()
}

func (a *App) moveSlashCompletion(delta int) bool {
	if !a.slashCompletion.visible || len(a.slashCompletion.items) == 0 {
		return false
	}
	next := a.slashCompletion.selected + delta
	if next < 0 {
		next = 0
	}
	if next >= len(a.slashCompletion.items) {
		next = len(a.slashCompletion.items) - 1
	}
	a.slashCompletion.selected = next
	return true
}

func (a *App) drawSlashCompletion(screen tcell.Screen, x, y, width int) {
	if a == nil || screen == nil {
		return
	}
	if !a.slashCompletion.visible || len(a.slashCompletion.items) == 0 || width < 12 {
		return
	}

	items := a.slashCompletion.items

	boxW := 14
	for _, item := range items {
		if l := displayWidth(item.display) + 2; l > boxW {
			boxW = l
		}
	}
	if boxW > width {
		boxW = width
	}
	boxH := len(items) + 2
	boxY := y - boxH - 1
	if boxY < 1 {
		boxY = 1
	}

	bg := tcell.StyleDefault.Background(tcell.ColorBlack).Foreground(tcell.ColorWhite)
	for row := 0; row < boxH; row++ {
		drawText(screen, x, boxY+row, boxW, "", bg)
	}
	drawBox(screen, x, boxY, boxW, boxH, "Commands", true)
	for i, item := range items {
		style := bg
		if i == a.slashCompletion.selected {
			style = style.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite)
		}
		drawText(screen, x+1, boxY+1+i, boxW-2, sanitizePreviewText(item.display), style)
	}
}
