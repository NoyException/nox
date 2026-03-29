package tui

import (
	"strings"
	"testing"
)

func TestInputBufferInsertPaste_SmallPasteKeepsRealText(t *testing.T) {
	buf := newInputBuffer()
	buf.InsertPaste("hello\nworld")

	if got := buf.VisibleText(); got != "hello\nworld" {
		t.Fatalf("visible=%q want real text", got)
	}
	if got := buf.SubmitText(); got != "hello\nworld" {
		t.Fatalf("submit=%q want real text", got)
	}
}

func TestInputBufferInsertPaste_LargePasteUsesPlaceholderButPreservesSubmitText(t *testing.T) {
	buf := newInputBuffer()
	large := strings.Repeat("a", largePasteThreshold+1)
	buf.InsertPaste(large)

	if got := buf.VisibleText(); got != "[Pasted 501 runes]" {
		t.Fatalf("visible=%q", got)
	}
	if got := buf.SubmitText(); got != large {
		t.Fatalf("submit text mismatch")
	}
}

func TestInputBufferDeleteBackward_RemovesWholePlaceholder(t *testing.T) {
	buf := newInputBuffer()
	buf.InsertText("A")
	buf.InsertPaste(strings.Repeat("b", largePasteThreshold+1))
	buf.InsertText("C")

	if !buf.DeleteBackward() {
		t.Fatal("expected delete backward to remove trailing text")
	}
	if got := buf.VisibleText(); got != "A[Pasted 501 runes]" {
		t.Fatalf("visible after deleting C=%q", got)
	}
	if !buf.DeleteBackward() {
		t.Fatal("expected delete backward to remove placeholder")
	}
	if got := buf.VisibleText(); got != "A" {
		t.Fatalf("visible after deleting placeholder=%q", got)
	}
}

func TestInputBufferDeleteForward_RemovesWholePlaceholder(t *testing.T) {
	buf := newInputBuffer()
	buf.InsertPaste(strings.Repeat("x", largePasteThreshold+1))
	buf.InsertText("Z")
	buf.cursor = 0

	if !buf.DeleteForward() {
		t.Fatal("expected delete forward")
	}
	if got := buf.VisibleText(); got != "Z" {
		t.Fatalf("visible=%q want Z", got)
	}
}
