package tui

import (
	"strings"
	"testing"
)

func TestSanitizeCmdLogEntry_StripsTerminalControlSequences(t *testing.T) {
	entry, fields := sanitizeCmdLogEntry(CmdLogEntry{
		Text:   "hello\x1b[31mworld\x1b[0m",
		Detail: "detail\x1b]0;title\x07",
		Reply:  "ok\x00done",
	})
	if len(fields) != 3 {
		t.Fatalf("fields = %d, want 3", len(fields))
	}
	if strings.ContainsRune(entry.Text, '\x1b') || strings.ContainsRune(entry.Detail, '\x1b') || strings.ContainsRune(entry.Reply, '\x00') {
		t.Fatalf("sanitized entry still contains control bytes: %+v", entry)
	}
	if entry.Text != "helloworld" {
		t.Fatalf("text = %q, want %q", entry.Text, "helloworld")
	}
	if entry.Detail != "detail" {
		t.Fatalf("detail = %q, want %q", entry.Detail, "detail")
	}
	if entry.Reply != "okdone" {
		t.Fatalf("reply = %q, want %q", entry.Reply, "okdone")
	}
}

func TestSanitizeCmdLogEntry_PreservesChineseText(t *testing.T) {
	entry, fields := sanitizeCmdLogEntry(CmdLogEntry{
		Text:   "用户输入中文",
		Detail: "调试信息",
	})
	if len(fields) != 0 {
		t.Fatalf("fields = %d, want 0", len(fields))
	}
	if entry.Text != "用户输入中文" || entry.Detail != "调试信息" {
		t.Fatalf("sanitized entry changed unicode text: %+v", entry)
	}
}
