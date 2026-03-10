package tool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseApplyPatchDocument(t *testing.T) {
	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
*** Add File: bar.txt
+hello
*** Delete File: baz.txt
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	if len(doc.Ops) != 3 {
		t.Fatalf("ops=%d", len(doc.Ops))
	}
	if got := doc.TargetPaths(); len(got) != 3 {
		t.Fatalf("target paths=%v", got)
	}
}

func TestApplyPatch_UpdateAddDelete(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("old\nkeep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "baz.txt"), []byte("remove\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
-old
+new
 keep
*** Add File: dir/bar.txt
+hello
*** Delete File: baz.txt
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	report, err := ApplyPatch(root, doc)
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}
	if got := SummarizeApplyPatch(report); !strings.Contains(got, "apply_patch 3 files") {
		t.Fatalf("summary=%q", got)
	}
	data, err := os.ReadFile(filepath.Join(root, "foo.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new\nkeep\n" {
		t.Fatalf("foo.txt=%q", string(data))
	}
	data, err = os.ReadFile(filepath.Join(root, "dir", "bar.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello\n" {
		t.Fatalf("bar.txt=%q", string(data))
	}
	if _, err := os.Stat(filepath.Join(root, "baz.txt")); !os.IsNotExist(err) {
		t.Fatalf("baz.txt should be deleted, err=%v", err)
	}
}

func TestApplyPatch_MoveFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "old.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: old.txt
*** Move to: new.txt
@@
 alpha
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	if _, err := ApplyPatch(root, doc); err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("old.txt should be removed, err=%v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "new.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "alpha\n" {
		t.Fatalf("new.txt=%q", string(data))
	}
}
