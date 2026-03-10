package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestCmdLog_RingBuffer(t *testing.T) {
	l := NewCmdLog(3)
	l.Append(CmdLogEntry{TS: time.Unix(1, 0), Kind: CmdLogHint, Text: "a"})
	l.Append(CmdLogEntry{TS: time.Unix(2, 0), Kind: CmdLogHint, Text: "b"})
	l.Append(CmdLogEntry{TS: time.Unix(3, 0), Kind: CmdLogHint, Text: "c"})
	l.Append(CmdLogEntry{TS: time.Unix(4, 0), Kind: CmdLogHint, Text: "d"})

	snap := l.Snapshot()
	if got, want := len(snap), 3; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if snap[0].Text != "b" || snap[1].Text != "c" || snap[2].Text != "d" {
		t.Fatalf("unexpected snapshot: %#v", snap)
	}
}

func TestEventToCmdLogEntries_LLMResponded(t *testing.T) {
	text := "hello world"
	evt := event.Event{
		TS:   time.Unix(10, 0),
		Type: event.TypeLLMResponded,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID: "r1",
			Provider:  "mock",
			Model:     "m",
			Text:      text,
		}),
	}

	entries := EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogReply {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogReply)
	}
	if entries[0].Text != text {
		t.Fatalf("text=%q want %q", entries[0].Text, text)
	}
}

func TestEventToCmdLogEntries_IrrelevantEvent(t *testing.T) {
	evt := event.Event{TS: time.Unix(10, 0), Type: event.TypeTaskCreated}
	entries := EventToCmdLogEntries(evt)
	if len(entries) != 0 {
		t.Fatalf("expected no entries, got %#v", entries)
	}
}

func TestEventToCmdLogEntries_StatusUpdatedUsesSpeechHint(t *testing.T) {
	tid := uint64(7)
	evt := event.Event{
		TS:     time.Unix(10, 0),
		Type:   event.TypeStatusUpdated,
		TaskID: &tid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.Status{State: llmreply.StateRequestDecision, Summary: "waiting", Speech: "need parent choice now"},
		}),
	}
	entries := EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogHint {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogHint)
	}
	if entries[0].Text != "request_decision need parent choice now" {
		t.Fatalf("text=%q", entries[0].Text)
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		in   string
		want LogLevel
		ok   bool
	}{
		{"debug", LogDebug, true},
		{"info", LogInfo, true},
		{"warn", LogWarn, true},
		{"error", LogError, true},
		{"", LogInfo, true},
		{"nope", LogInfo, false},
	}
	for _, c := range cases {
		got, err := ParseLogLevel(c.in)
		if c.ok && err != nil {
			t.Fatalf("ParseLogLevel(%q) unexpected err: %v", c.in, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("ParseLogLevel(%q) expected err", c.in)
		}
		if got != c.want {
			t.Fatalf("ParseLogLevel(%q)=%v want %v", c.in, got, c.want)
		}
	}
}

func TestFormatCmdLogEntry_RuntimeLevel(t *testing.T) {
	e := CmdLogEntry{TS: time.Unix(10, 0), Kind: CmdLogRuntime, Level: LogWarn, Text: "hello"}
	s := FormatCmdLogEntry(e)
	if want := "log/warn"; !contains(s, want) {
		t.Fatalf("expected %q in %q", want, s)
	}
}

func TestRuntimeLogWriter_BuffersInsteadOfAppendingDirectly(t *testing.T) {
	app := NewApp(nil, NewProjection(10, 10))
	w := app.RuntimeLogWriter(LogInfo)

	n, err := w.Write([]byte("hello runtime\n"))
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if n == 0 {
		t.Fatal("expected bytes written")
	}
	if got := len(app.cmdlog.Snapshot()); got == 0 {
		// help lines exist; keep going
	} else {
		last := app.cmdlog.Snapshot()[got-1]
		if strings.Contains(last.Text, "hello runtime") {
			t.Fatalf("runtime log should not append directly to cmdlog; got last=%q", last.Text)
		}
	}

	entries := app.runtimeLog.Drain()
	if len(entries) != 1 {
		t.Fatalf("drain len=%d want 1", len(entries))
	}
	if entries[0].Text != "hello runtime" {
		t.Fatalf("entry text=%q want %q", entries[0].Text, "hello runtime")
	}
	if entries[0].Kind != CmdLogRuntime {
		t.Fatalf("entry kind=%s want %s", entries[0].Kind, CmdLogRuntime)
	}
}

func TestRuntimeLogBuffer_DrainOrder(t *testing.T) {
	buf := newRuntimeLogBuffer(10)
	buf.Append(CmdLogEntry{TS: time.Unix(1, 0), Kind: CmdLogRuntime, Text: "a"})
	buf.Append(CmdLogEntry{TS: time.Unix(2, 0), Kind: CmdLogRuntime, Text: "b"})

	entries := buf.Drain()
	if len(entries) != 2 {
		t.Fatalf("len=%d want 2", len(entries))
	}
	if entries[0].Text != "a" || entries[1].Text != "b" {
		t.Fatalf("unexpected drain order: %#v", entries)
	}
	if got := len(buf.Drain()); got != 0 {
		t.Fatalf("expected empty after drain, got %d", got)
	}
}

func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}
