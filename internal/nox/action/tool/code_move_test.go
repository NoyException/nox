package tool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodeMoveApprovalWithinWorkspaceSkipsApproval(t *testing.T) {
	root := t.TempDir()
	move := NewCodeMoveForRuntime()
	approval := move.ApprovalFor("move", map[string]any{
		"from_path":                   "a.txt",
		"to_path":                     "dir/b.txt",
		codeMoveWorkspaceRootInputKey: root,
	}, nil)
	if approval.Required {
		t.Fatalf("expected no approval, got %+v", approval)
	}
}

func TestCodeMoveApprovalOutsideWorkspaceRequiresApproval(t *testing.T) {
	root := t.TempDir()
	move := NewCodeMoveForRuntime()
	outside := filepath.Join(filepath.Dir(root), "outside.txt")
	approval := move.ApprovalFor("move", map[string]any{
		"from_path":                   "a.txt",
		"to_path":                     outside,
		codeMoveWorkspaceRootInputKey: root,
	}, nil)
	if !approval.Required {
		t.Fatalf("expected approval, got %+v", approval)
	}
	if !strings.Contains(approval.Reason, "workspace boundary") {
		t.Fatalf("reason=%q", approval.Reason)
	}
}

func TestCodeMoveRunRenamesFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "old.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	move := NewCodeMoveForRuntime()
	res, err := move.Run(context.Background(), Request{
		ID:   "1",
		Name: "code_move",
		Input: map[string]any{
			"from_path":                   "old.txt",
			"to_path":                     "nested/new.txt",
			codeMoveWorkspaceRootInputKey: root,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok result, got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "nested", "new.txt")); err != nil {
		t.Fatalf("stat moved file: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("expected source removed, err=%v", err)
	}
}

func TestCodeMoveRunRejectsExistingDestinationFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "old.txt")
	dst := filepath.Join(root, "nested", "new.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	move := NewCodeMoveForRuntime()
	res, err := move.Run(context.Background(), Request{
		ID:   "1",
		Name: "code_move",
		Input: map[string]any{
			"from_path":                   "old.txt",
			"to_path":                     "nested/new.txt",
			codeMoveWorkspaceRootInputKey: root,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatalf("expected non-ok result, got %+v", res)
	}
	if !strings.Contains(res.Error, "destination already exists") {
		t.Fatalf("error=%q", res.Error)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected source to remain after rejected move: %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("ReadFile(dst): %v", err)
	}
	if string(data) != "existing" {
		t.Fatalf("destination content = %q, want existing", string(data))
	}
}

func TestCodeMoveRunRejectsExistingDestinationDirectory(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "old.txt")
	dstDir := filepath.Join(root, "nested", "existing-dir")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}

	move := NewCodeMoveForRuntime()
	res, err := move.Run(context.Background(), Request{
		ID:   "1",
		Name: "code_move",
		Input: map[string]any{
			"from_path":                   "old.txt",
			"to_path":                     "nested/existing-dir",
			codeMoveWorkspaceRootInputKey: root,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatalf("expected non-ok result, got %+v", res)
	}
	if !strings.Contains(res.Error, "destination directory already exists") {
		t.Fatalf("error=%q", res.Error)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("expected source to remain after rejected move: %v", err)
	}
}
