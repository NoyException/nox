package tui

import (
	"strconv"
	"strings"

	"github.com/nox/internal/nox/textutil"
)

type sanitizedField struct {
	Name  string
	Stats textutil.TerminalControlStripStats
	Raw   string
	Clean string
}

func sanitizeDisplayText(text string) (string, textutil.TerminalControlStripStats) {
	return textutil.StripTerminalControl(text)
}

func sanitizeCmdLogEntry(entry CmdLogEntry) (CmdLogEntry, []sanitizedField) {
	fields := make([]sanitizedField, 0, 5)
	entry.Text, fields = sanitizeNamedTextField(entry.Text, "text", fields)
	entry.Body, fields = sanitizeNamedTextField(entry.Body, "body", fields)
	entry.Detail, fields = sanitizeNamedTextField(entry.Detail, "detail", fields)
	entry.Prompt, fields = sanitizeNamedTextField(entry.Prompt, "prompt", fields)
	entry.Reply, fields = sanitizeNamedTextField(entry.Reply, "reply", fields)
	return entry, fields
}

func sanitizeNamedTextField(value, name string, fields []sanitizedField) (string, []sanitizedField) {
	clean, stats := sanitizeDisplayText(value)
	if !stats.Changed() {
		return clean, fields
	}
	fields = append(fields, sanitizedField{
		Name:  strings.TrimSpace(name),
		Stats: stats,
		Raw:   value,
		Clean: clean,
	})
	return clean, fields
}

func sanitizeApprovalText(text string) string {
	clean, _ := sanitizeDisplayText(text)
	return clean
}

func sanitizePreviewText(text string) string {
	clean, _ := sanitizeDisplayText(text)
	return clean
}

func truncateDiagnosticPreview(text string) string {
	const max = 240
	if len(text) > max {
		text = text[:max] + "..."
	}
	return strconv.QuoteToASCII(text)
}
