package textutil

import (
	"strings"
	"testing"
)

func TestStripTerminalControl_RemovesANSIAndOSC(t *testing.T) {
	raw := "ok\x1b[31mFAIL\x1b[0m\x1b]0;title\x07done"
	clean, stats := StripTerminalControl(raw)
	if clean != "okFAILdone" {
		t.Fatalf("clean = %q, want %q", clean, "okFAILdone")
	}
	if !stats.Changed() {
		t.Fatalf("expected sanitization stats to report changes")
	}
	if stats.RemovedSequences < 3 {
		t.Fatalf("removed_sequences = %d, want at least 3", stats.RemovedSequences)
	}
}

func TestStripTerminalControl_NormalizesCarriageReturnAndControls(t *testing.T) {
	raw := "a\rb\x00c\t\x1f\n"
	clean, stats := StripTerminalControl(raw)
	if clean != "a\nbc\t\n" {
		t.Fatalf("clean = %q, want %q", clean, "a\nbc\t\n")
	}
	if !stats.Changed() {
		t.Fatalf("expected sanitization stats to report changes")
	}
}

func TestStripTerminalControl_PreservesPlainText(t *testing.T) {
	raw := "plain text\nsecond line"
	clean, stats := StripTerminalControl(raw)
	if clean != raw {
		t.Fatalf("clean = %q, want %q", clean, raw)
	}
	if stats.Changed() {
		t.Fatalf("did not expect sanitization stats for plain text: %+v", stats)
	}
	if strings.ContainsRune(clean, '\x1b') {
		t.Fatalf("clean still contains escape byte")
	}
}

func TestStripTerminalControl_PreservesUnicodeText(t *testing.T) {
	raw := "用户输入中文，term.exec 结果正常"
	clean, stats := StripTerminalControl(raw)
	if clean != raw {
		t.Fatalf("clean = %q, want %q", clean, raw)
	}
	if stats.Changed() {
		t.Fatalf("did not expect sanitization stats for unicode text: %+v", stats)
	}
}
