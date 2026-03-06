package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/event"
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
	CmdLogEvent   CmdLogKind = "event"   // fallback/diagnostic (derived from events)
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
	// Level is used primarily for CmdLogRuntime. For other kinds it can stay 0.
	Level LogLevel
	Tid   task.TaskID // 0 means not task-bound
	Text  string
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

	prefix := "[gray]"
	// Default bullet.
	prefix = "[gray]·"
	switch e.Kind {
	case CmdLogInput:
		prefix = "[yellow]>"
	case CmdLogOK:
		prefix = "[green]✓"
	case CmdLogError:
		prefix = "[red]!"
	case CmdLogReply:
		prefix = "[cyan]<"
	case CmdLogHint:
		prefix = "[gray]·"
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
	default:
		prefix = "[gray]·"
	}

	// Note: tview dynamic colors use [color] tags.
	tid := "-"
	if e.Tid != 0 {
		tid = fmt.Sprintf("%d", e.Tid)
	}
	msg := strings.TrimRight(e.Text, "\n")
	if msg == "" {
		msg = "(empty)"
	}

	kind := string(e.Kind)
	if e.Kind == CmdLogRuntime {
		kind = "log/" + e.Level.String()
	}

	// Reuse the prior timestamp formatting.
	return fmt.Sprintf("%s%s[-] %s [gray]t=%s[-] %s", "[gray]"+ts.Format("15:04:05")+"[-] ", prefix, kind, tid, msg)
}

// EventToCmdLogEntries converts certain events into human-facing log entries.
// It focuses on what users care about: delivery, replies, failures.
func EventToCmdLogEntries(evt event.Event) []CmdLogEntry {
	tid := task.TaskID(0)
	if evt.TaskID != nil {
		tid = task.TaskID(*evt.TaskID)
	}

	switch evt.Type {
	case event.TypeSayDelivered:
		var p event.SayRequestedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		msg := strings.TrimSpace(p.Message)
		if msg == "" {
			msg = "(delivered)"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogReply, Tid: tid, Text: "SAY delivered: " + msg}}
	case event.TypeStatusUpdated:
		var p event.StatusUpdatedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		var parts []string
		for tid, st := range p.ChildStatus {
			parts = append(parts, tid+":"+string(st.State)+" "+strings.TrimSpace(st.Summary))
		}
		if len(parts) == 0 {
			parts = append(parts, "child status updated")
		}
		sort.Strings(parts)
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogHint, Tid: tid, Text: strings.Join(parts, "; ")}}
	case event.TypeLLMResponded:
		var p event.LLMRespondedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		text := strings.TrimSpace(p.Text)
		if text == "" {
			text = "(empty reply)"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogReply, Tid: tid, Text: text}}
	case event.TypeLLMFailed:
		var p event.LLMFailedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			reason = "llm failed"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	case event.TypeToolError:
		// ToolError doesn't have a dedicated payload type in model.go, but ToolFailed does.
		// We'll show a generic line to avoid brittle decoding.
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: "tool error"}}
	case event.TypeToolFailed:
		var p event.ToolFailedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			reason = "tool failed"
		}
		tool := strings.TrimSpace(p.Tool)
		if tool != "" {
			reason = tool + ": " + reason
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	case event.TypePermissionDenied:
		var p event.PermissionDeniedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			reason = "permission denied"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	case event.TypePatchRejected:
		var p event.PatchRejectedPayload
		_ = json.Unmarshal(evt.Payload, &p)
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			reason = "patch rejected"
		}
		return []CmdLogEntry{{TS: evt.TS, Kind: CmdLogError, Tid: tid, Text: reason}}
	default:
		return nil
	}
}
