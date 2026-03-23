package agent

import (
	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/llmreply"
)

type ActionSnapshot struct {
	ActionID      uint64         `json:"action_id,omitempty"`
	StartTurn     uint64         `json:"start_turn,omitempty"`
	Kind          string         `json:"kind,omitempty"`
	Name          string         `json:"name,omitempty"`
	Status        string         `json:"status,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	RenderKey     string         `json:"render_key,omitempty"`
	Display       string         `json:"display,omitempty"`
	Output        map[string]any `json:"output,omitempty"`
	ExecutionMode string         `json:"execution_mode,omitempty"`
	Visibility    string         `json:"visibility,omitempty"`
	ClosePolicy   string         `json:"close_policy,omitempty"`
}

type ActionPolicySnapshot struct {
	ExecutionMode string `json:"execution_mode,omitempty"`
	Visibility    string `json:"visibility,omitempty"`
	ClosePolicy   string `json:"close_policy,omitempty"`
}

type ActionEventKind string

const (
	ActionEventKindResult ActionEventKind = "result"
)

type ActionEventEntry struct {
	ActionID   uint64          `json:"action_id,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	Name       string          `json:"name,omitempty"`
	Visibility string          `json:"visibility,omitempty"`
	Stale      bool            `json:"stale,omitempty"`
	EventKind  ActionEventKind `json:"event_kind,omitempty"`
	Status     string          `json:"status,omitempty"`
	Summary    string          `json:"summary,omitempty"`
	Display    string          `json:"display,omitempty"`
	Output     map[string]any  `json:"output,omitempty"`
	RenderKey  string          `json:"render_key,omitempty"`
	Turn       uint64          `json:"turn,omitempty"`
	Seq        uint64          `json:"seq,omitempty"`
}

type TurnBundle struct {
	Turn                  uint64              `json:"turn,omitempty"`
	UserMessages          []TurnUserMessage   `json:"user_messages,omitempty"`
	AssistantReply        string              `json:"assistant_reply,omitempty"`
	AssistantSpeech       string              `json:"assistant_speech,omitempty"`
	ParseErrors           []string            `json:"parse_errors,omitempty"`
	ActionEvents          []ActionEventEntry  `json:"action_events,omitempty"`
	PatchUpdate           string              `json:"patch_update,omitempty"`
	TaskTreeUpdate        string              `json:"task_tree_update,omitempty"`
	DurableUpdate         string              `json:"durable_update,omitempty"`
	PlanUpdate            string              `json:"plan_update,omitempty"`
	DurableDeltas         []DurableDeltaEntry `json:"durable_deltas,omitempty"`
	Compressed            bool                `json:"compressed,omitempty"`
	CompressedSystemFacts []string            `json:"compressed_system_facts,omitempty"`
}

type TurnUserMessage struct {
	Text      string `json:"text,omitempty"`
	Delivered bool   `json:"delivered,omitempty"`
}

type DurableAssumptionState struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	Text   string `json:"text,omitempty"`
	Note   string `json:"note,omitempty"`
}

