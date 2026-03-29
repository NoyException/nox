package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/nox/internal/nox/session"
)

// cmdlog.go contains a tiny, UI-friendly log model.
// It's intentionally independent from tview so it's easy to test.

type CmdLogKind string

const (
	CmdLogHint      CmdLogKind = "hint"
	CmdLogInput     CmdLogKind = "input"
	CmdLogPending   CmdLogKind = "pending"
	CmdLogDelivered CmdLogKind = "delivered"
	CmdLogDiscarded CmdLogKind = "discarded"
	CmdLogAction    CmdLogKind = "action"
	CmdLogOK        CmdLogKind = "ok"
	CmdLogError     CmdLogKind = "error"
	CmdLogReply     CmdLogKind = "reply"
	CmdLogLLM       CmdLogKind = "llm"
	CmdLogRuntime   CmdLogKind = "runtime" // non-event, application/runtime logs
)

type LogLevel int

const (
	LogDebug LogLevel = iota
	LogInfo
	LogWarn
	LogError
)

func (l LogLevel) String() string {
	switch l {
	case LogDebug:
		return "debug"
	case LogInfo:
		return "info"
	case LogWarn:
		return "warn"
	case LogError:
		return "error"
	default:
		return "info"
	}
}

func ParseLogLevel(s string) (LogLevel, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "log-")
	s = strings.TrimPrefix(s, "level:")
	s = strings.TrimPrefix(s, "lvl:")
	s = strings.TrimSpace(s)
	switch s {
	case "", "info", "information":
		return LogInfo, nil
	case "debug", "dbg":
		return LogDebug, nil
	case "warn", "warning":
		return LogWarn, nil
	case "error", "err":
		return LogError, nil
	default:
		return LogInfo, fmt.Errorf("unknown log level: %q", s)
	}
}

type CmdLogEntry struct {
	TS   time.Time
	Kind CmdLogKind
	Key  string
	// Level is used primarily for CmdLogRuntime. For other kinds it can stay 0.
	Level     LogLevel
	SID       session.ID // 0 means not session-bound
	Text      string
	Discarded bool

	Body   string
	Detail string
	Prompt string
	Reply  string
}

type CmdLog struct {
	max int
	buf []CmdLogEntry
}

type CmdLogAppendResult struct {
	Index    int
	Replaced bool
	Evicted  bool
}

func NewCmdLog(max int) *CmdLog {
	if max <= 0 {
		max = 500
	}
	return &CmdLog{max: max}
}

func (l *CmdLog) Append(e CmdLogEntry) {
	l.AppendTracked(e)
}

func (l *CmdLog) AppendTracked(e CmdLogEntry) CmdLogAppendResult {
	if e.TS.IsZero() {
		e.TS = time.Now()
	}
	if key := strings.TrimSpace(e.Key); key != "" {
		for i := range l.buf {
			if strings.TrimSpace(l.buf[i].Key) == key {
				l.buf[i] = e
				return CmdLogAppendResult{Index: i, Replaced: true}
			}
		}
	}
	evicted := len(l.buf) >= l.max && l.max > 0
	l.buf = appendRing(l.buf, e, l.max)
	index := len(l.buf) - 1
	if evicted {
		index = len(l.buf) - 1
	}
	return CmdLogAppendResult{Index: index, Evicted: evicted}
}

func (l *CmdLog) Snapshot() []CmdLogEntry {
	out := make([]CmdLogEntry, len(l.buf))
	copy(out, l.buf)
	return out
}

func FormatCmdLogEntry(e CmdLogEntry) string {
	return strings.Join(FormatCmdLogEntryLines(e, 120), "\n")
}

func FormatCmdLogEntryLines(e CmdLogEntry, width int) []string {
	ts := e.TS
	if ts.IsZero() {
		ts = time.Now()
	}
	if width <= 0 {
		width = 120
	}

	prefix := "[gray]."
	switch e.Kind {
	case CmdLogInput:
		prefix = "[yellow]>"
	case CmdLogPending:
		prefix = "[gray]>"
	case CmdLogDelivered:
		prefix = "[cyan]>"
	case CmdLogDiscarded:
		prefix = "[gray]>"
	case CmdLogAction:
		prefix = "[yellow]A"
	case CmdLogOK:
		prefix = "[green]+"
	case CmdLogError:
		prefix = "[red]!"
	case CmdLogReply:
		prefix = "[cyan]<"
	case CmdLogHint:
		prefix = "[gray]."
	case CmdLogLLM:
		prefix = "[purple]L"
	case CmdLogRuntime:
		switch e.Level {
		case LogError:
			prefix = "[red]E"
		case LogWarn:
			prefix = "[yellow]W"
		case LogDebug:
			prefix = "[gray]D"
		default:
			prefix = "[white]I"
		}
	}

	sid := "-"
	if e.SID != 0 {
		sid = fmt.Sprintf("%d", e.SID)
	}

	kind := string(e.Kind)
	switch e.Kind {
	case CmdLogRuntime:
		kind = "log/" + e.Level.String()
	case CmdLogReply:
		kind = "chat"
	case CmdLogPending, CmdLogDelivered, CmdLogDiscarded:
		kind = string(e.Kind)
	}

	header := fmt.Sprintf("%s%s[-] %s [gray]s=%s[-] ", "[gray]"+ts.Format("15:04:05")+"[-] ", prefix, kind, sid)
	body := formatCmdLogBody(e)
	if body == "" {
		body = tuiEscape("(empty)")
	}
	return wrapTaggedBody(header, body, width)
}

