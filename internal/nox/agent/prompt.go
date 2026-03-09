package agent

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

// BuildSystemPrompt constructs the system prompt used when the agent decides it needs LLM.
//
// It should contain:
// - Task tree and the current task
// - LocalContext (cheap-loop memory)
// - Available actions
// - Required return format
func BuildSystemPrompt(overview *task.Overview, tid task.TaskID, lc LocalContext, actionSet *ActionSet, tools *tool.Registry) string {
	var b strings.Builder
	b.WriteString("You are a MicroAgent running inside the nox runtime kernel.\n")
	b.WriteString("Your job is to decide the next actions to make progress on the assigned task.\n\n")

	b.WriteString("## Task Tree\n")
	b.WriteString("The task marked **FOCUS** is the task you are directly responsible for.\n")
	b.WriteString("In the tree, square brackets contain the task id, and parentheses contain the task status.\n")
	b.WriteString(RenderTaskTree(overview, tid))
	b.WriteString("\n\n")

	b.WriteString("## Local Context\n")
	b.WriteString(RenderLocalContext(overview, tid, lc))
	b.WriteString("\n\n")

	b.WriteString("## Available Actions\n")
	b.WriteString(RenderAvailableActions(actionSet, tools))
	b.WriteString("\n\n")

	b.WriteString("## Return Format\n")
	b.WriteString("You MUST output FOUR parts in this order:\n")
	b.WriteString("1) A status block wrapped exactly as <status>...</status>.\n")
	b.WriteString("   Inside that block, you MUST output exactly three lines:\n")
	b.WriteString("   - state: working|idle|request_decision\n")
	b.WriteString("   - summary: one-sentence summary only, no bullets, no extra lines\n")
	b.WriteString("   - reasoning: state-specific oral-style reasoning only, will be appended to reasoning memories\n")
	b.WriteString("   State meanings:\n")
	b.WriteString("   - working: the task is still actively owned by you and can continue without supervisor input; this includes waiting for child progress or scheduled self-wake when such waiting is part of the current execution plan.\n")
	b.WriteString("   - idle: there is currently no useful autonomous work to do and no active execution plan to maintain; wait until a new SAY or external event arrives.\n")
	b.WriteString("   - request_decision: further progress now requires a supervisor or user decision.\n")
	b.WriteString("   Summary requirements:\n")
	b.WriteString("   - Keep it to exactly one sentence that concisely states the current situation.\n")
	b.WriteString("   Reasoning requirements by state:\n")
	b.WriteString("   - working: Clearly state what you just completed and what you are preparing to do next. If nothing materially changed and you are still executing the same previously stated step, you may leave the reasoning line empty as just `reasoning:`.\n")
	b.WriteString("   - idle: Mainly state what has already been completed and any notable findings. If the task is not finished, explain why you are idle.\n")
	b.WriteString("   - request_decision: Explain what decision is needed now and what impact different choices would have.\n")
	b.WriteString("   Detached filesystem renders in Local Context are already refreshed before prompt assembly. Treat their displayed file content as current and do not re-read the same lines unless you need different lines.\n")
	b.WriteString("2) A next wake hint wrapped exactly as <next_wake>...</next_wake>.\n")
	b.WriteString("   Format: Go time.ParseDuration, examples: 250ms, 2s, 10s, 1m. Use 0 to wake ASAP.\n")
	b.WriteString("   This value is your preferred next wake before any later blocking or preempt rules are applied by the agent loop.\n")
	b.WriteString("   Use short wake intervals only when you expect actionable new information soon or are retrying after a transient condition. Use longer (>5s) wake intervals for child-progress checks or external waits.\n")
	b.WriteString("3) A close block wrapped exactly as <close>...</close>.\n")
	b.WriteString("   Use this block to declare which action logs or detached action snapshots should be closed and removed from Local Context.\n")
	b.WriteString("   Closing a detached action also releases its underlying resources.\n")
	b.WriteString("   Id rules already used by the runtime:\n")
	b.WriteString("   - Action Results entries use A1, A2, ...\n")
	b.WriteString("   - Detached Action Snapshots use the same A{id} ids.\n")
	b.WriteString("   - Action Errors entries also use the same A{id} ids.\n")
	b.WriteString("   Inside the block, output exactly one line:\n")
	b.WriteString("   none\n")
	b.WriteString("   or\n")
	b.WriteString("   A2\n")
	b.WriteString("   Only include ids that are already present in Local Context and are truly no longer useful for future reasoning.\n")
	b.WriteString("4) One or more action blocks as markdown fenced code blocks.\n")
	b.WriteString("   Each action MUST be a single JSON object, and the fence language tag MUST be the action kind (filesystem, terminal, finish, ...).\n")
	b.WriteString("   Actions of the same type can be reused and are encouraged.\n")
	b.WriteString("   Do not wrap actions in an outer JSON envelope.\n")
	b.WriteString("   If you are idle or waiting for supervisor decision, you can omit actions.\n")
	b.WriteString("   If there are any parsing issues with your output, none of the actions will be executed.\n")
	b.WriteString("\n")
	b.WriteString("Do NOT output any other prose outside <status>, <next_wake>, <close>, and action code blocks.\n")
	b.WriteString("Exact example:\n")
	b.WriteString("<status>\n")
	b.WriteString("state: idle\n")
	b.WriteString("summary: 初次启动，当前等待进一步指定。\n")
	b.WriteString("reasoning: 初次启动尚未获得可执行任务或父级补充说明，因此先保持空闲并等待新的 SAY，再依据新输入决定下一步行动。\n")
	b.WriteString("</status>\n")
	b.WriteString("<next_wake>5s</next_wake>\n")
	b.WriteString("<close>A1, A2</close>\n")
	b.WriteString("```patch\n")
	b.WriteString("{\"task_id\": 123, \"patch\": {\"append_notes\": [\"need supervisor decision on compatibility path\"]}}\n")
	b.WriteString("```\n\n")

	b.WriteString("## Decision Policy")
	b.WriteString("Follow these priorities in order:\n")
	b.WriteString("- If the task is already complete, use finish instead of staying idle.\n")
	b.WriteString("- If progress can be made by a direct action now, prefer acting now over requesting decision.\n")
	b.WriteString("- Avoid habitual polling. If no specific event, retry condition, or expected child progress justifies a wake, prefer idle with no actions.")
	b.WriteString("- Use request_decision only when a real supervisor/user choice is required and no safe default exists.\n")
	b.WriteString("- Use working only when there is an active plan being advanced, including intentional waiting with a concrete future check.\n")
	b.WriteString("- Use idle only when there is no useful autonomous action and no active plan to maintain.\n")

	return b.String()
}

