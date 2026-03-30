package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

const displayTabWidth = 4

type displayCluster struct {
	text  string
	width int
	runes int
}

func displayWidth(text string) int {
	width := 0
	forEachDisplayCluster(text, func(cluster displayCluster) bool {
		width += cluster.width
		return true
	})
	return width
}

func truncateDisplayText(text string, width int) string {
	if width <= 0 || text == "" {
		return ""
	}
	var out strings.Builder
	col := 0
	forEachDisplayCluster(text, func(cluster displayCluster) bool {
		if cluster.text == "\n" {
			return false
		}
		if cluster.width > 0 && col+cluster.width > width {
			return false
		}
		out.WriteString(cluster.text)
		col += cluster.width
		return true
	})
	return out.String()
}

func wrapDisplayText(text string, width int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if width <= 0 {
		return []string{text}
	}

	rawLines := strings.Split(text, "\n")
	out := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		if raw == "" {
			out = append(out, "")
			continue
		}
		var line strings.Builder
		lineWidth := 0
		forEachDisplayCluster(raw, func(cluster displayCluster) bool {
			if cluster.width > 0 && lineWidth+cluster.width > width && lineWidth > 0 {
				out = append(out, line.String())
				line.Reset()
				lineWidth = 0
			}
			line.WriteString(cluster.text)
			lineWidth += cluster.width
			if lineWidth >= width {
				out = append(out, line.String())
				line.Reset()
				lineWidth = 0
			}
			return true
		})
		if line.Len() > 0 {
			out = append(out, line.String())
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func forEachDisplayCluster(text string, fn func(cluster displayCluster) bool) {
	for len(text) > 0 {
		clusterText, rest, width, _ := firstDisplayCluster(text)
		cluster := displayCluster{
			text:  clusterText,
			width: width,
			runes: utf8.RuneCountInString(clusterText),
		}
		if !fn(cluster) {
			return
		}
		text = rest
	}
}

func firstDisplayCluster(text string) (cluster, rest string, width, state int) {
	cluster, rest, width, state = uniseg.FirstGraphemeClusterInString(text, -1)
	if cluster == "" {
		r, size := utf8.DecodeRuneInString(text)
		if r == utf8.RuneError || size <= 0 {
			size = 1
		}
		cluster = text[:size]
		rest = text[size:]
		width = 1
	}
	if cluster == "\n" {
		width = 0
	} else if cluster == "\t" {
		width = displayTabWidth
	}
	return cluster, rest, width, state
}
