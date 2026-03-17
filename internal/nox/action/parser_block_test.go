package action

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseFieldMap_LiteralAndRepeatedFields(t *testing.T) {
	fields, err := parseFieldMap("content: |\n|line 1\n|line 2\nscope_path: internal\nscope_path: cmd\n")
	if err != nil {
		t.Fatalf("parseFieldMap: %v", err)
	}
	if got := repeatedFields(fields, "scope_path"); !reflect.DeepEqual(got, []string{"internal", "cmd"}) {
		t.Fatalf("scope_path=%#v", got)
	}
	value, ok, err := singleField(fields, "content")
	if err != nil {
		t.Fatalf("singleField(content): %v", err)
	}
	if !ok || value != "line 1\nline 2" {
		t.Fatalf("content=%q ok=%v", value, ok)
	}
}

func TestParseFieldMap_LiteralBlockPreservesBlankLinesAndLeadingSpacesAfterPipe(t *testing.T) {
	fields, err := parseFieldMap("content: |\n|line 1\n|\n|  indented\n")
	if err != nil {
		t.Fatalf("parseFieldMap: %v", err)
	}
	value, ok, err := singleField(fields, "content")
	if err != nil {
		t.Fatalf("singleField(content): %v", err)
	}
	if !ok || value != "line 1\n\n  indented" {
		t.Fatalf("content=%q ok=%v", value, ok)
	}
}

func TestParseActionBlock_TerminalFieldSyntax(t *testing.T) {
	act, err := ParseActionBlock("terminal", "terminal_type: powershell.exe\ncontent: |\n|go test ./...\n|echo done\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindTerminal || act.Terminal == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if act.Terminal.TerminalType != "powershell.exe" {
		t.Fatalf("terminal_type=%q", act.Terminal.TerminalType)
	}
	if act.Terminal.Content != "go test ./...\necho done" {
		t.Fatalf("content=%q", act.Terminal.Content)
	}
}

func TestParseActionBlock_FilesystemFieldSyntax(t *testing.T) {
	act, err := ParseActionBlock("filesystem", "method: read_range\npath: go.mod\nstart_line: 1\nline_count: 20\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindFilesystem || act.Filesystem == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if act.Filesystem.Method != "read_range" || act.Filesystem.Path != "go.mod" {
		t.Fatalf("filesystem payload=%#v", act.Filesystem)
	}
	if act.Filesystem.StartLine != 1 || act.Filesystem.LineCount != 20 {
		t.Fatalf("filesystem range=%#v", act.Filesystem)
	}
	if !reflect.DeepEqual(act.Filesystem.Paths, []string{"go.mod"}) {
		t.Fatalf("paths=%#v", act.Filesystem.Paths)
	}
}

func TestParseActionBlock_FilesystemSearchSupportsRepeatableContent(t *testing.T) {
	act, err := ParseActionBlock("filesystem", "method: search\npath: .\npath: runs/output.log\nrecurse: true\nexclude: build\nexclude: ./runs/tmp\ncontent: needle\ncontent: fallback\ncontent_regex: Action[A-Za-z_ ]+\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindFilesystem || act.Filesystem == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if act.Filesystem.Recurse == nil || !*act.Filesystem.Recurse {
		t.Fatalf("recurse=%v", act.Filesystem.Recurse)
	}
	if !reflect.DeepEqual(act.Filesystem.Contents, []string{"needle", "fallback"}) {
		t.Fatalf("contents=%#v", act.Filesystem.Contents)
	}
	if !reflect.DeepEqual(act.Filesystem.ContentRegexes, []string{`Action[A-Za-z_ ]+`}) {
		t.Fatalf("content_regexes=%#v", act.Filesystem.ContentRegexes)
	}
	if !reflect.DeepEqual(act.Filesystem.Paths, []string{".", "runs/output.log"}) {
		t.Fatalf("paths=%#v", act.Filesystem.Paths)
	}
	if !reflect.DeepEqual(act.Filesystem.Excludes, []string{"build", "./runs/tmp"}) {
		t.Fatalf("excludes=%#v", act.Filesystem.Excludes)
	}
}

func TestParseActionBlock_FilesystemSearchRequiresContentOrRegex(t *testing.T) {
	_, err := ParseActionBlock("filesystem", "method: search\npath: .\n")
	if err == nil || !strings.Contains(err.Error(), "at least one content or content_regex") {
		t.Fatalf("err=%v", err)
	}
}

