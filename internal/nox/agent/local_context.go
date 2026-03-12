package agent

import "github.com/nox/internal/nox/llmreply"

type ActionSnapshot struct {
	ActionID      uint64         `json:"action_id,omitempty"`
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
	ActionEventKindSnapshot ActionEventKind = "snapshot"
	ActionEventKindResult   ActionEventKind = "result"
	ActionEventKindError    ActionEventKind = "error"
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

type LocalContext struct {
	ActionSnapshots       map[string]ActionSnapshot       `json:"action_snapshots,omitempty"`
	ActionPolicies        map[uint64]ActionPolicySnapshot `json:"action_policies,omitempty"`
	ActionEvents          []ActionEventEntry              `json:"action_events,omitempty"`
	NextActionEventSeq    uint64                          `json:"next_action_event_seq,omitempty"`
	DetachedActionIDs     map[uint64]struct{}             `json:"detached_action_ids,omitempty"`
	PreviousTurnActionIDs []uint64                        `json:"previous_turn_action_ids,omitempty"`
	CurrentTurn           uint64                          `json:"current_turn,omitempty"`
	ActionUpdatedTurns    map[uint64]uint64               `json:"action_updated_turns,omitempty"`
	ReasoningMem          llmreply.ReasoningMem           `json:"reasoning_mem,omitempty"`
	SelfStatus            llmreply.Status                 `json:"self_status,omitempty"`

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

func cloneActionIDSet(in map[uint64]struct{}) map[uint64]struct{} {
	if len(in) == 0 {
		return nil
	}
	out := make(map[uint64]struct{}, len(in))
	for k := range in {
		out[k] = struct{}{}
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
