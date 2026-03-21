package tui

import (
	"fmt"
	"regexp"
	"strings"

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
	for len(text) > 0 {
		switch {
		case strings.HasPrefix(text, "`"):
			if rendered, rest, ok := renderWrappedInline(text, "`", "`", "[green::b]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				text = rest
				continue
			}
		case strings.HasPrefix(text, "**"):
			if rendered, rest, ok := renderWrappedInline(text, "**", "**", "[::b]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				text = rest
				continue
			}
		case strings.HasPrefix(text, "__"):
			if rendered, rest, ok := renderWrappedInline(text, "__", "__", "[::b]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				text = rest
				continue
			}
		case strings.HasPrefix(text, "*"):
			if rendered, rest, ok := renderWrappedInline(text, "*", "*", "[::i]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				text = rest
				continue
			}
		case strings.HasPrefix(text, "_"):
			if rendered, rest, ok := renderWrappedInline(text, "_", "_", "[::i]", "[-:-:-]"); ok {
				b.WriteString(rendered)
				text = rest
				continue
			}
		case strings.HasPrefix(text, "["):
			if rendered, rest, ok := renderMarkdownLink(text); ok {
				b.WriteString(rendered)
				text = rest
				continue
			}
		}

		next := nextMarkdownTokenIndex(text)
		if next <= 0 {
			next = len(text)
		}
		b.WriteString(tview.Escape(text[:next]))
		text = text[next:]
	}
	return b.String()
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