func TestParseActionBlock_TaskPatchFieldSyntax(t *testing.T) {
	act, err := ParseActionBlock("task", ""+
		"method: patch\n"+
		"task_id: 123\n"+
		"summary: update prompt\n"+
		"deps: 7, 8\n"+
		"scope_path: internal/nox/agent\n"+
		"scope_perms: rw\n"+
		"scope_network: deny\n"+
		"note: migrate prompt examples\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindTask || act.Task == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if act.Task.TaskID != 123 {
		t.Fatalf("task_id=%d", act.Task.TaskID)
	}
	if act.Task.Method != "patch" || act.Task.Summary != "update prompt" {
		t.Fatalf("task payload=%#v", act.Task)
	}
	if !reflect.DeepEqual(act.Task.Deps, []uint64{7, 8}) {
		t.Fatalf("deps=%#v", act.Task.Deps)
	}
	scope, ok := act.Task.Scope.(map[string]any)
	if !ok {
		t.Fatalf("scope=%#v", act.Task.Scope)
	}
	if paths, ok := scope["paths"].([]string); !ok || !reflect.DeepEqual(paths, []string{"internal/nox/agent"}) {
		t.Fatalf("scope.paths=%#v", scope["paths"])
	}
	if got := act.Task.Notes; !reflect.DeepEqual(got, []string{"migrate prompt examples"}) {
		t.Fatalf("notes=%#v", got)
	}
}

func TestParseActionBlock_ApplyPatchFieldSyntax(t *testing.T) {
	act, err := ParseActionBlock("apply_patch", ""+
		"content: |\n"+
		"|*** Begin Patch\n"+
		"|*** Update File: foo.txt\n"+
		"|@@\n"+
		"|-old\n"+
		"|+new\n"+
		"|*** End Patch\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindApplyPatch || act.ApplyPatch == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if got := act.ApplyPatch.Content; !reflect.DeepEqual(got, "*** Begin Patch\n*** Update File: foo.txt\n@@\n-old\n+new\n*** End Patch") {
		t.Fatalf("content=%q", got)
	}
}

func TestParseActionBlock_TaskAddChildRefFieldSyntax(t *testing.T) {
	act, err := ParseActionBlock("task", ""+
		"method: add_child\n"+
		"ref: config_loader\n"+
		"summary: implement config loading\n"+
		"dep_refs: parser, validator, writer\n"+
		"note: split from parent\n"+
		"splittable: false\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindTask || act.Task == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if act.Task.Method != "add_child" {
		t.Fatalf("method=%q", act.Task.Method)
	}
	if act.Task.Ref != "config_loader" {
		t.Fatalf("ref=%q", act.Task.Ref)
	}
	if got := act.Task.DepRefs; !reflect.DeepEqual(got, []string{"parser", "validator", "writer"}) {
		t.Fatalf("dep_refs=%#v", got)
	}
	if got := act.Task.Notes; !reflect.DeepEqual(got, []string{"split from parent"}) {
		t.Fatalf("notes=%#v", got)
	}
	if act.Task.Splittable == nil || *act.Task.Splittable {
		t.Fatalf("splittable=%#v", act.Task.Splittable)
	}
}

func TestParseActionBlock_DurableFieldSyntax(t *testing.T) {
	act, err := ParseActionBlock("durable", ""+
		"method: accept_decision\n"+
		"text: keep only durable deltas in compressed history\n"+
		"basis: avoids redundant durable snapshots\n")
	if err != nil {
		t.Fatalf("ParseActionBlock: %v", err)
	}
	if act.Kind != KindDurable || act.Durable == nil {
		t.Fatalf("unexpected action: %#v", act)
	}
	if act.Durable.Method != DurableMethodAcceptDecision {
		t.Fatalf("method=%q", act.Durable.Method)
	}
	if act.Durable.Text != "keep only durable deltas in compressed history" {
		t.Fatalf("text=%q", act.Durable.Text)
	}
	if act.Durable.Basis != "avoids redundant durable snapshots" {
		t.Fatalf("basis=%q", act.Durable.Basis)
	}
}

func TestParseActionBlock_RejectsLegacyJSONSyntax(t *testing.T) {
	_, err := ParseActionBlock("filesystem", `{"method":"list","path":"."}`)
	if err == nil {
		t.Fatal("expected legacy JSON syntax to be rejected")
	}
}

func TestParseActionBlock_RejectsIndentedLiteralBlocks(t *testing.T) {
	_, err := ParseActionBlock("terminal", "terminal_type: powershell.exe\ncontent: |\n  go test ./...\n  echo done\n")
	if err == nil || !strings.Contains(err.Error(), "invalid literal block line") {
		t.Fatalf("err=%v", err)
	}
}
