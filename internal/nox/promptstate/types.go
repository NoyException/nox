package promptstate

import (
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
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
	LocalContext     LocalContext             `json:"local_context,omitempty"`
	Permissions      PermissionSnapshot       `json:"permissions,omitempty"`
	ToolAvailability []ToolAvailabilityStatus `json:"tool_availability,omitempty"`
}

type ToolPermissionState string

const (
	ToolPermissionAllowed ToolPermissionState = "allowed"
	ToolPermissionDenied  ToolPermissionState = "denied"
)

type ToolRuntimeState string

const (
	ToolRuntimeUnknown     ToolRuntimeState = "unknown"
	ToolRuntimeAvailable   ToolRuntimeState = "available"
	ToolRuntimeDegraded    ToolRuntimeState = "degraded"
	ToolRuntimeUnavailable ToolRuntimeState = "unavailable"
)

type ToolAvailabilityStatus struct {
	Name              string              `json:"name,omitempty"`
	Tool              string              `json:"tool,omitempty"`
	Operation         string              `json:"operation,omitempty"`
	Permission        ToolPermissionState `json:"permission,omitempty"`
	PermissionSummary string              `json:"permission_summary,omitempty"`
	Runtime           ToolRuntimeState    `json:"runtime,omitempty"`
	RuntimeSummary    string              `json:"runtime_summary,omitempty"`
	RefreshedAt       string              `json:"refreshed_at,omitempty"`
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
	Turn          uint64              `json:"turn,omitempty"`
	UserMessages  []TurnUserMessage   `json:"user_messages,omitempty"`
	Reply         *llmreply.LLMReply  `json:"reply,omitempty"`
	ActionEvents  []ActionEventEntry  `json:"action_events,omitempty"`
	ScriptOutputs []ScriptOutputEntry `json:"script_outputs,omitempty"`
	PatchDeltas   []PatchDeltaEntry   `json:"patch_deltas,omitempty"`
	SessionDeltas []SessionDeltaEntry `json:"session_deltas,omitempty"`
	PlanDeltas    []PlanDeltaEntry    `json:"plan_deltas,omitempty"`
	DurableDeltas []DurableDeltaEntry `json:"durable_deltas,omitempty"`
	Compressed    bool                `json:"compressed,omitempty"`
}

type TurnUserMessage struct {
	MessageID string         `json:"message_id,omitempty"`
	Parts     []content.Part `json:"parts,omitempty"`
	Delivered bool           `json:"delivered,omitempty"`
}

func (m TurnUserMessage) HasContent() bool {
	return content.HasUsableParts(m.Parts)
}

func (m TurnUserMessage) PlainText() string {
	return content.PartsPlainText(m.Parts)
}

func (m TurnUserMessage) Summary() string {
	return content.PartsSummary(m.Parts)
}

type ScriptOutputLogEntry struct {
	Text      string `json:"text,omitempty"`
	Profile   string `json:"profile,omitempty"`
	HeadChars int    `json:"head_chars,omitempty"`
	TailChars int    `json:"tail_chars,omitempty"`
	DelayDrop bool   `json:"delay_drop,omitempty"`
}

type ScriptOutputEntry struct {
	Turn     uint64                 `json:"turn,omitempty"`
	Seq      uint64                 `json:"seq,omitempty"`
	ActionID uint64                 `json:"action_id,omitempty"`
	Status   string                 `json:"status,omitempty"`
	Summary  string                 `json:"summary,omitempty"`
	Display  string                 `json:"display,omitempty"`
	Logs     []ScriptOutputLogEntry `json:"logs,omitempty"`
	Parts    []content.Part         `json:"parts,omitempty"`
}

type PatchDeltaEntry struct {
	Turn    uint64 `json:"turn,omitempty"`
	Seq     uint64 `json:"seq,omitempty"`
	Path    string `json:"path,omitempty"`
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	Failed  bool   `json:"failed,omitempty"`
	Failure string `json:"failure,omitempty"`
}

type SessionTreeLineState struct {
	SessionID uint64 `json:"session_id,omitempty"`
	Depth     int    `json:"depth,omitempty"`
	Visible   bool   `json:"visible,omitempty"`
	Focus     bool   `json:"focus,omitempty"`
	Status    string `json:"status,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

type ChildSessionStatusState struct {
	SessionID uint64 `json:"session_id,omitempty"`
	State     string `json:"state,omitempty"`
	Target    string `json:"target,omitempty"`
}

type SessionDeltaEntry struct {
	Turn             uint64                    `json:"turn,omitempty"`
	Seq              uint64                    `json:"seq,omitempty"`
	Tree             []SessionTreeLineState    `json:"tree,omitempty"`
	ChildStatuses    []ChildSessionStatusState `json:"child_statuses,omitempty"`
	ChildStatusKnown bool                      `json:"child_status_known,omitempty"`
}

type PlanDeltaEntry struct {
	Turn  uint64          `json:"turn,omitempty"`
	Seq   uint64          `json:"seq,omitempty"`
	Items []PlanItemState `json:"items,omitempty"`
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
	SpokenLanguage string                   `json:"spoken_language,omitempty"`
	Objective      string                   `json:"objective,omitempty"`
	Assumptions    []DurableAssumptionState `json:"assumptions,omitempty"`
	Decisions      []DurableDecisionState   `json:"decisions,omitempty"`
	OpenThreads    []DurableOpenThreadState `json:"open_threads,omitempty"`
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

func ClonePatchDeltas(in []PatchDeltaEntry) []PatchDeltaEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]PatchDeltaEntry, len(in))
	copy(out, in)
	return out
}

func CloneScriptOutputEntries(in []ScriptOutputEntry) []ScriptOutputEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]ScriptOutputEntry, len(in))
	copy(out, in)
	for i := range out {
		out[i].Logs = append([]ScriptOutputLogEntry(nil), in[i].Logs...)
		out[i].Parts = content.CloneParts(in[i].Parts)
	}
	return out
}

func CloneSessionDeltas(in []SessionDeltaEntry) []SessionDeltaEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]SessionDeltaEntry, len(in))
	copy(out, in)
	for i := range out {
		out[i].Tree = append([]SessionTreeLineState(nil), in[i].Tree...)
		out[i].ChildStatuses = append([]ChildSessionStatusState(nil), in[i].ChildStatuses...)
	}
	return out
}

func ClonePlanDeltas(in []PlanDeltaEntry) []PlanDeltaEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]PlanDeltaEntry, len(in))
	copy(out, in)
	for i := range out {
		out[i].Items = append([]PlanItemState(nil), in[i].Items...)
	}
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
		for j := range out[i].UserMessages {
			out[i].UserMessages[j].Parts = content.CloneParts(in[i].UserMessages[j].Parts)
		}
		out[i].Reply = CloneLLMReply(in[i].Reply)
		out[i].ActionEvents = CloneActionEvents(in[i].ActionEvents)
		out[i].ScriptOutputs = CloneScriptOutputEntries(in[i].ScriptOutputs)
		out[i].PatchDeltas = ClonePatchDeltas(in[i].PatchDeltas)
		out[i].SessionDeltas = CloneSessionDeltas(in[i].SessionDeltas)
		out[i].PlanDeltas = ClonePlanDeltas(in[i].PlanDeltas)
		out[i].DurableDeltas = CloneDurableDeltas(in[i].DurableDeltas)
	}
	return out
}

func CloneLLMReply(in *llmreply.LLMReply) *llmreply.LLMReply {
	if in == nil {
		return nil
	}
	out := *in
	out.ParseErrors = append([]string(nil), in.ParseErrors...)
	return &out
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
