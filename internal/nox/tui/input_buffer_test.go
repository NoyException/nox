package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nox/internal/nox/content"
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

func TestInputBufferInsertPaste_FilePathUsesAttachmentPlaceholder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chart.png")
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	buf := newInputBuffer()
	buf.InsertPaste(path)

	if !buf.HasAttachmentPlaceholder() {
		t.Fatal("expected attachment placeholder")
	}
	if got := buf.VisibleText(); got != "[Attached chart.png]" {
		t.Fatalf("visible=%q", got)
	}
	if got := buf.SubmitText(); got != path {
		t.Fatalf("submit=%q want raw path", got)
	}
}

func TestInputBufferDeleteBackward_AttachmentPlaceholderBecomesRawPathText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chart.png")
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	buf := newInputBuffer()
	buf.InsertPaste(path)

	if !buf.DeleteBackward() {
		t.Fatal("expected delete backward")
	}
	if got := buf.VisibleText(); got != path {
		t.Fatalf("visible=%q want raw path", got)
	}
	if buf.HasAttachmentPlaceholder() {
		t.Fatal("attachment placeholder should be gone")
	}
	if got := buf.Cursor(); got != len([]rune(path)) {
		t.Fatalf("cursor=%d want %d", got, len([]rune(path)))
	}
}

func TestInputBufferBuildParts_ImportsAttachmentInOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	buf := newInputBuffer()
	buf.InsertText("before ")
	buf.InsertPaste(path)
	buf.InsertText(" after")

	parts, refs, err := buf.BuildParts(func(rawPath string) (content.Part, string, error) {
		return content.FilePart("asset-spec", "application/pdf", "spec.pdf"), "@attachment-spec", nil
	})
	if err != nil {
		t.Fatalf("BuildParts: %v", err)
	}
	if len(parts) != 3 {
		t.Fatalf("parts=%d want 3", len(parts))
	}
	if parts[0].Type != content.PartTypeText || parts[0].Text != "before " {
		t.Fatalf("part0=%+v", parts[0])
	}
	if parts[1].Type != content.PartTypeFile || parts[1].AssetID != "asset-spec" {
		t.Fatalf("part1=%+v", parts[1])
	}
	if parts[2].Type != content.PartTypeText || parts[2].Text != " after" {
		t.Fatalf("part2=%+v", parts[2])
	}
	if len(refs) != 1 || refs[0] != "@attachment-spec" {
		t.Fatalf("refs=%v", refs)
	}
}
