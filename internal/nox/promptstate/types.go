package promptstate

import (
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/llmreply"
)

type PermissionGroup string

const (
	PermissionGroupFS      PermissionGroup = "fs"
	PermissionGroupMatcher PermissionGroup = "matcher"
	PermissionGroupPlan    PermissionGroup = "plan"
	PermissionGroupLog     PermissionGroup = "log"
	PermissionGroupQuota   PermissionGroup = "quota"
	PermissionGroupCode    PermissionGroup = "code"
	PermissionGroupWeb     PermissionGroup = "web"
	PermissionGroupSession PermissionGroup = "session"
	PermissionGroupDurable PermissionGroup = "durable"
	PermissionGroupTerm    PermissionGroup = "term"
	PermissionGroupControl PermissionGroup = "control"
)

type PermissionSnapshot struct {
	allowed map[PermissionGroup]struct{}
}

func NewPermissionSnapshot(groups ...PermissionGroup) PermissionSnapshot {
	out := PermissionSnapshot{allowed: map[PermissionGroup]struct{}{}}
	for _, group := range groups {
		out.Allow(group)
	}
	return out
}

func (p *PermissionSnapshot) Allow(group PermissionGroup) {
	if p == nil {
		return
	}
	if p.allowed == nil {
		p.allowed = map[PermissionGroup]struct{}{}
	}
	group = PermissionGroup(strings.TrimSpace(string(group)))
	if group == "" {
		return
	}
	p.allowed[group] = struct{}{}
}

func (p PermissionSnapshot) Allows(group PermissionGroup) bool {
	if p.allowed == nil {
		return false
	}
	_, ok := p.allowed[group]
	return ok
}

func (p PermissionSnapshot) List() []PermissionGroup {
	if len(p.allowed) == 0 {
		return nil
	}
	out := make([]PermissionGroup, 0, len(p.allowed))
	for group := range p.allowed {
		out = append(out, group)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

type Request struct {
	LocalContext LocalContext       `json:"local_context,omitempty"`
	Permissions  PermissionSnapshot `json:"permissions,omitempty"`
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
	Turn            uint64              `json:"turn,omitempty"`
	UserMessages    []TurnUserMessage   `json:"user_messages,omitempty"`
	AssistantReply  string              `json:"assistant_reply,omitempty"`
	AssistantSpeech string              `json:"assistant_speech,omitempty"`
	ParseErrors     []string            `json:"parse_errors,omitempty"`
	ActionEvents    []ActionEventEntry  `json:"action_events,omitempty"`
	PatchUpdate     string              `json:"patch_update,omitempty"`
	SessionsUpdate  string              `json:"sessions_update,omitempty"`
	DurableUpdate   string              `json:"durable_update,omitempty"`
	PlanUpdate      string              `json:"plan_update,omitempty"`
	DurableDeltas   []DurableDeltaEntry `json:"durable_deltas,omitempty"`
	Compressed      bool                `json:"compressed,omitempty"`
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
	Sessions bool `json:"sessions,omitempty"`
	Durable  bool `json:"durable,omitempty"`
	Plan     bool `json:"plan,omitempty"`
}

type LocalContext struct {
	ActionPolicies      map[uint64]ActionPolicySnapshot `json:"action_policies,omitempty"`
	TurnBundles         []TurnBundle                    `json:"turn_bundles,omitempty"`
	NextHistorySeq      uint64                          `json:"next_history_seq,omitempty"`
	CurrentTurn         uint64                          `json:"current_turn,omitempty"`
	SessionTreePrompted bool                            `json:"session_tree_prompted,omitempty"`
	StatusUpdates       StatusUpdateState               `json:"status_updates,omitempty"`
	ActionStartedTurns  map[uint64]uint64               `json:"action_started_turns,omitempty"`
	ActionUpdatedTurns  map[uint64]uint64               `json:"action_updated_turns,omitempty"`
	DurableState        DurableState                    `json:"durable_state,omitempty"`
	PlanState           PlanState                       `json:"plan_state,omitempty"`
	SelfStatus          llmreply.AgentStatus            `json:"self_status,omitempty"`
	LLMParseErrors      []string                        `json:"llm_parse_errors,omitempty"`
}

func CloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func CloneActionPolicyMap(in map[uint64]ActionPolicySnapshot) map[uint64]ActionPolicySnapshot {
	if len(in) == 0 {
		return nil
	}
	out := make(map[uint64]ActionPolicySnapshot, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func CloneActionEvents(in []ActionEventEntry) []ActionEventEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]ActionEventEntry, len(in))
	copy(out, in)
	for i := range out {
		out[i].Output = CloneAnyMap(in[i].Output)
	}
	return out
}

func CloneDurableDeltas(in []DurableDeltaEntry) []DurableDeltaEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]DurableDeltaEntry, len(in))
	copy(out, in)
	return out
}

func CloneTurnBundles(in []TurnBundle) []TurnBundle {
	if len(in) == 0 {
		return nil
	}
	out := make([]TurnBundle, len(in))
	copy(out, in)
	for i := range out {
		out[i].UserMessages = append([]TurnUserMessage(nil), in[i].UserMessages...)
		out[i].ParseErrors = append([]string(nil), in[i].ParseErrors...)
		out[i].ActionEvents = CloneActionEvents(in[i].ActionEvents)
		out[i].DurableDeltas = CloneDurableDeltas(in[i].DurableDeltas)
	}
	return out
}

func CloneUint64Map(in map[uint64]uint64) map[uint64]uint64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[uint64]uint64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func CloneDurableState(in DurableState) DurableState {
	out := in
	out.Assumptions = append([]DurableAssumptionState(nil), in.Assumptions...)
	out.Decisions = append([]DurableDecisionState(nil), in.Decisions...)
	out.OpenThreads = append([]DurableOpenThreadState(nil), in.OpenThreads...)
	return out
}

func ClonePlanState(in PlanState) PlanState {
	out := in
	out.Items = append([]PlanItemState(nil), in.Items...)
	return out
}

func CloneLocalContext(in LocalContext) LocalContext {
	out := in
	out.ActionPolicies = CloneActionPolicyMap(in.ActionPolicies)
	out.TurnBundles = CloneTurnBundles(in.TurnBundles)
	out.ActionStartedTurns = CloneUint64Map(in.ActionStartedTurns)
	out.ActionUpdatedTurns = CloneUint64Map(in.ActionUpdatedTurns)
	out.DurableState = CloneDurableState(in.DurableState)
	out.PlanState = ClonePlanState(in.PlanState)
	out.LLMParseErrors = append([]string(nil), in.LLMParseErrors...)
	return out
}

func AllActionEvents(lc LocalContext) []ActionEventEntry {
	total := 0
	for _, bundle := range lc.TurnBundles {
		total += len(bundle.ActionEvents)
	}
	if total == 0 {
		return nil
	}
	out := make([]ActionEventEntry, 0, total)
	for _, bundle := range lc.TurnBundles {
		out = append(out, bundle.ActionEvents...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Turn == out[j].Turn {
			if out[i].Seq == out[j].Seq {
				return out[i].ActionID < out[j].ActionID
			}
			return out[i].Seq < out[j].Seq
		}
		return out[i].Turn < out[j].Turn
	})
	return out
}

func (lc LocalContext) FlattenActionEvents() []ActionEventEntry {
	return AllActionEvents(lc)
}
