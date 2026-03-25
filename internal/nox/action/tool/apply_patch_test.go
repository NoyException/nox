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

func TestApplyPatch_UpdateMatchesLeadingTabAgainstFourSpacesInContext(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "demo.go")
	original := "func main() {\n\tfmt.Println(\"old\")\n}\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	doc := strings.TrimSpace(`
*** Begin Patch
*** Update File: demo.go
@@
-    fmt.Println("old")
+    fmt.Println("new")
*** End Patch
`)

	parsed, err := ParseApplyPatchDocument(doc)
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	report, err := ApplyPatch(root, parsed)
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}
	if len(report.Results) != 1 || report.Results[0].Err != "" {
		t.Fatalf("report=%+v", report)
	}
	gotBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got := string(gotBytes); got != "func main() {\n    fmt.Println(\"new\")\n}\n" {
		t.Fatalf("patched file = %q", got)
	}
}

func TestApplyPatch_UpdateMatchesFourSpacesAgainstLeadingTabInContext(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "demo.go")
	original := "func main() {\n    fmt.Println(\"old\")\n}\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	doc := strings.TrimSpace(`
*** Begin Patch
*** Update File: demo.go
@@
-	fmt.Println("old")
+	fmt.Println("new")
*** End Patch
`)

	parsed, err := ParseApplyPatchDocument(doc)
	if err != nil {
		t.Fatalf("ParseApplyPatchDocument: %v", err)
	}
	report, err := ApplyPatch(root, parsed)
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}
	if len(report.Results) != 1 || report.Results[0].Err != "" {
		t.Fatalf("report=%+v", report)
	}
	gotBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got := string(gotBytes); got != "func main() {\n\tfmt.Println(\"new\")\n}\n" {
		t.Fatalf("patched file = %q", got)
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
	if !strings.Contains(msg, "Patch failed: foo.txt") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "Hunk 1: failed") || !strings.Contains(msg, "Reason: failed to locate complete hunk after partial anchor match") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "Last matched anchor at file line 3") || !strings.Contains(msg, "Next expected anchor:\n    delta") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, " 2|alpha") || !strings.Contains(msg, ">3|beta") || !strings.Contains(msg, "!4|gamma") || !strings.Contains(msg, " 5|omega") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "All hunks were checked against the same original file snapshot.") {
		t.Fatalf("error=%q", msg)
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
	if !strings.Contains(msg, "Hunk 1: failed") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "Reason: no anchor lines matched") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "Next expected anchor:\n    zeta") {
		t.Fatalf("error=%q", msg)
	}
	if strings.Contains(msg, "Nearby lines:") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "You MUST re-read the exact current text around the failed hunk and verify whether the intended change is still needed before retrying. Do not retry from memory.") {
		t.Fatalf("error=%q", msg)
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
	if report.Results[0].Err != "" {
		t.Fatalf("good result=%#v", report.Results[0])
	}
	if !strings.Contains(report.Results[1].Err, "Patch failed: bad.txt") {
		t.Fatalf("bad result err=%q", report.Results[1].Err)
	}
}

func TestApplyPatch_HunkFailureStillReportsLaterHunkChecks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("alpha\nbeta\ngamma\ndelta\nepsilon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
-missing
+theta
@@
 gamma
-delta
+DELTA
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
	if !strings.Contains(msg, "Hunk 1: failed") {
		t.Fatalf("error=%q", msg)
	}
	if !strings.Contains(msg, "Hunk 2: matched") {
		t.Fatalf("expected later hunk result in error, got %q", msg)
	}
}

func TestApplyPatch_HunkFailureReportsMultipleFailedHunks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("alpha\nbeta\ngamma\ndelta\nepsilon\nzeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := ParseApplyPatchDocument(strings.TrimSpace(`
*** Begin Patch
*** Update File: foo.txt
@@
-missing-one
+theta
@@
 gamma
-missing-two
+DELTA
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
	if !strings.Contains(msg, "Hunk 1: failed") {
		t.Fatalf("expected first failed hunk in error, got %q", msg)
	}
	if !strings.Contains(msg, "Hunk 2: failed") {
		t.Fatalf("expected second failed hunk in error, got %q", msg)
	}
	if !strings.Contains(msg, "missing-one") || !strings.Contains(msg, "missing-two") {
		t.Fatalf("expected both failed anchors in error, got %q", msg)
	}
	if strings.Contains(msg, "Remaining unmatched anchor lines:") {
		t.Fatalf("did not expect unmatched-anchor count in error, got %q", msg)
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
