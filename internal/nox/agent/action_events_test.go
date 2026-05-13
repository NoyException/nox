package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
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

func TestUpsertActionEvent_ScriptResultPersistsStructuredScriptOutput(t *testing.T) {
	lc := &LocalContext{CurrentTurn: 2}

	upsertActionEvent(lc, ActionEventEntry{
		ActionID:  9,
		Kind:      string(action.KindScript),
		Name:      "starlark",
		EventKind: ActionEventKindResult,
		Status:    "completed",
		Summary:   "starlark script completed with 2 log line(s)",
		Display:   "fallback display",
		Output: map[string]any{
			"logs": []any{
				map[string]any{"text": "first line", "profile": "short", "head_chars": 12, "tail_chars": 8},
				map[string]any{"text": "second line", "profile": "error", "delay_drop": true},
			},
			"parts": []any{
				map[string]any{"type": "image", "asset_id": "sha256:test-image", "mime_type": "image/png", "name": "crop.png"},
				map[string]any{"type": "text", "text": "## Observation\nfocus region"},
			},
		},
	})

	if len(lc.TurnBundles) != 1 || len(lc.TurnBundles[0].ScriptOutputs) != 1 {
		t.Fatalf("script outputs = %#v", lc.TurnBundles)
	}
	got := lc.TurnBundles[0].ScriptOutputs[0]
	if got.ActionID != 9 || got.Turn != 2 || got.Status != "completed" {
		t.Fatalf("unexpected script output header = %#v", got)
	}
	if len(got.Logs) != 2 || got.Logs[0].Text != "first line" || got.Logs[0].Profile != "short" {
		t.Fatalf("unexpected script output logs = %#v", got.Logs)
	}
	if !got.Logs[1].DelayDrop || got.Logs[1].Profile != "error" {
		t.Fatalf("unexpected structured log hints = %#v", got.Logs[1])
	}
	if len(got.Parts) != 2 || got.Parts[0].Type != content.PartTypeImage || got.Parts[0].AssetID != "sha256:test-image" {
		t.Fatalf("unexpected persisted script output parts = %#v", got.Parts)
	}
	if got.Parts[1].Type != content.PartTypeText || !strings.Contains(got.Parts[1].Text, "focus region") {
		t.Fatalf("unexpected persisted text part = %#v", got.Parts[1])
	}
}
