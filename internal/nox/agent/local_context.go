package agent

import (
	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/promptstate"
)

type ActionPolicySnapshot = promptstate.ActionPolicySnapshot
type ActionEventKind = promptstate.ActionEventKind
type ActionEventEntry = promptstate.ActionEventEntry
type TurnBundle = promptstate.TurnBundle
type TurnUserMessage = promptstate.TurnUserMessage
type DurableAssumptionState = promptstate.DurableAssumptionState
type DurableDecisionState = promptstate.DurableDecisionState
type DurableOpenThreadState = promptstate.DurableOpenThreadState
type DurableState = promptstate.DurableState
type PlanItemState = promptstate.PlanItemState
type PlanState = promptstate.PlanState
type DurableDeltaEntry = promptstate.DurableDeltaEntry
type StatusUpdateState = promptstate.StatusUpdateState
type LocalContext = promptstate.LocalContext

const (
	ActionEventKindResult = promptstate.ActionEventKindResult
)

func cloneAnyMap(in map[string]any) map[string]any {
	return promptstate.CloneAnyMap(in)
}

func cloneActionPolicyMap(in map[uint64]ActionPolicySnapshot) map[uint64]ActionPolicySnapshot {
	return promptstate.CloneActionPolicyMap(in)
}

func cloneTurnBundles(in []TurnBundle) []TurnBundle {
	return promptstate.CloneTurnBundles(in)
}

func cloneActionEvents(in []ActionEventEntry) []ActionEventEntry {
	return promptstate.CloneActionEvents(in)
}

func cloneUint64Map(in map[uint64]uint64) map[uint64]uint64 {
	return promptstate.CloneUint64Map(in)
}

func cloneDurableDeltas(in []DurableDeltaEntry) []DurableDeltaEntry {
	return promptstate.CloneDurableDeltas(in)
}

func cloneDurableUpdatePayload(in action.DurablePayload) action.DurablePayload {
	return in
}

func cloneDurableState(in DurableState) DurableState {
	return promptstate.CloneDurableState(in)
}

func clonePlanState(in PlanState) PlanState {
	return promptstate.ClonePlanState(in)
}
