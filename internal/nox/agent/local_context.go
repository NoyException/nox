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
type ScriptOutputLogEntry = promptstate.ScriptOutputLogEntry
type ScriptOutputEntry = promptstate.ScriptOutputEntry
type DurableAssumptionState = promptstate.DurableAssumptionState
type DurableDecisionState = promptstate.DurableDecisionState
type DurableOpenThreadState = promptstate.DurableOpenThreadState
type DurableState = promptstate.DurableState
type PlanItemState = promptstate.PlanItemState
type PlanState = promptstate.PlanState
type PatchDeltaEntry = promptstate.PatchDeltaEntry
type SessionTreeLineState = promptstate.SessionTreeLineState
type ChildSessionStatusState = promptstate.ChildSessionStatusState
type SessionDeltaEntry = promptstate.SessionDeltaEntry
type PlanDeltaEntry = promptstate.PlanDeltaEntry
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

func clonePatchDeltas(in []PatchDeltaEntry) []PatchDeltaEntry {
	return promptstate.ClonePatchDeltas(in)
}

func cloneScriptOutputs(in []ScriptOutputEntry) []ScriptOutputEntry {
	return promptstate.CloneScriptOutputEntries(in)
}

func cloneSessionDeltas(in []SessionDeltaEntry) []SessionDeltaEntry {
	return promptstate.CloneSessionDeltas(in)
}

func clonePlanDeltas(in []PlanDeltaEntry) []PlanDeltaEntry {
	return promptstate.ClonePlanDeltas(in)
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
