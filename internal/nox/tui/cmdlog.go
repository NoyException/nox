package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/nox/internal/nox/task"
)

// cmdlog.go contains a tiny, UI-friendly log model.
// It's intentionally independent from tview so it's easy to test.

type CmdLogKind string

const (
	CmdLogHint    CmdLogKind = "hint"
	CmdLogInput   CmdLogKind = "input"
	CmdLogOK      CmdLogKind = "ok"
	CmdLogError   CmdLogKind = "error"
	CmdLogReply   CmdLogKind = "reply"
	CmdLogLLM     CmdLogKind = "llm"
	CmdLogRuntime CmdLogKind = "runtime" // non-event, application/runtime logs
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
	Level LogLevel
	Tid   task.TaskID // 0 means not task-bound
	Text  string

	Detail string
	Prompt string
	Reply  string
}

type CmdLog struct {
	max int
	buf []CmdLogEntry
}

func NewCmdLog(max int) *CmdLog {
	if max <= 0 {
		max = 500
	}
	return &CmdLog{max: max}
}

func (l *CmdLog) Append(e CmdLogEntry) {
	if e.TS.IsZero() {
		e.TS = time.Now()
	}
	if key := strings.TrimSpace(e.Key); key != "" {
		for i := range l.buf {
			if strings.TrimSpace(l.buf[i].Key) == key {
				l.buf[i] = e
				return
			}
		}
	}
	l.buf = appendRing(l.buf, e, l.max)
}

func (l *CmdLog) Snapshot() []CmdLogEntry {
	out := make([]CmdLogEntry, len(l.buf))
	copy(out, l.buf)
	return out
}

func FormatCmdLogEntry(e CmdLogEntry) string {
	ts := e.TS
	if ts.IsZero() {
		ts = time.Now()
	}

	prefix := "[gray]."
	switch e.Kind {
	case CmdLogInput:
		prefix = "[yellow]>"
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

	tid := "-"
	if e.Tid != 0 {
		tid = fmt.Sprintf("%d", e.Tid)
	}
	msg := strings.TrimRight(e.Text, "\n")
	if msg == "" {
		msg = "(empty)"
	}

	kind := string(e.Kind)
	switch e.Kind {
	case CmdLogRuntime:
		kind = "log/" + e.Level.String()
	case CmdLogReply:
		kind = "chat"
	}

	return fmt.Sprintf("%s%s[-] %s [gray]t=%s[-] %s", "[gray]"+ts.Format("15:04:05")+"[-] ", prefix, kind, tid, msg)
}
