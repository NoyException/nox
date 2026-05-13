package tui

import (
	"strings"
)

func tuiEscape(text string) string {
	if text == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch r {
		case '[':
			b.WriteString("[[]")
		case ']':
			b.WriteString("[]")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func tuiUnescape(text string) string {
	if text == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		switch {
		case strings.HasPrefix(text[i:], "[[]"):
			b.WriteByte('[')
			i += 3
		case strings.HasPrefix(text[i:], "[]"):
			b.WriteByte(']')
			i += 2
		default:
			b.WriteByte(text[i])
			i++
		}
	}
	return b.String()
}

func plainTUIViewText(text string) string {
	return tuiUnescape(stripTUIViewTags(text))
}

func taggedStringWidth(text string) int {
	return displayWidth(plainTUIViewText(text))
}

func wordWrapTagged(text string, width int) []string {
	if width <= 0 || text == "" {
		return []string{text}
	}
	type token struct {
		text  string
		width int
	}
	tokens := tokenizeTaggedText(text)
	lines := make([]string, 0, 4)
	var line strings.Builder
	lineWidth := 0
	for _, tok := range tokens {
		if tok.text == "\n" {
			lines = append(lines, line.String())
			line.Reset()
			lineWidth = 0
			continue
		}
		if tok.width > 0 && lineWidth+tok.width > width && lineWidth > 0 {
			lines = append(lines, line.String())
			line.Reset()
			lineWidth = 0
		}
		line.WriteString(tok.text)
		lineWidth += tok.width
	}
	lines = append(lines, line.String())
	return lines
}

func tokenizeTaggedText(text string) []struct {
	text  string
	width int
} {
	tokens := make([]struct {
		text  string
		width int
	}, 0, len(text))
	for i := 0; i < len(text); {
		switch {
		case strings.HasPrefix(text[i:], "[[]"):
			tokens = append(tokens, struct {
				text  string
				width int
			}{text: "[[]", width: 1})
			i += 3
		case strings.HasPrefix(text[i:], "[]"):
			tokens = append(tokens, struct {
				text  string
				width int
			}{text: "[]", width: 1})
			i += 2
		case text[i] == '[':
			if end := strings.IndexByte(text[i:], ']'); end > 0 {
				end += i
				tokens = append(tokens, struct {
					text  string
					width int
				}{text: text[i : end+1], width: 0})
				i = end + 1
				continue
			}
			fallthrough
		default:
			cluster, _, width, _ := firstDisplayCluster(text[i:])
			size := len(cluster)
			if size <= 0 {
				size = 1
			}
			tokens = append(tokens, struct {
				text  string
				width int
			}{text: cluster, width: width})
			i += size
		}
	}
	return tokens
}

func stripTUIViewTags(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	inTag := false
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "[[]"):
			b.WriteByte('[')
			i += 2
		case strings.HasPrefix(s[i:], "[]"):
			b.WriteByte(']')
			i += 1
		case s[i] == '[':
			inTag = true
		case s[i] == ']' && inTag:
			inTag = false
		default:
			if !inTag {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}
