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

func TestParseApplyPatchDocument_AllowsOuterWhitespace(t *testing.T) {
	doc, err := ParseApplyPatchDocument(`

*** Begin Patch
*** Add File: foo.txt
+hello
*** End Patch

    
`)
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	if len(doc.Ops) != 1 || doc.Ops[0].Kind != PatchOpAdd || doc.Ops[0].Path != "foo.txt" {
		t.Fatalf("doc=%#v", doc)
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
	if got := SummarizeApplyPatch(report); !strings.Contains(got, "apply_patch success: 3 files") {
		t.Fatalf("summary=%q", got)
	}
	if len(report.Pins) != 2 {
		t.Fatalf("pins=%#v", report.Pins)
	}
	if got := report.Pins[0]; got.Path != "foo.txt" || got.StartLine != 1 || got.LineCount != 2 {
		t.Fatalf("first pin=%#v", got)
	}
	if got := report.Pins[1]; got.Path != "dir/bar.txt" || got.StartLine != 1 || got.LineCount != 1 {
		t.Fatalf("second pin=%#v", got)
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

func TestApplyPatch_HunkFailureIncludesNearbyContext(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("intro\nalpha\nbeta\ngamma\nomega\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
 alpha
 beta
-delta
+theta
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	_, err = ApplyPatch(root, doc)
	if err == nil {
		t.Fatal("expected ApplyPatch to fail")
	}
	msg := err.Error()
	if !strings.Contains(msg, "failed to locate hunk 1") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "last matched: beta") || !strings.Contains(msg, "expected line: delta") {
		t.Fatalf("error=%q", msg)
	}
	if strings.Contains(msg, "expected context:") {
		t.Fatalf("expected compact expected-line format, got %q", msg)
	}
	if !strings.Contains(msg, "match failed at file line 4") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, " 2|alpha") || !strings.Contains(msg, ">3|beta") || !strings.Contains(msg, "!4|gamma") || !strings.Contains(msg, " 5|omega") {
		t.Fatalf("error=%q", msg)
	}
	if strings.Contains(msg, ">1|intro") {
		t.Fatalf("error=%q", msg)
	}
	info, ok := ApplyPatchFailureInfoFromError(err)
	if !ok {
		t.Fatalf("expected structured failure info, got err=%v", err)
	}
	if info.LastMatchPath != "foo.txt" || info.LastMatchLine != 3 {
		t.Fatalf("failure info=%+v, want path=foo.txt line=3", info)
	}
}

func TestApplyPatch_HunkFailureWithoutMatchedLinesSkipsNearbyPreview(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("intro\nalpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
-zeta
+theta
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	_, err = ApplyPatch(root, doc)
	if err == nil {
		t.Fatal("expected ApplyPatch to fail")
	}
	msg := err.Error()
	if !strings.Contains(msg, "failed to locate hunk 1") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "no lines in this hunk matched the current file content") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "last matched: (none)") || !strings.Contains(msg, "expected line: zeta") {
		t.Fatalf("error=%q", msg)
	}
	if strings.Contains(msg, "nearby lines:") {
		t.Fatalf("error=%q", msg)
	}
	if strings.Contains(msg, ">1|intro") {
		t.Fatalf("error=%q", msg)
	}
	info, ok := ApplyPatchFailureInfoFromError(err)
	if !ok {
		t.Fatalf("expected structured failure info, got err=%v", err)
	}
	if info.LastMatchPath != "foo.txt" || info.LastMatchLine != 0 {
		t.Fatalf("failure info=%+v, want path=foo.txt line=0", info)
	}
}

func TestParseApplyPatchDocument_SyntaxFailureIncludesPatchLine(t *testing.T) {
	_, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
hello
*** End Patch
`))
	if err == nil {
		t.Fatal("expected parse failure")
	}
	if !strings.Contains(err.Error(), "patch line 4") {
		t.Fatalf("error=%q", err.Error())
	}
	if !strings.Contains(err.Error(), "nearby patch lines:") || !strings.Contains(err.Error(), ">3|@@") || !strings.Contains(err.Error(), "!4|hello") {
		t.Fatalf("error=%q", err.Error())
	}
}

func TestApplyPatch_PartialFailureReportsPerFileResults(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "good.txt"), []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.txt"), []byte("intro\nomega\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: good.txt
@@
 alpha
-beta
+done
*** Update File: bad.txt
@@
-missing
+theta
*** End Patch
`))
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}

	report, err := ApplyPatch(root, doc)
	if err == nil {
		t.Fatal("expected aggregate error")
	}
	if len(report.Files) != 1 || report.Files[0] != "good.txt" {
		t.Fatalf("files=%v", report.Files)
	}
	if len(report.Results) != 2 {
		t.Fatalf("results=%#v", report.Results)
	}
	if !report.Results[0].Applied || report.Results[0].Err != "" {
		t.Fatalf("good result=%#v", report.Results[0])
	}
	if report.Results[1].Applied {
		t.Fatalf("bad result=%#v", report.Results[1])
	}
	if !strings.Contains(report.Results[1].Err, "failed to locate hunk") {
		t.Fatalf("bad result err=%q", report.Results[1].Err)
	}
}

func TestParseApplyPatchDocument_InvalidPatchReturnsTopLevelError(t *testing.T) {
	_, err := ParseApplyPatchDocument(`*** Update File: foo.txt
@@
-old
+new
*** End Patch`)
	if err == nil {
		t.Fatal("expected parse error")
	}
	if !strings.Contains(err.Error(), "missing *** Begin Patch") {
		t.Fatalf("err=%v", err)
	}
}

func TestExplainApplyPatchFailure_LocateHunkIncludesActionableHints(t *testing.T) {
	msg := ExplainApplyPatchFailure(assertStaticError("apply_patch: foo.txt: failed to locate hunk 1\nlast matched: (none)\nexpected line: old\nnearby lines:\n>1|new"))
	if !strings.Contains(msg, "Problem:\na patch hunk could not be located in the current file content") {
		t.Fatalf("msg=%q", msg)
	}
	if !strings.Contains(msg, "How to fix:") || !strings.Contains(msg, "Read the target file again") {
		t.Fatalf("msg=%q", msg)
	}
}

func TestExplainApplyPatchFailure_SyntaxIssueIncludesPatchGuidance(t *testing.T) {
	msg := ExplainApplyPatchFailure(assertStaticError("apply_patch: invalid hunk line at patch line 80\nnearby patch lines:\n 79|@@\n!80|hello\n 81|*** End Patch"))
	if !strings.Contains(msg, "Problem:\nthe patch text is malformed") {
		t.Fatalf("msg=%q", msg)
	}
	if !strings.Contains(msg, "*** Begin Patch") || !strings.Contains(msg, "each hunk must start with `@@`") {
		t.Fatalf("msg=%q", msg)
	}
	if !strings.Contains(msg, "nearby patch lines:") || !strings.Contains(msg, "!80|hello") {
		t.Fatalf("msg=%q", msg)
	}
}

func assertStaticError(msg string) error { return staticErr(msg) }

type staticErr string

func (e staticErr) Error() string { return string(e) }