type DurableDecisionState struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	Text   string `json:"text,omitempty"`
	Basis  string `json:"basis,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type DurableOpenThreadState struct {
	ID   string `json:"id,omitempty"`
	Text string `json:"text,omitempty"`
}

type DurableState struct {
	Objective   string                   `json:"objective,omitempty"`
	Assumptions []DurableAssumptionState `json:"assumptions,omitempty"`
	Decisions   []DurableDecisionState   `json:"decisions,omitempty"`
	OpenThreads []DurableOpenThreadState `json:"open_threads,omitempty"`
}

type PlanItemState struct {
	Step   string `json:"step,omitempty"`
	Status string `json:"status,omitempty"`
	Note   string `json:"note,omitempty"`
}

type PlanState struct {
	Items []PlanItemState `json:"items,omitempty"`
}

type DurableDeltaEntry struct {
	Turn    uint64                `json:"turn,omitempty"`
	Seq     uint64                `json:"seq,omitempty"`
	Summary string                `json:"summary,omitempty"`
	Update  action.DurablePayload `json:"update,omitempty"`
}

type StatusUpdateState struct {
	TaskTree bool `json:"task_tree,omitempty"`
	Durable  bool `json:"durable,omitempty"`
	Plan     bool `json:"plan,omitempty"`
}

type LocalContext struct {
	ActionSnapshots    map[string]ActionSnapshot       `json:"action_snapshots,omitempty"`
	ActionPolicies     map[uint64]ActionPolicySnapshot `json:"action_policies,omitempty"`
	TurnBundles        []TurnBundle                    `json:"turn_bundles,omitempty"`
	NextHistorySeq     uint64                          `json:"next_history_seq,omitempty"`
	CurrentTurn        uint64                          `json:"current_turn,omitempty"`
	TaskTreePrompted   bool                            `json:"task_tree_prompted,omitempty"`
	StatusUpdates      StatusUpdateState               `json:"status_updates,omitempty"`
	ActionStartedTurns map[uint64]uint64               `json:"action_started_turns,omitempty"`
	ActionUpdatedTurns map[uint64]uint64               `json:"action_updated_turns,omitempty"`
	DurableState       DurableState                    `json:"durable_state,omitempty"`
	PlanState          PlanState                       `json:"plan_state,omitempty"`
	SelfStatus         llmreply.Status                 `json:"self_status,omitempty"`

	// LLMParseErrors records recent parse/validation failures of LLM replies.
	// It is included in the next system prompt so the model can self-correct its format.
	LLMParseErrors []string `json:"llm_parse_errors,omitempty"`
}

func cloneActionSnapshots(in map[string]ActionSnapshot) map[string]ActionSnapshot {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]ActionSnapshot, len(in))
	for k, v := range in {
		cp := v
		cp.Output = cloneAnyMap(v.Output)
		out[k] = cp
	}
	return out
}

func cloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneActionPolicyMap(in map[uint64]ActionPolicySnapshot) map[uint64]ActionPolicySnapshot {
	if len(in) == 0 {
		return nil
	}
	out := make(map[uint64]ActionPolicySnapshot, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneTurnBundles(in []TurnBundle) []TurnBundle {
	if len(in) == 0 {
		return nil
	}
	out := make([]TurnBundle, len(in))
	copy(out, in)
	for i := range out {
		out[i].UserMessages = append([]TurnUserMessage(nil), in[i].UserMessages...)
		out[i].ParseErrors = append([]string(nil), in[i].ParseErrors...)
		out[i].ActionEvents = cloneActionEvents(in[i].ActionEvents)
		out[i].PatchUpdate = in[i].PatchUpdate
		out[i].DurableDeltas = cloneDurableDeltas(in[i].DurableDeltas)
		out[i].TaskTreeUpdate = in[i].TaskTreeUpdate
		out[i].DurableUpdate = in[i].DurableUpdate
		out[i].PlanUpdate = in[i].PlanUpdate
		out[i].CompressedSystemFacts = append([]string(nil), in[i].CompressedSystemFacts...)
	}
	return out
}

func cloneActionEvents(in []ActionEventEntry) []ActionEventEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]ActionEventEntry, len(in))
	copy(out, in)
	for i := range out {
		out[i].Output = cloneAnyMap(in[i].Output)
	}
	return out
}

func cloneUint64Map(in map[uint64]uint64) map[uint64]uint64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[uint64]uint64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneDurableDeltas(in []DurableDeltaEntry) []DurableDeltaEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]DurableDeltaEntry, len(in))
	copy(out, in)
	for i := range out {
		out[i].Update = cloneDurableUpdatePayload(in[i].Update)
	}
	return out
}

func cloneDurableUpdatePayload(in action.DurablePayload) action.DurablePayload {
	return in
}

func cloneDurableState(in DurableState) DurableState {
	out := in
	out.Assumptions = append([]DurableAssumptionState(nil), in.Assumptions...)
	out.Decisions = append([]DurableDecisionState(nil), in.Decisions...)
	out.OpenThreads = append([]DurableOpenThreadState(nil), in.OpenThreads...)
	return out
}

func clonePlanState(in PlanState) PlanState {
	out := in
	out.Items = append([]PlanItemState(nil), in.Items...)
	return out
}

func (lc LocalContext) FlattenActionEvents() []ActionEventEntry {
	return allActionEvents(lc)
}
