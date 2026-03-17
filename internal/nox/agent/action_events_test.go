package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
)

func TestUpsertActionEvent_FilesystemReadRangeSupersedesOlderResultAndInheritsLines(t *testing.T) {
	lc := &LocalContext{
		CurrentTurn: 1,
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindFilesystem),
				Name:       "filesystem",
				Visibility: string(action.VisibilityAttached),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "filesystem.read_range sample.txt lines 1-2",
				Display:    "old display",
				Output: map[string]any{
					"method":        "read_range",
					"path":          "sample.txt",
					"resolved_path": "D:/tmp/sample.txt",
					"lines": []map[string]any{
						{"line": 1, "text": "line1"},
						{"line": 2, "text": "line2"},
					},
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
		NextHistorySeq: 1,
	}

	upsertActionEvent(lc, ActionEventEntry{
		ActionID:   2,
		Kind:       string(action.KindFilesystem),
		Name:       "filesystem",
		Visibility: string(action.VisibilityAttached),
		EventKind:  ActionEventKindResult,
		Status:     "completed",
		Summary:    "filesystem.read_range sample.txt lines 10-11",
		Display:    "new display",
		Output: map[string]any{
			"method":        "read_range",
			"path":          "sample.txt",
			"resolved_path": "D:/tmp/sample.txt",
			"lines": []map[string]any{
				{"line": 10, "text": "line10"},
				{"line": 11, "text": "line11"},
			},
		},
	})

	events := lc.FlattenActionEvents()
	if len(events) != 2 {
		t.Fatalf("action events = %#v", events)
	}

	oldEvent := events[0]
	if !oldEvent.Stale {
		t.Fatalf("old read_range event should be stale, got %#v", oldEvent)
	}
	if oldLines, _ := oldEvent.Output["lines"].([]any); len(oldLines) != 0 {
		t.Fatalf("old read_range should be marked stale with no lines, got %#v", oldEvent.Output)
	}
	if stale, _ := oldEvent.Output["stale"].(bool); !stale {
		t.Fatalf("old read_range should be stale, got %#v", oldEvent.Output)
	}

	newEvent := events[1]
	lines, _ := newEvent.Output["lines"].([]any)
	if len(lines) != 4 {
		t.Fatalf("new read_range should inherit previous lines, got %#v", newEvent.Output)
	}
	var have1, have2, have10, have11 bool
	for _, raw := range lines {
		line, _ := raw.(map[string]any)
		switch line["line"] {
		case float64(1):
			have1 = true
		case float64(2):
			have2 = true
		case float64(10):
			have10 = true
		case float64(11):
			have11 = true
		}
	}
	if !(have1 && have2 && have10 && have11) {
		t.Fatalf("merged lines missing expected entries: %#v", lines)
	}
	if strings.TrimSpace(newEvent.Display) != "new display" {
		t.Fatalf("new display should remain stable; got %q", newEvent.Display)
	}
}

func TestUpsertActionEvent_TerminalResultReusePIDMarksOlderResultStale(t *testing.T) {
	lc := &LocalContext{
		CurrentTurn: 2,
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   7,
				Kind:       string(action.KindTerminal),
				Name:       "terminal",
				Visibility: string(action.VisibilityAttached),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "terminal pid=123 completed",
				Display:    "[sent] > go test ./...\n[received] < ok\n[status] completed",
				Output: map[string]any{
					"pid": 123,
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
		NextHistorySeq: 1,
	}

	upsertActionEvent(lc, ActionEventEntry{
		ActionID:   8,
		Kind:       string(action.KindTerminal),
		Name:       "terminal",
		Visibility: string(action.VisibilityAttached),
		EventKind:  ActionEventKindResult,
		Status:     "completed",
		Summary:    "terminal pid=123 completed",
		Display:    "[sent] > go test ./pkg/...\n[received] < ok\n[status] completed",
		Output: map[string]any{
			"pid": 123,
		},
	})

	events := lc.FlattenActionEvents()
	if len(events) != 2 {
		t.Fatalf("action events = %#v", events)
	}
	if !events[0].Stale {
		t.Fatalf("old terminal result should be stale, got %#v", events[0])
	}
	if strings.TrimSpace(events[0].Display) != "(stale)" {
		t.Fatalf("old terminal result display should be stale, got %q", events[0].Display)
	}
	if stale, _ := events[0].Output["stale"].(bool); !stale {
		t.Fatalf("old terminal result output should carry stale marker, got %#v", events[0].Output)
	}
	if events[1].Stale {
		t.Fatalf("new terminal result should stay fresh, got %#v", events[1])
	}
}
