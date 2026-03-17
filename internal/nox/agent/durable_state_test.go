package agent

import (
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
)

func TestApplyDurableUpdateOutput_MaterializesCurrentStateAndStoresDelta(t *testing.T) {
	lc := &LocalContext{CurrentTurn: 3}
	ok := applyDurableUpdateOutput(lc, 3, event.ActionProgressPayload{
		Kind:     string(action.KindDurable),
		ActionID: 11,
		Summary:  "durable: accepted decision DEC-11",
		Output: map[string]any{
			"method":      "accept_decision",
			"decision_id": "DEC-11",
			"text":        "keep current durable state only in current block",
			"basis":       "avoids history duplication",
		},
	})
	if !ok {
		t.Fatal("expected durable update to be applied")
	}
	if len(lc.DurableState.Decisions) != 1 || lc.DurableState.Decisions[0].ID != "DEC-11" {
		t.Fatalf("decisions=%#v", lc.DurableState.Decisions)
	}
	if lc.DurableState.Decisions[0].Status != "accepted" {
		t.Fatalf("decision status=%q", lc.DurableState.Decisions[0].Status)
	}
	if len(lc.TurnBundles) != 1 || len(lc.TurnBundles[0].DurableDeltas) != 1 {
		t.Fatalf("durable deltas=%#v", lc.TurnBundles)
	}
}