func formatCmdLogBody(e CmdLogEntry) string {
	msg := strings.TrimRight(e.Text, "\n")
	if msg == "" {
		return ""
	}
	if e.Kind != CmdLogReply {
		switch e.Kind {
		case CmdLogDiscarded:
			return "[gray::s]" + tuiEscape(msg) + "[-:-:-]"
		case CmdLogPending:
			return tuiEscape(msg)
		case CmdLogDelivered:
			return tuiEscape(msg)
		}
		if e.Discarded {
			return "[gray::s]" + tuiEscape(msg) + "[-:-:-]"
		}
		return tuiEscape(msg)
	}
	switch {
	case strings.HasPrefix(msg, "Agent:"):
		body := strings.TrimSpace(strings.TrimPrefix(msg, "Agent:"))
		if body == "" {
			if e.Discarded {
				return "[gray]Agent:[-]"
			}
			return tuiEscape("Agent:")
		}
		if e.Discarded {
			return "[gray]" + tuiEscape("Agent (discarded): "+body) + "[-]"
		}
		return "[cyan::b]Agent:[-:-:-] " + renderMarkdownForTUIView(body)
	case strings.HasPrefix(msg, "User:"):
		if e.Discarded {
			body := strings.TrimSpace(strings.TrimPrefix(msg, "User:"))
			return "[gray]" + tuiEscape("User (discarded): "+body) + "[-]"
		}
		return tuiEscape(msg)
	default:
		if e.Discarded {
			return "[gray]" + tuiEscape(msg) + "[-]"
		}
		return renderMarkdownForTUIView(msg)
	}
}

func wrapTaggedBody(header, body string, width int) []string {
	if strings.TrimSpace(body) == "" {
		return []string{header + tuiEscape("(empty)")}
	}
	if width <= 0 {
		return []string{header + body}
	}
	headerWidth := taggedStringWidth(header)
	if headerWidth >= width-4 {
		return compactWrappedTaggedLines(wordWrapTagged(header+body, width))
	}

	indent := strings.Repeat(" ", headerWidth)
	bodyLines := strings.Split(body, "\n")
	out := make([]string, 0, len(bodyLines))
	for idx, raw := range bodyLines {
		line := raw
		if idx == 0 {
			wrapped := wrapTaggedLine(line, width-headerWidth)
			if len(wrapped) == 0 {
				out = append(out, header)
				continue
			}
			for i, chunk := range wrapped {
				if i == 0 {
					out = append(out, header+chunk)
				} else {
					out = append(out, indent+chunk)
				}
			}
			continue
		}
		if strings.TrimSpace(tuiUnescape(stripTUIViewTags(line))) == "" {
			out = append(out, indent)
			continue
		}
		wrapped := wrapTaggedLine(line, width-headerWidth)
		for _, chunk := range wrapped {
			out = append(out, indent+chunk)
		}
	}
	if len(out) == 0 {
		return []string{header}
	}
	return out
}

func wrapTaggedLine(line string, width int) []string {
	if width <= 0 {
		return []string{line}
	}
	return compactWrappedTaggedLines(carryTaggedStyleAcrossWrappedLines(wordWrapTagged(line, width)))
}

func compactWrappedTaggedLines(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if visuallyEmptyTaggedLine(line) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func visuallyEmptyTaggedLine(line string) bool {
	plain := tuiUnescape(stripTUIViewTags(line))
	return strings.TrimSpace(plain) == ""
}

func carryTaggedStyleAcrossWrappedLines(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	out := make([]string, 0, len(lines))
	activeTag := ""
	for _, line := range lines {
		if activeTag != "" && line != "" {
			line = activeTag + line
		}
		out = append(out, line)
		activeTag = trailingTUIViewTag(line)
	}
	return out
}

func trailingTUIViewTag(line string) string {
	active := ""
	for i := 0; i < len(line); i++ {
		if line[i] != '[' {
			continue
		}
		end := strings.IndexByte(line[i:], ']')
		if end <= 0 {
			continue
		}
		end += i
		tag := line[i : end+1]
		if isTUIViewResetTag(tag) {
			active = ""
		} else if isTUIViewStyleTag(tag) {
			active = tag
		}
		i = end
	}
	return active
}

func isTUIViewResetTag(tag string) bool {
	return tag == "[-]" || tag == "[-:-:-]"
}

func isTUIViewStyleTag(tag string) bool {
	if len(tag) < 3 || tag[0] != '[' || tag[len(tag)-1] != ']' {
		return false
	}
	body := tag[1 : len(tag)-1]
	return body != "" && body[0] != '-'
}