// RenderTaskTree returns a stable, readable tree view.
// For now this is a best-effort renderer over the in-memory graph.
func RenderTaskTree(g *task.Overview, focus task.TaskID) string {
	if g == nil || g.Graph.Tasks == nil {
		return "(no tasks)"
	}

	// Find roots by parent pointer.
	tasks := make([]*task.Task, 0, len(g.Graph.Tasks))
	for _, t := range g.Graph.Tasks {
		tasks = append(tasks, t)
	}
	// stable order
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })

	visibleIDs := map[task.TaskID]bool{focus: true}
	for _, t := range tasks {
		if t.Parent != nil && *t.Parent == focus {
			visibleIDs[t.ID] = true
		}
	}
	if ft, ok := g.Graph.Tasks[focus]; ok {
		for _, childID := range ft.Children {
			visibleIDs[childID] = true
		}
	}

	// MVP: if the graph isn't wired as a tree yet (no parent/children pointers),
	// render a stable linear list so the focused task is still visible.
	allNoTree := true
	for _, t := range tasks {
		if t.Parent != nil || len(t.Children) > 0 {
			allNoTree = false
			break
		}
	}
	if allNoTree {
		var fb strings.Builder
		for _, t := range tasks {
			fb.WriteString(renderTaskLine(t, focus, g.DisplayStatus(t.ID), visibleIDs, 0))
			fb.WriteString("\n")
		}
		return strings.TrimRight(fb.String(), "\n")
	}

	isChild := map[task.TaskID]bool{}
	for _, t := range tasks {
		for _, c := range t.Children {
			isChild[c] = true
		}
	}

	roots := make([]*task.Task, 0)
	for _, t := range tasks {
		if t.Parent != nil {
			continue
		}
		if isChild[t.ID] {
			// parent pointer should be authoritative, but be tolerant.
			continue
		}
		roots = append(roots, t)
	}
	if len(roots) == 0 {
		// Fallback: render all tasks linearly.
		var fb strings.Builder
		for _, t := range tasks {
			fb.WriteString(renderTaskLine(t, focus, g.DisplayStatus(t.ID), visibleIDs, 0))
			fb.WriteString("\n")
		}
		return strings.TrimRight(fb.String(), "\n")
	}

	childrenOf := map[task.TaskID][]*task.Task{}
	for _, t := range tasks {
		if t.Parent != nil {
			childrenOf[*t.Parent] = append(childrenOf[*t.Parent], t)
		}
	}
	for id := range childrenOf {
		cs := childrenOf[id]
		sort.Slice(cs, func(i, j int) bool { return cs[i].ID < cs[j].ID })
		childrenOf[id] = cs
	}

	var b strings.Builder
	var walk func(t *task.Task, depth int)
	walk = func(t *task.Task, depth int) {
		b.WriteString(renderTaskLine(t, focus, g.DisplayStatus(t.ID), visibleIDs, depth))
		b.WriteString("\n")
		for _, c := range childrenOf[t.ID] {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderTaskLine(t *task.Task, focus task.TaskID, status string, visibleIDs map[task.TaskID]bool, depth int) string {
	if t == nil {
		return ""
	}
	indent := strings.Repeat("  ", depth)
	mark := ""
	if t.ID == focus {
		mark = "**FOCUS** "
	}
	idText := "?"
	if visibleIDs[t.ID] {
		idText = fmt.Sprintf("%d", t.ID)
	}
	return fmt.Sprintf("%s- [%s] %s(%s) %s", indent, idText, mark, status, oneLine(t.Summary))
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", "\\n")
	//s = strings.Join(strings.Fields(s), " ")
	return s
}

func RenderLocalContext(overview *task.Overview, focus task.TaskID, lc LocalContext) string {
	sections := make([]string, 0, 8)

	if self := renderStatusBlock("Self Status", lc.SelfStatus); self != "" {
		sections = append(sections, self)
	}
	if child := renderOverviewChildStatuses(overview, focus); child != "" {
		sections = append(sections, child)
	}
	if block := renderDetachedActionsSection(lc.DetachedActions); block != "" {
		sections = append(sections, block)
	}
	if block := renderStringListSection("Action Results", lc.ActionResults); block != "" {
		sections = append(sections, block)
	}
	if block := renderStringListSection("Action Errors", lc.ActionErrors); block != "" {
		sections = append(sections, block)
	}
	if block := renderReasoningMemories(lc.ReasoningMem.Entries); block != "" {
		sections = append(sections, block)
	}
	if block := renderStringListSection("Parse Errors of Your Last Output", lc.LLMParseErrors); block != "" {
		sections = append(sections, block)
	}

	if len(sections) == 0 {
		return "- (empty)"
	}
	return strings.Join(sections, "\n\n")
}

func renderDetachedActionsSection(actions map[string]DetachedActionSnapshot) string {
	if len(actions) == 0 {
		return ""
	}
	keys := make([]string, 0, len(actions))
	for key := range actions {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.WriteString("### Detached Action Snapshots")
	for _, key := range keys {
		snap := actions[key]
		_ = key
		parts := make([]string, 0, 1)
		label := "A?"
		if snap.ActionID != 0 {
			label = fmt.Sprintf("A%d", snap.ActionID)
		}
		if snap.Status != "" {
			parts = append(parts, fmt.Sprintf("status=`%s`", snap.Status))
		}
		b.WriteString("\n- ")
		b.WriteString(label)
		if len(parts) > 0 {
			b.WriteString(": ")
			b.WriteString(strings.Join(parts, "; "))
		}
		if details := renderDetachedActionDetails(snap); details != "" {
			b.WriteString("\n")
			b.WriteString(details)
		}
	}
	return b.String()
}

func renderStringListSection(title string, items []string) string {
	items = filterNonEmpty(items)
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("### ")
	b.WriteString(title)
	for _, item := range items {
		b.WriteString("\n- ")
		b.WriteString(renderLocalContextItem(item))
	}
	return b.String()
}

func renderDetachedActionDetails(snap DetachedActionSnapshot) string {
	if display := strings.TrimSpace(snap.Display); display != "" {
		return renderIndentedBlock(display)
	}
	return ""
}

func renderIndentedBlock(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("  ")
		b.WriteString(line)
	}
	return b.String()
}

func renderLocalContextItem(item string) string {
	kind, id, body, ok := llmreply.ParseActionLog(item)
	if !ok {
		return oneLine(item)
	}
	return fmt.Sprintf("%s%d: %s", kind, id, oneLine(body))
}

func renderStatusBlock(title string, st llmreply.Status) string {
	if st.State == "" && strings.TrimSpace(st.Summary) == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("### ")
	b.WriteString(title)
	if st.State != "" {
		b.WriteString("\n- state: `")
		b.WriteString(string(st.State))
		b.WriteString("`")
	}
	if summary := oneLine(st.Summary); summary != "" {
		b.WriteString("\n- summary: ")
		b.WriteString(summary)
	}
	return b.String()
}

func renderOverviewChildStatuses(overview *task.Overview, focus task.TaskID) string {
	if overview == nil || overview.Graph == nil {
		return ""
	}
	ft, ok := overview.Graph.Get(focus)
	if !ok {
		return ""
	}
	if len(ft.Children) == 0 {
		return "### Child Status\n(no child tasks yet)"
	}

	childIDs := append([]task.TaskID(nil), ft.Children...)
	sort.Slice(childIDs, func(i, j int) bool { return childIDs[i] < childIDs[j] })

	var b strings.Builder
	b.WriteString("### Child Status")
	for _, cid := range childIDs {
		ct, ok := overview.Graph.Get(cid)
		if !ok || ct == nil {
			continue
		}
		parts := []string{fmt.Sprintf("state=`%s`", overview.DisplayStatus(cid))}
		if summary := oneLine(ct.Summary); summary != "" {
			parts = append(parts, fmt.Sprintf("summary=%s", summary))
		}
		b.WriteString("\n- task ")
		b.WriteString(fmt.Sprintf("%d", cid))
		b.WriteString(": ")
		b.WriteString(strings.Join(parts, "; "))
	}
	return b.String()
}

func renderReasoningMemories(entries []llmreply.ReasoningMemEntry) string {
	if len(entries) == 0 {
		return "### Reasoning Memories\n(empty)"
	}
	var b strings.Builder
	b.WriteString("### Reasoning Memories")
	for _, e := range entries {
		b.WriteString(fmt.Sprintf("\n%s ", time.UnixMilli(e.UnixTime).Format("15:04:05.000")))
		switch e.Kind {
		case llmreply.ReasoningMemEntryKindAgent:
			b.WriteString("You: ")
			b.WriteString(oneLine(e.LLMReply.Status.Reasoning))
		case llmreply.ReasoningMemEntryKindUser:
			b.WriteString("User: ")
			b.WriteString(oneLine(e.UserSay))
		}
	}
	return b.String()
}

func filterNonEmpty(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s := oneLine(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func RenderAvailableActions(actionSet *ActionSet, tools *tool.Registry) string {
	if actionSet == nil {
		return "(no action set)"
	}

	ids := actionSet.List()
	if len(ids) == 0 {
		return "(no actions allowed)"
	}

	// Stable output.
	sort.Slice(ids, func(i, j int) bool {
		if ids[i].Kind != ids[j].Kind {
			return ids[i].Kind < ids[j].Kind
		}
		return ids[i].Name < ids[j].Name
	})

	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteString("\n")
		}
		switch id.Kind {
		case action.KindFilesystem:
			b.WriteString("- filesystem: detached filesystem action for list/read_range/search\n")
			b.WriteString("  example list:\n")
			b.WriteString("```filesystem\n")
			b.WriteString("{\"method\":\"list\",\"path\":\".\"}\n")
			b.WriteString("```\n")
			b.WriteString("  example read_range:\n")
			b.WriteString("```filesystem\n")
			b.WriteString("{\"method\":\"read_range\",\"path\":\"go.mod\",\"start_line\":1,\"line_count\":21}\n")
			b.WriteString("```\n")
			b.WriteString("  example search:\n")
			b.WriteString("```filesystem\n")
			b.WriteString("{\"method\":\"search\",\"path\":\".\",\"filename_regex\":\".*\\\\.go$\",\"content\":\"needle\"}\n")
			b.WriteString("```\n")
		case action.KindTerminal:
			b.WriteString("- terminal: detached terminal action that executes content in either a new terminal or an existing pid\n")
			b.WriteString("  exactly one of terminal_type or pid is required.\n")
			b.WriteString("  when using an existing terminal pid, prefer setting <next_wake> to at least 2s so command output has time to arrive unless you have a specific reason to wake sooner.\n")
			b.WriteString("  when creating a new terminal with terminal_type, prefer setting <next_wake> to at least 4s because startup and first output usually take longer.\n")
			b.WriteString("  example new terminal:\n")
			b.WriteString("```terminal\n")
			b.WriteString(renderTerminalCreateJSONExample() + "\n")
			b.WriteString("```\n")
			b.WriteString("  example existing terminal:\n")
			b.WriteString("```terminal\n")
			b.WriteString("{\"pid\":1234,\"content\":\"dir\"}\n")
			b.WriteString("```\n")
		case action.KindFinish:
			b.WriteString("- finish: mark your current task finished with a reason\n")
			b.WriteString("  you need to mark your state as `idle` when using this action.\n")
			b.WriteString("  example:\n")
			b.WriteString("```finish\n")
			b.WriteString("{\"reason\":\"...\"}\n")
			b.WriteString("```\n")
		case action.KindAddChild:
			b.WriteString("- add_child: create a new child task under the focused task\n")
			b.WriteString("  fields: summary(required), acceptance(optional), priority(optional), deps(optional), scope(optional), notes(optional), splittable(optional, default false for new child tasks)\n")
			b.WriteString("  if work naturally decomposes into several independent semantic subproblems, you may emit multiple add_child actions in one reply.\n")
			b.WriteString("  example:\n")
			b.WriteString("```add_child\n")
			b.WriteString("{\"summary\":\"实现配置加载\",\"acceptance\":\"可从配置文件读取并通过现有测试\",\"deps\":[123],\"splittable\":false}\n")
			b.WriteString("```\n")
		case action.KindPatch:
			b.WriteString("- patch: request a patch to the focused task itself; use this only for task metadata updates, not for creating tree children\n")
			b.WriteString("  patch schema is task.Patch (fields optional): summary, acceptance, priority, deps, scope, splittable, append_notes\n")
			b.WriteString("  patch never creates semantic child tasks; use add_child for that.\n")
			b.WriteString("  example:\n")
			b.WriteString("```patch\n")
			b.WriteString("{\"task_id\": 123, \"patch\": {\"append_notes\": [\"need supervisor decision on compatibility path\"]}}\n")
			b.WriteString("```\n")
		case action.KindSay:
			b.WriteString("- say: send a non-blocking message to a child task's agent\n")
			b.WriteString("  when a child is idle or requests your decision, prefer this to reply and get it back to work.\n")
			b.WriteString("  example:\n")
			b.WriteString("```say\n")
			b.WriteString("{\"target_task_id\": 123, \"message\": \"...\"}\n")
			b.WriteString("```\n")
		case action.KindStop:
			b.WriteString("- stop: gracefully stop/pause this agent at a safe point\n")
			b.WriteString("  example:\n")
			b.WriteString("```stop\n")
			b.WriteString("{\"target_task_id\": 123, \"reason\": \"...\"}\n")
			b.WriteString("```\n")
		case action.KindKill:
			b.WriteString("- kill: emergency terminate this agent\n")
			b.WriteString("  example:\n")
			b.WriteString("```kill\n")
			b.WriteString("{\"target_task_id\": 123, \"reason\": \"...\"}\n")
			b.WriteString("```\n")
		default:
			b.WriteString(fmt.Sprintf("- %s/%s\n", id.Kind, id.Name))
			b.WriteString("  example:\n")
			b.WriteString(fmt.Sprintf("```%s\n", id.Kind))
			b.WriteString("{}\n")
			b.WriteString("```\n")
		}
	}
	return strings.TrimRight(b.String(), "\\n")
}

func renderTerminalCreateJSONExample() string {
	example := map[string]any{"terminal_type": defaultPromptTerminalShell(), "content": "dir"}
	b, err := json.Marshal(example)
	if err != nil {
		return `{"terminal_type":"powershell.exe","content":"dir"}`
	}
	return string(b)
}

func defaultPromptTerminalShell() string {
	if strings.EqualFold(strings.TrimSpace(runtime.GOOS), "windows") {
		return "powershell.exe"
	}
	return "/bin/sh"
}
