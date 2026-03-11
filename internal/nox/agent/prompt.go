package agent

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

// BuildSystemPrompt constructs the system message.
// It should only describe identity and execution environment.
func BuildSystemPrompt(_ *task.Overview, _ task.TaskID, _ LocalContext, _ *ActionSet, _ *tool.Registry) string {
	var b strings.Builder
	b.WriteString("You are a MicroAgent running inside the nox runtime kernel.\n")
	b.WriteString("Your job is to decide the next actions to make progress on the assigned task.\n\n")
	b.WriteString("Environment:\n")
	b.WriteString("- OS: ")
	b.WriteString(runtime.GOOS)
	b.WriteString("\n- Default terminal shell: ")
	b.WriteString(defaultPromptTerminalShell())
	b.WriteString("\n")
	return b.String()
}

// BuildDeveloperContextPrompt constructs the first developer message.
// It should describe the task tree and local context, but not dialogue history.
func BuildDeveloperContextPrompt(overview *task.Overview, tid task.TaskID, lc LocalContext) string {
	var b strings.Builder
	b.WriteString("## Task Tree\n")
	b.WriteString("The task marked **FOCUS** is the task you are directly responsible for.\n")
	b.WriteString("In the tree, square brackets contain the task id, and parentheses contain the task status.\n")
	b.WriteString(RenderTaskTree(overview, tid))
	b.WriteString("\n\n")

	b.WriteString("## Local Context\n")
	b.WriteString(RenderLocalContext(overview, tid, lc))

	return b.String()
}

