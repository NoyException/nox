package tui

import (
	"strings"

	"github.com/gdamore/tcell/v3"
)

func drawTaggedText(screen tcell.Screen, x, y, width int, text string, baseStyle tcell.Style) {
	if screen == nil || width <= 0 {
		return
	}
	for col := 0; col < width; col++ {
		screen.SetContent(x+col, y, ' ', nil, baseStyle)
	}
	line := renderTaggedTextLine(text, width, baseStyle)
	col := 0
	for _, glyph := range line {
		if col >= width {
			break
		}
		_, drawnWidth := screen.Put(x+col, y, glyph.text, glyph.style)
		if drawnWidth <= 0 {
			drawnWidth = glyph.width
		}
		if drawnWidth <= 0 {
			drawnWidth = 1
		}
		col += drawnWidth
	}
}

func renderTaggedTextLine(text string, width int, baseStyle tcell.Style) []styledGlyph {
	if width <= 0 || text == "" {
		return nil
	}
	out := make([]styledGlyph, 0, len(text))
	style := baseStyle
	col := 0
	for i := 0; i < len(text) && col < width; {
		switch {
		case strings.HasPrefix(text[i:], "[[]"):
			if col+1 > width {
				return out
			}
			out = append(out, styledGlyph{text: "[", width: 1, style: style})
			col++
			i += 3
		case strings.HasPrefix(text[i:], "[]"):
			if col+1 > width {
				return out
			}
			out = append(out, styledGlyph{text: "]", width: 1, style: style})
			col++
			i += 2
		case text[i] == '[':
			end := strings.IndexByte(text[i:], ']')
			if end > 0 {
				end += i
				style = applyTUIViewTag(text[i:end+1], style, baseStyle)
				i = end + 1
				continue
			}
			fallthrough
		default:
			cluster, _, clusterWidth, _ := firstDisplayCluster(text[i:])
			if cluster == "\n" {
				return out
			}
			if clusterWidth > 0 && col+clusterWidth > width {
				return out
			}
			out = append(out, styledGlyph{text: cluster, width: clusterWidth, style: style})
			col += clusterWidth
			i += len(cluster)
		}
	}
	return out
}

func applyTUIViewTag(tag string, currentStyle, baseStyle tcell.Style) tcell.Style {
	if !isTUIViewStyleTag(tag) && !isTUIViewResetTag(tag) {
		return currentStyle
	}
	if isTUIViewResetTag(tag) {
		return baseStyle
	}
	body := tag[1 : len(tag)-1]
	parts := strings.Split(body, ":")
	style := currentStyle
	if len(parts) > 0 {
		style = applyTagColor(style, baseStyle, parts[0], true)
	}
	if len(parts) > 1 {
		style = applyTagColor(style, baseStyle, parts[1], false)
	}
	if len(parts) > 2 {
		style = applyTagFlags(style, baseStyle, parts[2])
	}
	return style
}

func applyTagColor(style, baseStyle tcell.Style, value string, foreground bool) tcell.Style {
	value = strings.TrimSpace(strings.ToLower(value))
	switch value {
	case "":
		return style
	case "-":
		if foreground {
			return style.Foreground(baseStyle.GetForeground())
		}
		return style.Background(baseStyle.GetBackground())
	default:
		color := tcell.GetColor(value)
		if foreground {
			return style.Foreground(color)
		}
		return style.Background(color)
	}
}

func applyTagFlags(style, baseStyle tcell.Style, flags string) tcell.Style {
	flags = strings.TrimSpace(strings.ToLower(flags))
	if flags == "" {
		return style
	}
	if flags == "-" {
		return style.
			Bold(baseStyle.HasBold()).
			Italic(baseStyle.HasItalic()).
			Underline(baseStyle.HasUnderline()).
			StrikeThrough(baseStyle.HasStrikeThrough())
	}
	return style.
		Bold(strings.Contains(flags, "b")).
		Italic(strings.Contains(flags, "i")).
		Underline(strings.Contains(flags, "u")).
		StrikeThrough(strings.Contains(flags, "s"))
}
