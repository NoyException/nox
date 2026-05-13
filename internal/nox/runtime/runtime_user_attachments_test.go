package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nox/internal/nox/content"
)

func TestRuntimeImportSessionAttachment_TracksHiddenSessionReference(t *testing.T) {
	dir := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "attach", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	path := filepath.Join(dir, "spec.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	part, refName, err := rt.ImportSessionAttachment(context.Background(), sid, path)
	if err != nil {
		t.Fatalf("ImportSessionAttachment: %v", err)
	}
	if part.Type != content.PartTypeFile {
		t.Fatalf("part=%+v want file part", part)
	}
	if refName == "" {
		t.Fatal("expected hidden ref name")
	}
	entries, err := rt.MediaStore().ListSessionAssets(uint64(sid))
	if err != nil {
		t.Fatalf("ListSessionAssets: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("visible session assets=%v want none", entries)
	}
}
