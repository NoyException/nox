package agent

import (
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmprompt"
)

func TestApplyPlanUpdateOutput_StoresPlanIntoLocalContext(t *testing.T) {
	lc := &LocalContext{}
	ok := applyPlanUpdateOutput(lc, event.ActionProgressPayload{
		Output: map[string]any{
			"plan": map[string]any{
				"items": []any{
					map[string]any{"step": "inspect auth flow", "status": "InProgress"},
					map[string]any{"step": "edit nonce validation", "status": "Pending"},
				},
			},
		},
	})
	if !ok {
		t.Fatal("expected plan output to be applied")
	}
	if len(lc.PlanState.Items) != 2 {
		t.Fatalf("plan items=%#v", lc.PlanState.Items)
	}
	if lc.PlanState.Items[0].Step != "inspect auth flow" || lc.PlanState.Items[0].Status != "InProgress" {
		t.Fatalf("first item=%#v", lc.PlanState.Items[0])
	}
	if lc.PlanState.Items[1].Step != "edit nonce validation" || lc.PlanState.Items[1].Status != "Pending" {
		t.Fatalf("second item=%#v", lc.PlanState.Items[1])
	}
}

func TestCaptureCurrentTurnHistoryStatusUpdates_OmitsNetNoopPlanUpdate(t *testing.T) {
	lc := &LocalContext{
		CurrentTurn:         2,
		SessionTreePrompted: true,
		PlanState: PlanState{
			Items: []PlanItemState{
				{Step: "inspect auth flow", Status: "Pending"},
			},
		},
		TurnBundles: []TurnBundle{
			{Turn: 1, PlanDeltas: []PlanDeltaEntry{{Turn: 1, Seq: 1, Items: []PlanItemState{{Step: "inspect auth flow", Status: "Pending"}}}}},
			{Turn: 2},
		},
	}

	markPlanStatusUpdate(lc)
	llmprompt.CaptureCurrentTurnHistoryStatusUpdates(nil, 0, lc)

	if got := lc.TurnBundles[1].PlanDeltas; len(got) != 0 {
		t.Fatalf("PlanDeltas = %#v, want empty", got)
	}
}

func TestCaptureCurrentTurnHistoryStatusUpdates_PersistsFactualPlanChange(t *testing.T) {
	lc := &LocalContext{
		CurrentTurn:         2,
		SessionTreePrompted: true,
		PlanState: PlanState{
			Items: []PlanItemState{
				{Step: "inspect auth flow", Status: "InProgress"},
			},
		},
		TurnBundles: []TurnBundle{
			{Turn: 1, PlanDeltas: []PlanDeltaEntry{{Turn: 1, Seq: 1, Items: []PlanItemState{{Step: "inspect auth flow", Status: "Pending"}}}}},
			{Turn: 2},
		},
	}

	markPlanStatusUpdate(lc)
	llmprompt.CaptureCurrentTurnHistoryStatusUpdates(nil, 0, lc)

	if got := lc.TurnBundles[1].PlanDeltas; len(got) != 1 {
		t.Fatalf("expected one PlanDelta, got %#v", got)
	} else if len(got[0].Items) != 1 || got[0].Items[0].Step != "inspect auth flow" || got[0].Items[0].Status != "InProgress" {
		t.Fatalf("PlanDeltas = %#v", got)
	}
}