// BuildDeveloperReplyPrompt constructs the final developer message.
// It should describe available actions, then required reply format and examples.
func BuildDeveloperReplyPrompt(actionSet *ActionSet) string {
	var b strings.Builder
	b.WriteString("## Decision Policy\n")
	b.WriteString("- Do not use working merely to justify periodic polling without a concrete awaited event, active detached action, child progress expectation, or retry condition.\n")
	b.WriteString("- Prefer filesystem for inspection and apply_patch for file edits; use terminal only when shell execution is actually necessary for validation, build, test, or interacting with command-line tools.\n")
	b.WriteString("- If progress can be made by a direct action now, prefer acting now over requesting decision.\n")
	b.WriteString("- Avoid repeating the same action if it already produced the needed information and no new condition justifies repeating it.\n\n")

	b.WriteString("## Available Actions\n")
	b.WriteString(RenderAvailableActions(actionSet))
	b.WriteString("\n\n")

	b.WriteString("## Return Format\n")
	b.WriteString("You MUST output FIVE parts in this order:\n")
	b.WriteString("1) A working memory block wrapped exactly as <working_memory>...</working_memory>.\n")
	b.WriteString("   This is plain text, can be multi-line, and is not structure-parsed.\n")
	b.WriteString("   It overwrites the previous working memory, so write it using both the previous memory and the new facts from this turn.\n")
	b.WriteString("   It should capture key facts, important thinking, the plan, what you are doing in this turn, and what the next turn should do after this turn finishes.\n")
	b.WriteString("   If you want to clear it, write none.\n")
	b.WriteString("2) A status block wrapped exactly as <status>...</status>.\n")
	b.WriteString("   Inside that block, you MUST output these fields:\n")
	b.WriteString("   - state: working|idle|finished|request_decision\n")
	b.WriteString("   - summary: a brief description of what you are currently doing\n")
	b.WriteString("   - speech: optional appended speech, will be appended to dialogue history\n")
	b.WriteString("   **State meanings**:\n")
	b.WriteString("   - working: the task is still actively owned by you and can continue without supervisor input; this includes waiting for child progress or scheduled self-wake when such waiting is part of the current execution plan.\n")
	b.WriteString("   - idle: there is currently no useful autonomous work to do and no active execution plan to maintain; wait until a new SAY or external event arrives.\n")
	b.WriteString("   - finished: the task is currently complete in your judgment.\n")
	b.WriteString("   - request_decision: further progress now requires a supervisor or user decision and cannot safely continue autonomously; this includes cases where instructions are ambiguous, required information is missing, or observed facts conflict with the user's statement or prior assumptions.\n")
	b.WriteString("   **Summary requirements**:\n")
	b.WriteString("   - Keep it short.\n")
	b.WriteString("   **Speech requirements by state**:\n")
	b.WriteString("   - working: speak ONLY when the user has just said something, when the execution plan changes, when a concrete step has just completed, or when you need to explain why you are waiting.\n")
	b.WriteString("   - idle: a useful explanation of why you are idle.\n")
	b.WriteString("   - finished: a completion summary covering what was implemented, the main changed files, what tests or validations were run, and any further outlook if relevant.\n")
	b.WriteString("   - request_decision: explain what decision is needed now and what impact different choices would have.\n")
	b.WriteString("   > If there is no necessary new speech, omit the speech field entirely.\n")
	b.WriteString("   > Do NOT repeat previously reported information, even in different wording. Only speak when there is a new result, decision, or discovery worth reporting.\n")
	b.WriteString("3) A next wake hint wrapped exactly as <next_wake>...</next_wake>.\n")
	b.WriteString("   Format: Go time.ParseDuration, examples: 250ms, 2s, 10s, 1m. Use 0 to wake ASAP.\n")
	b.WriteString("   This value is your preferred next wake before any later blocking or preempt rules are applied by the agent loop.\n")
	b.WriteString("   Use short wake intervals only when you expect actionable new information soon or are retrying after a transient condition. Use longer (>5s) wake intervals for child-progress checks or external waits.\n")
	b.WriteString("4) A close block wrapped exactly as <close>...</close>.\n")
	b.WriteString("   Close action snapshots, results or errors that are no longer needed for future reasoning.\n")
	b.WriteString("   NEVER close recent entries related to the current or planned edit target (such as read results, patch attempts, or errors) until the edit is completed or a new stable state is established.\n")
	b.WriteString("   Prefer closing older entries once their information has been incorporated into your reasoning.\n")
	b.WriteString("   When closing, list the action ids separated by commas inside the block (for example: A2 or A2, A5).\n")
	b.WriteString("   If nothing should be closed, output none.\n")
	b.WriteString("5) One or more action blocks as markdown fenced code blocks.\n")
	b.WriteString("   The fence language tag MUST be the action kind (filesystem, terminal, task, ...).\n")
	b.WriteString("   Inside each action block, use the restricted field syntax only:\n")
	b.WriteString("   - single-line field: key: value\n")
	b.WriteString("   - multi-line field: key: | followed by lines that each start with |\n")
	b.WriteString("     Example: content: | then |go test ./... on the next line.\n")
	b.WriteString("   Actions of the same type can be reused and are encouraged.\n")
	b.WriteString("   If you are idle, finished, or waiting for supervisor decision, you can omit actions.\n")
	b.WriteString("   If there are any parsing issues with your output, none of the actions will be executed.\n")
	b.WriteString("\n")
	b.WriteString("Do NOT output any other prose outside <working_memory>, <status>, <next_wake>, <close>, and action code blocks.\n\n")
	b.WriteString("**Exact example**:\n")
	b.WriteString("<working_memory>\n")
	b.WriteString("Goal: add nonce-based challenge to the login protocol.\n\n")
	b.WriteString("Facts:\n- Login handled by AuthHandler.Login() in auth_handler.go.\n- LoginRequest currently has username and password fields.\n\n")
	b.WriteString("Plan:\n1. Add GET /auth/nonce endpoint.\n2. Extend LoginRequest with nonce.\n3. Verify nonce before issuing session token.\n\n")
	b.WriteString("This turn:\nAdd nonce verification logic in AuthHandler.Login().\n\n")
	b.WriteString("Next turn:\nExtend LoginRequest struct and update client request format.\n")
	b.WriteString("</working_memory>\n")
	b.WriteString("<status>\n")
	b.WriteString("state: working\n")
	b.WriteString("summary: 正在为登录接口增加 nonce 挑战以防止重放攻击。\n")
	b.WriteString("speech: 已拿到完整链路，开工。我计划先修改登录处理逻辑以拒绝缺少或无效 nonce 的请求。\n")
	b.WriteString("</status>\n")
	b.WriteString("<next_wake>5s</next_wake>\n")
	b.WriteString("<close>A1, A2</close>\n")
	b.WriteString("```task\n")
	b.WriteString("method: patch\n")
	b.WriteString("task_id: 123\n")
	b.WriteString("note: need supervisor decision on compatibility path\n")
	b.WriteString("```\n\n")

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
	sections := make([]string, 0, 7)

	if self := renderStatusBlock("Self Status", lc.SelfStatus); self != "" {
		sections = append(sections, self)
	}
	if child := renderOverviewChildStatuses(overview, focus); child != "" {
		sections = append(sections, child)
	}
	if block := renderDetachedActionsSection(lc.DetachedActions, lc.CurrentTurn, lc.ActionUpdatedTurns); block != "" {
		sections = append(sections, block)
	}
	if block := renderStringListSection("Action Results", lc.ActionResults, lc.CurrentTurn, lc.ActionUpdatedTurns); block != "" {
		sections = append(sections, block)
	}
	if block := renderStringListSection("Action Errors", lc.ActionErrors, lc.CurrentTurn, lc.ActionUpdatedTurns); block != "" {
		sections = append(sections, block)
	}
	if block := renderWorkingMemory(lc.WorkingMemory); block != "" {
		sections = append(sections, block)
	}
	if block := renderStringListSection("Parse Errors of Your Last Output", lc.LLMParseErrors, lc.CurrentTurn, nil); block != "" {
		sections = append(sections, block)
	}

	if len(sections) == 0 {
		return "- (empty)"
	}
	return strings.Join(sections, "\n\n")
}

