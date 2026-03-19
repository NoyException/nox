package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
)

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
