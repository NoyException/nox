package tui

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/tview"
)

var orderedListItemPattern = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)

func renderMarkdownForTUIView(text string) string {
	text = normalizeMarkdownText(text)
	if strings.TrimSpace(text) == "" {
		return ""
	}

	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inCodeBlock := false

	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCodeBlock = !inCodeBlock
			if !inCodeBlock && len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		if inCodeBlock {
			out = append(out, "[green]"+tview.Escape(line)+"[-]")
			continue
		}
		if trimmed == "" {
			out = append(out, "")
			continue
		}
		if heading, ok := renderMarkdownHeading(trimmed); ok {
			out = append(out, heading)
			continue
		}
		if quote, ok := renderMarkdownQuote(trimmed); ok {
			out = append(out, quote)
			continue
		}
		if item, ok := renderMarkdownListItem(trimmed); ok {
			out = append(out, item)
			continue
		}
		out = append(out, renderMarkdownInline(trimmed))
	}

	return strings.TrimSpace(strings.Join(out, "\n"))
}

func normalizeMarkdownText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimSpace(text)
}

func renderMarkdownHeading(line string) (string, bool) {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level >= len(line) || line[level] != ' ' {
		return "", false
	}
	content := strings.TrimSpace(line[level+1:])
	if content == "" {
		return "", false
	}
	style := "[yellow::b]"
	if level >= 3 {
		style = "[white::b]"
	}
	return style + renderMarkdownInline(content) + "[-:-:-]", true
}

func renderMarkdownQuote(line string) (string, bool) {
	if !strings.HasPrefix(line, ">") {
		return "", false
	}
	content := strings.TrimSpace(strings.TrimPrefix(line, ">"))
	if content == "" {
		content = " "
	}
	return "[gray]>[-] " + renderMarkdownInline(content), true
}

func renderMarkdownListItem(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
		return "[teal]-[-] " + renderMarkdownInline(strings.TrimSpace(trimmed[2:])), true
	}
	match := orderedListItemPattern.FindStringSubmatch(trimmed)
	if len(match) == 3 {
		return fmt.Sprintf("[teal]%s.[-] %s", match[1], renderMarkdownInline(strings.TrimSpace(match[2]))), true
	}
	return "", false
}

