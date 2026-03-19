package agent

import (
	"testing"

	"github.com/nox/internal/nox/event"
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
