package tool

import (
	"fmt"
	"strings"
)

func ExplainApplyPatchFailure(err error) string {
	if err == nil {
		return ""
	}

	raw := strings.TrimSpace(err.Error())
	detail := strings.TrimSpace(strings.TrimPrefix(raw, "apply_patch: "))
	if detail == "" {
		detail = raw
	}

	problem := "the patch could not be applied"
	hints := []string{
		"Re-read the target file and rebuild the patch from the current content.",
		"Use exact apply_patch syntax: `*** Begin Patch`, file headers, `@@`, then lines prefixed with space, `-`, or `+`.",
	}

	switch {
	case strings.Contains(detail, "failed to locate hunk"):
		problem = "a patch hunk could not be located in the current file content"
		hints = []string{
			"Read the target file again before writing a new patch.",
			"Copy 2-3 exact unchanged lines around the edit as context lines prefixed with a single space.",
			"Keep deletions prefixed with `-` and additions prefixed with `+`.",
		}
	case strings.Contains(detail, "context mismatch"), strings.Contains(detail, "delete mismatch"):
		problem = "the patch hunk does not match the file's current lines"
		hints = []string{
			"Compare the `expected` and `got` lines shown below.",
			"Rebuild the hunk from the current file content instead of reusing stale context.",
			"Do not paraphrase unchanged lines; copy them exactly.",
		}
	case strings.Contains(detail, "missing *** Begin Patch"), strings.Contains(detail, "missing *** End Patch"),
		strings.Contains(detail, "unexpected line"), strings.Contains(detail, "expected @@ hunk"),
		strings.Contains(detail, "invalid hunk line"), strings.Contains(detail, "empty hunk"),
		strings.Contains(detail, "must start with '+'"):
		problem = "the patch text is malformed"
		hints = []string{
			"Keep the wrapper markers exactly: `*** Begin Patch` and `*** End Patch`.",
			"For updates, each hunk must start with `@@`.",
			"Inside a hunk, unchanged lines start with a space, deletions with `-`, and additions with `+`.",
			"Escape backslashes within the triple-quoted block.",
		}
	case strings.Contains(detail, "absolute path"), strings.Contains(detail, "escapes workspace root"), strings.Contains(detail, "empty file path"):
		problem = "the patch refers to an invalid file path"
		hints = []string{
			"Use workspace-relative paths only.",
			"Do not use absolute paths and do not escape the workspace root with `..`.",
		}
	case strings.Contains(detail, "already exists"):
		problem = "the patch tries to add a file that already exists"
		hints = []string{
			"Use `*** Update File:` if the file already exists.",
			"Only use `*** Add File:` for brand new files.",
		}
	case strings.Contains(detail, "no such file or directory"), strings.Contains(detail, "cannot find the file"):
		problem = "the patch targets a file that does not exist at the specified path"
		hints = []string{
			"Check the file path carefully.",
			"Use `*** Add File:` if you intended to create a new file.",
			"Read the directory or file first if you are unsure about the current path.",
		}
	case strings.Contains(detail, "unsupported text encoding"), strings.Contains(detail, "cannot be encoded back"):
		problem = "the target file uses a text encoding that requires encoding-aware patching"
		hints = []string{
			"Re-read the file and confirm its current encoding before retrying.",
			"Keep patch context lines exact after decoding; do not mix UTF-8 text with stale legacy-encoded content.",
			"If you introduced characters outside the file's original charset, replace them or convert the file encoding first.",
		}
	}

	var b strings.Builder
	b.WriteString("apply_patch failed\n\n")
	b.WriteString("Problem:\n")
	b.WriteString(problem)
	b.WriteString("\n\n")
	b.WriteString("Details:\n")
	b.WriteString(detail)
	if len(hints) > 0 {
		b.WriteString("\n\nHow to fix:\n")
		for _, hint := range hints {
			b.WriteString("- ")
			b.WriteString(hint)
			b.WriteByte('\n')
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

func ApplyPatchErrorSummary(err error) string {
	if err == nil {
		return "apply_patch failed"
	}
	lines := strings.Split(strings.TrimSpace(ExplainApplyPatchFailure(err)), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.EqualFold(line, "Problem:") || strings.EqualFold(line, "Details:") || strings.EqualFold(line, "How to fix:") {
			continue
		}
		if strings.EqualFold(line, "apply_patch failed") {
			continue
		}
		return fmt.Sprintf("apply_patch failed: %s", line)
	}
	return "apply_patch failed"
}