func renderMarkdownInline(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		switch {
		case strings.HasPrefix(text[i:], "`"):
			if rendered, next, ok := renderCodeInlineAt(text, i); ok {
				b.WriteString(rendered)
				i = next
				continue
			}
		case strings.HasPrefix(text[i:], "**"):
			if rendered, next, ok := renderEmphasisInlineAt(text, i, "**", "[::b]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				i = next
				continue
			}
		case strings.HasPrefix(text[i:], "__"):
			if rendered, next, ok := renderEmphasisInlineAt(text, i, "__", "[::b]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				i = next
				continue
			}
		case strings.HasPrefix(text[i:], "*"):
			if rendered, next, ok := renderEmphasisInlineAt(text, i, "*", "[::i]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				i = next
				continue
			}
		case strings.HasPrefix(text[i:], "_"):
			if rendered, next, ok := renderEmphasisInlineAt(text, i, "_", "[::i]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				i = next
				continue
			}
		case strings.HasPrefix(text[i:], "["):
			if rendered, next, ok := renderMarkdownLinkAt(text, i); ok {
				b.WriteString(rendered)
				i = next
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError || size <= 0 {
			size = 1
		}
		b.WriteString(tview.Escape(text[i : i+size]))
		i += size
	}
	return b.String()
}

func renderCodeInlineAt(text string, start int) (string, int, bool) {
	if !strings.HasPrefix(text[start:], "`") {
		return "", start, false
	}
	rest := text[start+1:]
	idx := strings.Index(rest, "`")
	if idx <= 0 {
		return "", start, false
	}
	content := rest[:idx]
	return "[green::b]" + tview.Escape(content) + "[-:-:-]", start + idx + 2, true
}

func renderEmphasisInlineAt(text string, start int, delim, startTag, endTag string) (string, int, bool) {
	if !strings.HasPrefix(text[start:], delim) || !markdownDelimiterCanOpen(text, start, delim) {
		return "", start, false
	}
	searchFrom := start + len(delim)
	for {
		idx := strings.Index(text[searchFrom:], delim)
		if idx < 0 {
			return "", start, false
		}
		idx += searchFrom
		if markdownDelimiterCanClose(text, idx, delim) {
			content := text[start+len(delim) : idx]
			if strings.TrimSpace(content) == "" {
				return "", start, false
			}
			return startTag + renderMarkdownInline(content) + endTag, idx + len(delim), true
		}
		searchFrom = idx + len(delim)
	}
}

func renderWrappedInline(text, open, close, startTag, endTag string) (string, string, bool) {
	if !strings.HasPrefix(text, open) {
		return "", text, false
	}
	rest := text[len(open):]
	idx := strings.Index(rest, close)
	if idx <= 0 {
		return "", text, false
	}
	content := rest[:idx]
	return startTag + renderMarkdownInline(content) + endTag, rest[idx+len(close):], true
}

func markdownDelimiterCanOpen(text string, idx int, delim string) bool {
	next, hasNext := firstRuneAfter(text, idx+len(delim))
	if !hasNext || unicode.IsSpace(next) {
		return false
	}
	if strings.Contains(delim, "_") {
		prev, hasPrev := lastRuneBefore(text, idx)
		if hasPrev && isMarkdownWordRune(prev) && isMarkdownWordRune(next) {
			return false
		}
	}
	return true
}

func markdownDelimiterCanClose(text string, idx int, delim string) bool {
	prev, hasPrev := lastRuneBefore(text, idx)
	if !hasPrev || unicode.IsSpace(prev) {
		return false
	}
	if strings.Contains(delim, "_") {
		next, hasNext := firstRuneAfter(text, idx+len(delim))
		if hasNext && isMarkdownWordRune(prev) && isMarkdownWordRune(next) {
			return false
		}
	}
	return true
}

func lastRuneBefore(text string, idx int) (rune, bool) {
	if idx <= 0 || idx > len(text) {
		return 0, false
	}
	r, _ := utf8.DecodeLastRuneInString(text[:idx])
	if r == utf8.RuneError {
		return 0, false
	}
	return r, true
}

func firstRuneAfter(text string, idx int) (rune, bool) {
	if idx < 0 || idx >= len(text) {
		return 0, false
	}
	r, _ := utf8.DecodeRuneInString(text[idx:])
	if r == utf8.RuneError {
		return 0, false
	}
	return r, true
}

func isMarkdownWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func renderMarkdownLink(text string) (string, string, bool) {
	if !strings.HasPrefix(text, "[") {
		return "", text, false
	}
	labelEnd := strings.Index(text, "](")
	if labelEnd <= 1 {
		return "", text, false
	}
	rest := text[labelEnd+2:]
	urlEnd := strings.Index(rest, ")")
	if urlEnd <= 0 {
		return "", text, false
	}
	label := text[1:labelEnd]
	url := rest[:urlEnd]
	rendered := "[blue::u]" + renderMarkdownInline(label) + "[-:-:-]"
	if strings.TrimSpace(url) != "" {
		rendered += " [gray](" + tview.Escape(strings.TrimSpace(url)) + ")[-]"
	}
	return rendered, rest[urlEnd+1:], true
}

func renderMarkdownLinkAt(text string, start int) (string, int, bool) {
	rendered, rest, ok := renderMarkdownLink(text[start:])
	if !ok {
		return "", start, false
	}
	return rendered, len(text) - len(rest), true
}

func nextMarkdownTokenIndex(text string) int {
	indices := []int{
		strings.Index(text, "`"),
		strings.Index(text, "**"),
		strings.Index(text, "__"),
		strings.Index(text, "*"),
		strings.Index(text, "_"),
		strings.Index(text, "["),
	}
	best := -1
	for _, idx := range indices {
		if idx < 0 {
			continue
		}
		if best < 0 || idx < best {
			best = idx
		}
	}
	return best
}
