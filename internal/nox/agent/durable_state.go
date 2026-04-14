package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
)

func decodeDurableOutput(output map[string]any) (action.DurablePayload, error) {
	if len(output) == 0 {
		return action.DurablePayload{}, fmt.Errorf("empty durable output")
	}
	b, err := json.Marshal(output)
	if err != nil {
		return action.DurablePayload{}, err
	}
	var payload action.DurablePayload
	if err := json.Unmarshal(b, &payload); err != nil {
		return action.DurablePayload{}, err
	}
	return payload, nil
}

func applyDurableUpdateOutput(lc *LocalContext, turn uint64, p event.ActionProgressPayload) bool {
	if lc == nil || !strings.EqualFold(strings.TrimSpace(p.Kind), string(action.KindDurable)) {
		return false
	}
	payload, err := decodeDurableOutput(p.Output)
	if err != nil {
		return false
	}
	applyDurablePayloadToState(&lc.DurableState, payload)
	appendDurableDelta(lc, turn, strings.TrimSpace(p.Summary), payload)
	markDurableStatusUpdate(lc)
	return true
}

func appendDurableDelta(lc *LocalContext, turn uint64, summary string, payload action.DurablePayload) {
	if lc == nil || turn == 0 {
		return
	}
	idx := ensureTurnBundleIndex(lc, turn)
	if idx < 0 {
		return
	}
	lc.NextHistorySeq++
	lc.TurnBundles[idx].DurableDeltas = append(lc.TurnBundles[idx].DurableDeltas, DurableDeltaEntry{
		Turn:    turn,
		Seq:     lc.NextHistorySeq,
		Summary: summary,
		Update:  cloneDurableUpdatePayload(payload),
	})
}

func applyDurablePayloadToState(state *DurableState, payload action.DurablePayload) {
	if state == nil {
		return
	}
	switch payload.Method {
	case action.DurableMethodSetSpokenLanguage:
		state.SpokenLanguage = strings.TrimSpace(payload.SpokenLanguage)
	case action.DurableMethodSetObjective:
		state.Objective = strings.TrimSpace(payload.Objective)
	case action.DurableMethodAddAssumption:
		upsertDurableAssumption(state, DurableAssumptionState{
			ID:     strings.TrimSpace(payload.AssumptionID),
			Status: "active",
			Text:   strings.TrimSpace(payload.Text),
		})
	case action.DurableMethodValidateAssumption:
		updateDurableAssumptionStatus(state, strings.TrimSpace(payload.AssumptionID), "validated", "")
	case action.DurableMethodInvalidateAssumption:
		updateDurableAssumptionStatus(state, strings.TrimSpace(payload.AssumptionID), "invalidated", strings.TrimSpace(payload.Reason))
	case action.DurableMethodAcceptDecision:
		upsertDurableDecision(state, DurableDecisionState{
			ID:     strings.TrimSpace(payload.DecisionID),
			Status: "accepted",
			Text:   strings.TrimSpace(payload.Text),
			Basis:  strings.TrimSpace(payload.Basis),
		})
	case action.DurableMethodRejectDecision:
		upsertDurableDecision(state, DurableDecisionState{
			ID:     strings.TrimSpace(payload.DecisionID),
			Status: "rejected",
			Text:   strings.TrimSpace(payload.Text),
			Reason: strings.TrimSpace(payload.Reason),
		})
	case action.DurableMethodRetractDecision:
		removeDurableDecision(state, strings.TrimSpace(payload.DecisionID))
	case action.DurableMethodAddThread:
		upsertOpenThread(state, DurableOpenThreadState{
			ID:   strings.TrimSpace(payload.ThreadID),
			Text: strings.TrimSpace(payload.Text),
		})
	case action.DurableMethodResolveThread, action.DurableMethodDropThread:
		removeOpenThread(state, strings.TrimSpace(payload.ThreadID))
	}
}

func upsertDurableAssumption(state *DurableState, item DurableAssumptionState) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	item.ID = id
	item.Status = strings.TrimSpace(item.Status)
	item.Text = strings.TrimSpace(item.Text)
	item.Note = strings.TrimSpace(item.Note)
	for i := range state.Assumptions {
		if state.Assumptions[i].ID == id {
			state.Assumptions[i] = item
			return
		}
	}
	state.Assumptions = append(state.Assumptions, item)
}

func updateDurableAssumptionStatus(state *DurableState, assumptionID, status, note string) {
	if state == nil || assumptionID == "" {
		return
	}
	for i := range state.Assumptions {
		if state.Assumptions[i].ID != assumptionID {
			continue
		}
		state.Assumptions[i].Status = status
		if strings.TrimSpace(note) != "" {
			state.Assumptions[i].Note = strings.TrimSpace(note)
		}
		return
	}
}

func upsertDurableDecision(state *DurableState, item DurableDecisionState) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	item.ID = id
	item.Status = strings.TrimSpace(item.Status)
	item.Text = strings.TrimSpace(item.Text)
	item.Basis = strings.TrimSpace(item.Basis)
	item.Reason = strings.TrimSpace(item.Reason)
	for i := range state.Decisions {
		if state.Decisions[i].ID == id {
			state.Decisions[i] = item
			return
		}
	}
	state.Decisions = append(state.Decisions, item)
}

func removeDurableDecision(state *DurableState, decisionID string) {
	if state == nil || decisionID == "" {
		return
	}
	out := state.Decisions[:0]
	for _, item := range state.Decisions {
		if item.ID != decisionID {
			out = append(out, item)
		}
	}
	state.Decisions = out
}

func upsertOpenThread(state *DurableState, item DurableOpenThreadState) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	item.ID = id
	item.Text = strings.TrimSpace(item.Text)
	for i := range state.OpenThreads {
		if state.OpenThreads[i].ID == id {
			state.OpenThreads[i] = item
			return
		}
	}
	state.OpenThreads = append(state.OpenThreads, item)
}

func removeOpenThread(state *DurableState, id string) {
	if state == nil || id == "" {
		return
	}
	out := state.OpenThreads[:0]
	for _, item := range state.OpenThreads {
		if item.ID != id {
			out = append(out, item)
		}
	}
	state.OpenThreads = out
}

func durableStateEmpty(state DurableState) bool {
	return strings.TrimSpace(state.SpokenLanguage) == "" &&
		strings.TrimSpace(state.Objective) == "" &&
		len(state.Assumptions) == 0 &&
		len(state.Decisions) == 0 &&
		len(state.OpenThreads) == 0
}

func durableDeltaSummary(delta DurableDeltaEntry) string {
	if summary := strings.TrimSpace(delta.Summary); summary != "" {
		return summary
	}
	switch delta.Update.Method {
	case action.DurableMethodSetSpokenLanguage:
		return "durable: spoken language updated"
	case action.DurableMethodSetObjective:
		return "durable: objective updated"
	case action.DurableMethodAddAssumption:
		return "durable: assumption added"
	case action.DurableMethodValidateAssumption:
		return "durable: assumption validated"
	case action.DurableMethodInvalidateAssumption:
		return "durable: assumption invalidated"
	case action.DurableMethodAcceptDecision:
		return "durable: decision accepted"
	case action.DurableMethodRejectDecision:
		return "durable: decision rejected"
	case action.DurableMethodRetractDecision:
		return "durable: decision retracted"
	case action.DurableMethodAddThread:
		return "durable: thread added"
	case action.DurableMethodResolveThread:
		return "durable: thread resolved"
	case action.DurableMethodDropThread:
		return "durable: thread dropped"
	default:
		return "durable state updated"
	}
}
