package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
)

func TestApplyPinnedSnapshotPatchAndRefreshLifecycle(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lc := &LocalContext{}
	if !applyPinnedSnapshotPatch(lc, event.PinnedSnapshotPatchedPayload{
		ActionID:     11,
		Operation:    "pin",
		Path:         "sample.txt",
		ResolvedPath: path,
		StartLine:    1,
		LineCount:    2,
	}) {
		t.Fatal("expected pin patch to apply")
	}

	key := pinnedSnapshotRenderKey(path, "sample.txt")
	snap := lc.ActionSnapshots[key]
	lines := pinnedTestLineSlice(snap.Output["lines"])
	if len(lines) != 2 {
		t.Fatalf("initial pinned lines = %#v", lines)
	}
	for _, line := range lines {
		if got, _ := line["hash"].(string); got != "" {
			t.Fatalf("newly pinned line should start with empty hash, got %#v", line)
		}
	}

	refreshPinnedFileSnapshots(lc)
	snap = lc.ActionSnapshots[key]
	lines = pinnedTestLineSlice(snap.Output["lines"])
	if len(lines) != 2 {
		t.Fatalf("refreshed pinned lines = %#v", lines)
	}
	for _, line := range lines {
		if got, _ := line["hash"].(string); got == "" {
			t.Fatalf("refresh should materialize hashes, got %#v", line)
		}
	}

	if err := os.WriteFile(path, []byte("line1\nline2 changed\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	refreshPinnedFileSnapshots(lc)

	snap = lc.ActionSnapshots[key]
	lines = pinnedTestLineSlice(snap.Output["lines"])
	if len(lines) != 1 {
		t.Fatalf("mismatched pinned line should be pruned, got %#v", lines)
	}
	if got := pinnedTestLineNo(lines[0]["line"]); got != 1 {
		t.Fatalf("remaining pinned line=%#v, want line 1", lines[0])
	}

	removePinnedSnapshotsByKey(lc, map[string]struct{}{key: struct{}{}})
	if len(lc.ActionSnapshots) != 0 {
		t.Fatalf("expected pinned snapshot to disappear after cancel removal, got %#v", lc.ActionSnapshots)
	}
}

func TestApplyPinnedSnapshotPatch_SecondPinAddsNewLinesWithEmptyHashes(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\nline3\nline4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lc := &LocalContext{}
	_ = applyPinnedSnapshotPatch(lc, event.PinnedSnapshotPatchedPayload{
		ActionID:     12,
		Operation:    "pin",
		Path:         "sample.txt",
		ResolvedPath: path,
		StartLine:    1,
		LineCount:    1,
	})
	refreshPinnedFileSnapshots(lc)

	_ = applyPinnedSnapshotPatch(lc, event.PinnedSnapshotPatchedPayload{
		ActionID:     13,
		Operation:    "pin",
		Path:         "sample.txt",
		ResolvedPath: path,
		StartLine:    3,
		LineCount:    2,
	})

	key := pinnedSnapshotRenderKey(path, "sample.txt")
	lines := pinnedTestLineSlice(lc.ActionSnapshots[key].Output["lines"])
	if len(lines) != 3 {
		t.Fatalf("merged pinned lines = %#v", lines)
	}
	if got, _ := lines[0]["hash"].(string); got == "" {
		t.Fatalf("previously refreshed line should keep hash, got %#v", lines[0])
	}
	for _, idx := range []int{1, 2} {
		if got, _ := lines[idx]["hash"].(string); got != "" {
			t.Fatalf("newly added pinned line should start unhashed, got %#v", lines[idx])
		}
	}
}

func pinnedTestLineSlice(v any) []map[string]any {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if ok {
			out = append(out, m)
		}
	}
	return out
}

func pinnedTestLineNo(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func TestRenderCurrentActionSnapshotsWrapsPinnedSnapshots(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	output, ok, err := tool.FilesystemPinSnapshotUpsert(nil, "sample.txt", path, 2, 2)
	if err != nil {
		t.Fatalf("FilesystemPinSnapshotUpsert: %v", err)
	}
	if !ok {
		t.Fatal("expected pin snapshot output")
	}

	rendered := renderCurrentActionSnapshotRefs(map[string]ActionSnapshot{
		pinnedSnapshotRenderKey(path, "sample.txt"): {
			ActionID:      21,
			StartTurn:     3,
			Kind:          "filesystem",
			Name:          "pin",
			Status:        "running",
			Summary:       pinnedSnapshotSummary(output),
			Display:       pinnedSnapshotDisplay(output),
			Output:        output,
			ExecutionMode: "sync",
			Visibility:    "attached",
			ClosePolicy:   "manual",
			RenderKey:     pinnedSnapshotRenderKey(path, "sample.txt"),
		},
	}, 5, nil)
	if !strings.Contains(rendered, "### Running Work Snapshots") {
		t.Fatalf("missing running snapshot section:\n%s", rendered)
	}
	if strings.Contains(rendered, "### Pinned File Snapshots") {
		t.Fatalf("pinned snapshots should be folded into regular action snapshots, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "> A21 unfinished snapshot: filesystem; status=`running`; started=`2 turns ago`; pinned snapshot: sample.txt; lines=`2-3`") {
		t.Fatalf("missing pinned snapshot header:\n%s", rendered)
	}
	if !strings.Contains(rendered, "2|line2") || !strings.Contains(rendered, "3|line3") {
		t.Fatalf("missing pinned snapshot content:\n%s", rendered)
	}
}