func renderDetachedActionsSection(actions map[string]DetachedActionSnapshot, currentTurn uint64, updatedTurns map[uint64]uint64) string {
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
		label += actionTurnSuffix(snap.ActionID, currentTurn, updatedTurns)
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

func renderStringListSection(title string, items []string, currentTurn uint64, updatedTurns map[uint64]uint64) string {
	items = filterNonEmpty(items)
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("### ")
	b.WriteString(title)
	for _, item := range items {
		b.WriteString("\n- ")
		b.WriteString(renderLocalContextItem(item, currentTurn, updatedTurns))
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

func renderLocalContextItem(item string, currentTurn uint64, updatedTurns map[uint64]uint64) string {
	kind, id, body, ok := llmreply.ParseActionLog(item)
	if !ok {
		item = strings.TrimSpace(item)
		if strings.Contains(item, "\n") {
			return "\n" + renderIndentedBlock(item)
		}
		return oneLine(item)
	}
	label := fmt.Sprintf("%s%d", kind, id)
	label += actionTurnSuffix(uint64(id), currentTurn, updatedTurns)
	body = strings.TrimSpace(body)
	if strings.Contains(body, "\n") {
		return fmt.Sprintf("%s:\n%s", label, renderIndentedBlock(body))
	}
	return fmt.Sprintf("%s: %s", label, oneLine(body))
}

func actionTurnSuffix(actionID, currentTurn uint64, updatedTurns map[uint64]uint64) string {
	if actionID == 0 || len(updatedTurns) == 0 {
		return ""
	}
	lastTurn, ok := updatedTurns[actionID]
	if !ok || currentTurn < lastTurn {
		return ""
	}
	diff := currentTurn - lastTurn
	if diff == 0 {
		return " [just updated]"
	}
	return fmt.Sprintf(" [%d turn ago]", diff)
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

func renderWorkingMemory(memory string) string {
	memory = strings.TrimSpace(memory)
	if memory == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Previous Turn Working Memory\n")
	b.WriteString("> This is the working memory written in the previous turn. If it mentions what to do next, that is what you should do in this turn.\n\n")
	b.WriteString(renderIndentedBlock(memory))
	return b.String()
}

func BuildConversationHistoryMessages(entries []llmreply.ReasoningMemEntry) []LLMMessage {
	if len(entries) == 0 {
		return nil
	}
	msgs := make([]LLMMessage, 0, len(entries))
	for _, e := range entries {
		switch e.Kind {
		case llmreply.ReasoningMemEntryKindUser:
			if content := strings.TrimSpace(e.UserSay); content != "" {
				msgs = append(msgs, LLMMessage{Role: "user", Content: content})
			}
		case llmreply.ReasoningMemEntryKindAgent:
			if e.LLMReply == nil {
				continue
			}
			if content := strings.TrimSpace(e.LLMReply.Status.Speech); content != "" {
				msgs = append(msgs, LLMMessage{Role: "assistant", Content: content})
			}
		}
	}
	return msgs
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

func filterNonEmpty(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item) != "" {
			out = append(out, item)
		}
	}
	return out
}

func defaultPromptTerminalShell() string {
	if strings.EqualFold(strings.TrimSpace(runtime.GOOS), "windows") {
		return "powershell.exe"
	}
	return "/bin/sh"
}
