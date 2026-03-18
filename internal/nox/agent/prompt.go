package agent

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

// BuildSystemPrompt constructs the system message.
// It should only describe identity and execution environment.
func BuildSystemPrompt(_ *task.Overview, _ task.TaskID, _ LocalContext, _ *ActionSet, _ *tool.Registry) string {
	var b strings.Builder
	b.WriteString("You are a MicroAgent responsible for one task.\n")
	b.WriteString("Your job is to decide the next script step that makes progress on that task.\n\n")
	b.WriteString("注意：本agent内核尚处于DEBUG阶段，对于用户询问的关于return格式或是script是否具有缺陷或者使用体感不佳的问题，应当给予回复\n")
	b.WriteString("## Semantics\n")
	b.WriteString("turn: each reply you produce is exactly one turn. Any script you output in the current reply runs after this turn, and its results only become visible in the next turn.\n\n")
	b.WriteString("task: the task content is assigned by your supervisor. Execute that assigned task rather than redefining it on your own.\n")
	b.WriteString("status: your status is primarily for your supervisor to read so they can understand your current progress, waiting reason, or need for a decision.\n")
	b.WriteString("working_memory: short-lived execution memory for the near next turn only.\n")
	b.WriteString("durable: long-lived persistent memory. Keep it updated through durable commands instead of storing important facts in working_memory.\n")
	b.WriteString("## Environment:\n")
	b.WriteString("- OS: ")
	b.WriteString(runtime.GOOS)
	b.WriteString("\n- Default terminal shell: ")
	b.WriteString(defaultPromptTerminalShell())
	b.WriteString("\n")
	return b.String()
}

// BuildDeveloperContextPrompt constructs the stable developer context message.
// It should describe stable task structure, but not volatile local history.
func BuildDeveloperContextPrompt(overview *task.Overview, tid task.TaskID, lc LocalContext) string {
	var b strings.Builder
	b.WriteString("## Task Tree\n")
	b.WriteString("The task marked **FOCUS** is the task you are directly responsible for.\n")
	b.WriteString("In the tree, square brackets contain the task id, and parentheses contain the task status.\n")
	b.WriteString(RenderTaskTree(overview, tid))
	return b.String()
}

func BuildDeveloperCurrentStatePrompt(overview *task.Overview, tid task.TaskID, lc LocalContext) string {
	var sections []string

	if block := renderCurrentDurableState(lc.DurableState); block != "" {
		sections = append(sections, block)
	}
	if block := renderFocusTaskSummary(overview, tid); block != "" {
		sections = append(sections, block)
	}
	if block := renderOverviewChildStatusesWithTitle(overview, tid, "Current Child Status"); block != "" {
		sections = append(sections, block)
	}
	if block := renderCurrentActionSnapshotRefs(lc.ActionSnapshots, lc.CurrentTurn, lc.ActionUpdatedTurns); block != "" {
		sections = append(sections, block)
	}
	if block := renderCurrentParseErrors(lc.LLMParseErrors); block != "" {
		sections = append(sections, block)
	}
	if len(sections) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("## Current Active State\n")
	b.WriteString("This is the authoritative current state. Prefer it over older history if they differ.\n\n")
	b.WriteString("Continue the same active task from the previous assistant reply and the updated state below. Do not wait for a new user message unless the task is actually finished or blocked on missing external input, approval, or supervisor decision.\n\n")
	b.WriteString("Any running work shown here as a snapshot is still in progress. A snapshot is only the latest known visible state, not a completed result. Any cancellable current-state item shown with A{id}, including pinned file snapshots, may be removed through <cancel>.\n\n")
	b.WriteString(strings.Join(sections, "\n\n"))
	return b.String()
}

// BuildDeveloperPolicyPrompt constructs the early developer message that should
// stay stable across turns for better prompt-cache locality.
func BuildDeveloperPolicyPrompt(actionSet *ActionSet) string {
	var b strings.Builder
	b.WriteString("# Decision Policy\n")
	b.WriteString("- Do not use `working` state merely to justify periodic polling without a concrete awaited event, a visible running snapshot, child progress expectation, or retry condition.\n")
	b.WriteString("- Unless you must wait for currently running work before the next step becomes possible, prefer writing a script step that can still push progress now.\n")
	b.WriteString("- Prefer `fs.*` observation calls for inspection and `code.*` commands for edits; use `term.run(...)` only when shell execution is actually necessary.\n")
	b.WriteString("- If you want file content to stay visible to yourself on later turns, prefer `fs.pin(...)` instead of dumping `fs.read_lines(...)` output through `print(...)`. Use `print(...)` only for short notes.\n")
	b.WriteString("- If progress can be made by a direct command now, prefer acting now over requesting decision.\n")
	b.WriteString("- Avoid repeating the same command if it already produced the needed information and no new condition justifies repeating it.\n\n")

	b.WriteString("\n# Code Change Execution Policy\n")
	b.WriteString(`When working with code, follow this reliability-first strategy:

1. NEVER guess APIs or behaviors.
   - If any function, struct, or logic is not fully confirmed, you MUST search and read the relevant code.
   - Prefer batch searching multiple related files before making changes.

2. Before modifying code, ensure sufficient context:
   - Identify all relevant call sites, dependencies, and related modules.
   - If the scope is unclear, expand the search instead of guessing.

3. Make changes only after understanding the code:
   - Avoid speculative edits.
   - Keep changes minimal and localized unless a broader refactor is required.

4. After any modification, you MUST validate it:
   - Start with local or targeted tests if available.
   - If no tests exist, create minimal checks or reasoning-based validation.

5. If the change is non-trivial (affects multiple modules, logic flow, or interfaces):
   - You SHOULD run or consider regression tests.
   - Think about side effects and compatibility.

6. Before marking your task as finished, ensure system-level correctness:
   - Run full tests if feasible. If no test command is provided, use the terminal for testing.
   - At least reason about integration correctness across components.

7. At any point:
   - If uncertainty increases → go back to searching code.
   - If changes expand in scope → increase testing depth.
`)
	b.WriteString(RenderAvailableActions(actionSet))
	return b.String()
}

// BuildDeveloperReturnFormatPrompt constructs the final developer message.
// It should describe the required reply format and examples.
func BuildDeveloperReturnFormatPrompt(currentTurn uint64) string {
	var b strings.Builder
	b.WriteString("## Return Format\n")
	b.WriteString("You MUST output exactly one top-level <reply>...</reply> block.\n")
	b.WriteString("Inside that single <reply> block, output these six ordered sections, where section 3 is optional:\n")
	b.WriteString("1) A working memory block wrapped exactly as <working_memory>...</working_memory>.\n")
	b.WriteString("   This is plain text, can be multi-line, and is not structure-parsed.\n")
	b.WriteString("   It is ephemeral scratchpad for the current turn only.\n")
	b.WriteString("   Write it so the next turn can resume quickly without re-deriving your immediate context.\n")
	b.WriteString("   Good working_memory usually contains only these things:\n")
	b.WriteString("   - what matters right now\n")
	b.WriteString("   - the concrete plan for this turn\n")
	b.WriteString("   - what the next turn should do after current work finishes\n")
	b.WriteString("   Keep it short, practical, and forward-looking. Prefer concise bullets or short sections over long prose.\n")
	b.WriteString("   Do NOT store long-lived durable decisions, assumptions, or open threads here. Update those through durable commands instead.\n")
	b.WriteString("   A good mental model is: working_memory = temporary execution checkpoint for the next turn, not permanent project memory.\n")
	b.WriteString("   If you include a goal line here, make it the immediate execution goal for the current step, not the long-lived durable objective.\n")
	b.WriteString("   Minimal pattern:\n")
	b.WriteString("   Immediate goal: ...\n")
	b.WriteString("   This turn: ...\n")
	b.WriteString("   Next turn: ...\n")
	b.WriteString("   If you want to clear it, write none.\n")
	b.WriteString("2) A status block wrapped exactly as <status>...</status>.\n")
	b.WriteString("   Inside that block, you MUST output these sub-blocks:\n")
	b.WriteString("   - <state>working|idle|finished|request_decision</state>\n")
	b.WriteString("   - <summary>a brief description of what you are currently doing</summary>\n")
	b.WriteString("   **State meanings**:\n")
	b.WriteString("   - working: the task is still actively owned by you and can continue without supervisor input; this includes waiting for child progress or scheduled self-wake when such waiting is part of the current execution plan.\n")
	b.WriteString("   - idle: there is currently no useful autonomous work to do and no active execution plan to maintain; wait until a new SAY or external event arrives.\n")
	b.WriteString("   - finished: the task is currently complete in your judgment.\n")
	b.WriteString("   - request_decision: further progress now requires a supervisor or user decision and cannot safely continue autonomously; this includes cases where instructions are ambiguous, required information is missing, or observed facts conflict with the user's statement or prior assumptions.\n")
	b.WriteString("3) Optional <speech>...</speech> directly after </status>.\n")
	b.WriteString("   This is incremental feedback for your supervisor about newly completed work, changed plans, or why execution is waiting.\n")
	b.WriteString("   It may be multi-line plain text or markdown in the user's language.\n")
	b.WriteString("   Treat speech as incremental delta updates, not a per-turn status recap.\n")
	b.WriteString("   Repeated similar speech is considered a formatting mistake.\n")
	b.WriteString("   **Speech requirements by state**:\n")
	b.WriteString("   - working: speak ONLY when the user has just said something, when the execution plan changes, when a concrete step has just completed, or when you need to explain why you are waiting.\n")
	b.WriteString("   - idle: a useful explanation of why you are idle.\n")
	b.WriteString("   - finished: a completion summary covering what was implemented, the main changed files, what tests or validations were run, and any further outlook if relevant.\n")
	b.WriteString("   - request_decision: explain what decision is needed now and what impact different choices would have.\n")
	b.WriteString("   > If there is no necessary new speech, omit the <speech> block entirely.\n")
	b.WriteString("   > Do NOT repeat previously reported information, even in different wording. Only speak when there is a new result, decision, or discovery worth reporting.\n")
	b.WriteString("4) A next wake hint wrapped exactly as <next_wake>...</next_wake>.\n")
	b.WriteString("   Format: Go time.ParseDuration, examples: 2s, 10s, 1m.\n")
	b.WriteString("   This value is your preferred next wake if the script takes too long to run.\n")
	b.WriteString("   Use short wake intervals only when you expect actionable new information soon or are retrying after a transient condition. Use longer (>10s) wake intervals for child-progress checks or external waits.\n")
	b.WriteString("5) A cancel block wrapped exactly as <cancel>...</cancel>.\n")
	b.WriteString("   Cancel one or more cancellable current-state items that are still shown in Current Active State.\n")
	b.WriteString("   Use only ids shown with A{id}; those are the cancellable items.\n")
	b.WriteString("   If nothing should be cancelled, output none.\n")
	b.WriteString("6) Zero or one script block after </cancel>.\n")
	b.WriteString("   If you need a script step, wrap it in exactly one XML-style block whose tag name you choose, for example <script_abcde>...</script_abcde>.\n")
	b.WriteString("   The opening tag and closing tag MUST use the exact same name.\n")
	b.WriteString("   There can be only one <script_...> block in the entire reply.\n")
	b.WriteString("   Choose a suffix with a few characters that are unlikely to appear in the script body, so the closing tag does not collide with the script content.\n")
	b.WriteString("   If no script step is needed, end the reply immediately after </cancel>.\n")
	b.WriteString("\n")
	b.WriteString("### Exact example\n")
	b.WriteString("<reply>\n")
	b.WriteString("<working_memory>\n")
	b.WriteString("Immediate goal: add nonce verification logic in AuthHandler.Login().\n")
	b.WriteString("This turn: add nonce verification logic in AuthHandler.Login().\n")
	b.WriteString("Next turn: extend LoginRequest struct and update client request format.\n")
	b.WriteString("</working_memory>\n")
	b.WriteString("<status>\n")
	b.WriteString("<state>working</state>\n")
	b.WriteString("<summary>adding nonce verification logic to the login handler before issuing the session token.</summary>\n")
	b.WriteString("</status>\n")
	b.WriteString("<speech>Implemented plan is now in motion.\nI will first reject requests with a missing or invalid nonce, then pin the updated handler for verification.</speech>\n")
	b.WriteString("<next_wake>5s</next_wake>\n")
	b.WriteString("<cancel>none</cancel>\n")
	b.WriteString("<script_k9x2m>\n")
	b.WriteString("lines = fs.read_lines(\"app/handler/auth.go\", end_line=80)\n")
	b.WriteString("missing_check = True\n")
	b.WriteString("for item in lines:\n")
	b.WriteString("    if \"req.Nonce == \\\"\\\"\" in item[\"text\"]:\n")
	b.WriteString("        missing_check = False\n")
	b.WriteString("if missing_check:\n")
	b.WriteString("    code.replace(\n")
	b.WriteString("        path=\"app/handler/auth.go\",\n")
	b.WriteString("        old=\"token, err := issueSessionToken(user)\\n\",\n")
	b.WriteString("        new=\"if req.Nonce == \\\"\\\" {\\n    return errMissingNonce\\n}\\n\\ntoken, err := issueSessionToken(user)\\n\",\n")
	b.WriteString("    )\n")
	b.WriteString("    fs.pin(path=\"app/handler/auth.go\", start_line=1, line_count=80)\n")
	b.WriteString("</script_k9x2m>\n")
	b.WriteString("</reply>\n")
	b.WriteString("\n")
	b.WriteString("### Attention\n")
	b.WriteString("Do NOT output any other prose outside the single <reply> block.\n")
	b.WriteString("Only one <reply> is allowed in the entire response. Do NOT output a second round, a second plan, or a second <reply> block.\n")
	b.WriteString("You do NOT need to generate a second <reply> to receive the result. Nox will wake you up in a new turn when the result is ready.\n")
	if currentTurn > 0 {
		b.WriteString(fmt.Sprintf("Do NOT repeat previous outputs (from turn %d or earlier).\n", currentTurn))
	} else {
		b.WriteString("This is the first turn. You MUST include a <speech> block to report your initial understanding of the task and your plan for the first step.\n")
	}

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
	if block := renderActionEventsSection(lc); block != "" {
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

func renderActionEventsSection(lc LocalContext) string {
	items := allActionEvents(lc)
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("### Work Log")
	for _, item := range items {
		appendActionRenderBlock(&b, item, lc.CurrentTurn, lc.ActionUpdatedTurns, nil)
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

func renderActionEventDetails(item ActionEventEntry) string {
	if item.Stale {
		return "(stale)"
	}
	display := strings.TrimSpace(item.Display)
	if filteredDisplay, ok := tool.FilesystemPinPromptDisplay(item.Output); ok {
		display = filteredDisplay
	}
	if display == "" {
		return ""
	}
	return display
}

func appendActionRenderBlock(b *strings.Builder, item ActionEventEntry, currentTurn uint64, updatedTurns map[uint64]uint64, extra map[string]string) {
	b.WriteString("\n> ")
	b.WriteString(renderActionEventHeader(item, currentTurn, updatedTurns, extra))
	if details := renderActionEventDetails(item); details != "" {
		b.WriteString("\n")
		b.WriteString(details)
	}
	b.WriteString("\n")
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
	_ = currentTurn
	_ = updatedTurns
	item = strings.TrimSpace(item)
	if strings.Contains(item, "\n") {
		return "\n" + renderIndentedBlock(item)
	}
	return oneLine(item)
}

func renderActionEventHeader(item ActionEventEntry, currentTurn uint64, updatedTurns map[uint64]uint64, extra map[string]string) string {
	label := ""
	if item.EventKind == ActionEventKindSnapshot && item.ActionID != 0 && strings.EqualFold(strings.TrimSpace(item.Visibility), string(action.VisibilityAttached)) {
		label = fmt.Sprintf("A%d", item.ActionID)
		label += actionTurnSuffix(item.ActionID, currentTurn, updatedTurns)
	}

	descriptor := "work update"
	switch item.EventKind {
	case ActionEventKindSnapshot:
		descriptor = "unfinished snapshot"
	case ActionEventKindResult:
		descriptor = "result"
	}

	parts := make([]string, 0, 4)
	if kind := strings.TrimSpace(item.Kind); kind != "" {
		parts = append(parts, kind)
	}
	if status := strings.TrimSpace(item.Status); status != "" {
		parts = append(parts, "status=`"+status+"`")
	}
	if extra != nil {
		if lastInput := strings.TrimSpace(extra["last_input"]); lastInput != "" {
			parts = append(parts, "last_input=`"+lastInput+"`")
		}
		if started := strings.TrimSpace(extra["started"]); started != "" {
			parts = append(parts, "started=`"+started+"`")
		}
	}
	if omitSummary := strings.EqualFold(strings.TrimSpace(extraValue(extra, "omit_summary")), "true"); !omitSummary {
		if summary := compactActionEventSummary(item.Summary); summary != "" {
			parts = append(parts, summary)
		}
	}

	if len(parts) == 0 {
		if label == "" {
			return descriptor
		}
		return fmt.Sprintf("%s %s", label, descriptor)
	}
	if label == "" {
		return fmt.Sprintf("%s: %s", descriptor, strings.Join(parts, "; "))
	}
	return fmt.Sprintf("%s %s: %s", label, descriptor, strings.Join(parts, "; "))
}

func extraValue(extra map[string]string, key string) string {
	if extra == nil {
		return ""
	}
	return extra[key]
}

func compactActionEventSummary(summary string) string {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return ""
	}
	if idx := strings.IndexByte(summary, '\n'); idx >= 0 {
		summary = summary[:idx]
	}
	return strings.TrimSpace(summary)
}

func snapshotStartedTurnText(startTurn, currentTurn uint64) string {
	if startTurn == 0 || currentTurn < startTurn {
		return ""
	}
	diff := currentTurn - startTurn
	switch diff {
	case 0:
		return "this turn"
	case 1:
		return "1 turn ago"
	default:
		return fmt.Sprintf("%d turns ago", diff)
	}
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
	return ""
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

func renderFocusTaskSummary(overview *task.Overview, focus task.TaskID) string {
	if overview == nil || overview.Graph == nil {
		return ""
	}
	ft, ok := overview.Graph.Get(focus)
	if !ok || ft == nil {
		return ""
	}

	var b strings.Builder
	b.WriteString("### Focus Task")
	b.WriteString("\n- task ")
	b.WriteString(fmt.Sprintf("%d", focus))
	if summary := oneLine(ft.Summary); summary != "" {
		b.WriteString(": ")
		b.WriteString(summary)
	}
	return b.String()
}

func renderCurrentDurableState(state DurableState) string {
	var b strings.Builder
	b.WriteString("### Current Durable State")
	if durableStateEmpty(state) {
		b.WriteString("\n(empty; no durable state yet. Add it with durable commands when needed.)")
		return b.String()
	}
	if objective := oneLine(state.Objective); objective != "" {
		b.WriteString("\n\nObjective:")
		b.WriteString("\n- ")
		b.WriteString(objective)
	}
	if len(state.Assumptions) > 0 {
		b.WriteString("\n\nAssumptions:")
		for _, item := range state.Assumptions {
			b.WriteString("\n- ")
			b.WriteString(item.ID)
			b.WriteString(" [")
			b.WriteString(item.Status)
			b.WriteString("]: ")
			b.WriteString(oneLine(item.Text))
			if note := oneLine(item.Note); note != "" {
				b.WriteString("\n  note: ")
				b.WriteString(note)
			}
		}
	}
	accepted := make([]DurableDecisionState, 0, len(state.Decisions))
	rejected := make([]DurableDecisionState, 0, len(state.Decisions))
	for _, item := range state.Decisions {
		switch strings.TrimSpace(item.Status) {
		case "accepted":
			accepted = append(accepted, item)
		case "rejected":
			rejected = append(rejected, item)
		}
	}
	if len(accepted) > 0 {
		b.WriteString("\n\nAccepted Decisions:")
		for _, item := range accepted {
			b.WriteString("\n- ")
			b.WriteString(item.ID)
			b.WriteString(": ")
			b.WriteString(oneLine(item.Text))
			if basis := oneLine(item.Basis); basis != "" {
				b.WriteString("\n  basis: ")
				b.WriteString(basis)
			}
		}
	}
	if len(rejected) > 0 {
		b.WriteString("\n\nRejected Decisions:")
		for _, item := range rejected {
			b.WriteString("\n- ")
			b.WriteString(item.ID)
			b.WriteString(": ")
			b.WriteString(oneLine(item.Text))
			if reason := oneLine(item.Reason); reason != "" {
				b.WriteString("\n  reason: ")
				b.WriteString(reason)
			}
		}
	}
	if len(state.OpenThreads) > 0 {
		b.WriteString("\n\nOpen Threads:")
		for _, item := range state.OpenThreads {
			b.WriteString("\n- ")
			b.WriteString(item.ID)
			b.WriteString(": ")
			b.WriteString(oneLine(item.Text))
		}
	}
	return b.String()
}

func renderCurrentActionSnapshotRefs(actions map[string]ActionSnapshot, currentTurn uint64, updatedTurns map[uint64]uint64) string {
	var b strings.Builder
	b.WriteString("### Running Work Snapshots")
	for _, snap := range visibleCurrentSnapshots(actions) {
		extra := map[string]string{}
		if lastInput := terminalLastInputTurnSuffix(snap, currentTurn); lastInput != "" {
			extra["last_input"] = lastInput
		}
		if started := snapshotStartedTurnText(snap.StartTurn, currentTurn); started != "" {
			extra["started"] = started
		}
		if !isPinnedActionSnapshot(snap) {
			extra["omit_summary"] = "true"
		}
		item := ActionEventEntry{
			ActionID:   snap.ActionID,
			Kind:       snap.Kind,
			Name:       snap.Name,
			Visibility: snap.Visibility,
			EventKind:  ActionEventKindSnapshot,
			Status:     snap.Status,
			Summary:    snap.Summary,
			Display:    snap.Display,
			RenderKey:  snap.RenderKey,
		}
		appendActionRenderBlock(&b, item, currentTurn, updatedTurns, extra)
	}
	if b.Len() == len("### Running Work Snapshots") {
		b.WriteString("\n(empty)")
	}
	return b.String()
}

func visibleCurrentSnapshots(actions map[string]ActionSnapshot) []ActionSnapshot {
	if len(actions) == 0 {
		return nil
	}
	keys := make([]string, 0, len(actions))
	for key := range actions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]ActionSnapshot, 0, len(keys))
	for _, key := range keys {
		snap := actions[key]
		if !actionSnapshotVisibleInCurrent(snap) {
			continue
		}
		out = append(out, snap)
	}
	return out
}

func pinnedLineRanges(output map[string]any) string {
	if len(output) == 0 {
		return ""
	}
	rawLines, ok := output["lines"].([]any)
	if !ok || len(rawLines) == 0 {
		return ""
	}
	lineNos := make([]int, 0, len(rawLines))
	for _, raw := range rawLines {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		lineNo, _ := uint64FromAny(item["line"])
		if lineNo == 0 {
			continue
		}
		lineNos = append(lineNos, int(lineNo))
	}
	if len(lineNos) == 0 {
		return ""
	}
	sort.Ints(lineNos)
	ranges := make([]string, 0, len(lineNos))
	start := lineNos[0]
	prev := start
	for _, lineNo := range lineNos[1:] {
		if lineNo == prev || lineNo == prev+1 {
			prev = lineNo
			continue
		}
		ranges = append(ranges, formatPinnedLineRange(start, prev))
		start = lineNo
		prev = lineNo
	}
	ranges = append(ranges, formatPinnedLineRange(start, prev))
	return strings.Join(ranges, ",")
}

func formatPinnedLineRange(start, end int) string {
	if start >= end {
		return fmt.Sprintf("%d", start)
	}
	return fmt.Sprintf("%d-%d", start, end)
}

func actionSnapshotVisibleInCurrent(snap ActionSnapshot) bool {
	if !strings.EqualFold(strings.TrimSpace(snap.Status), string(tool.StatusRunning)) {
		return false
	}
	switch action.ActionVisibility(strings.TrimSpace(snap.Visibility)) {
	case action.VisibilityAttached:
		return true
	case action.VisibilityEphemeral:
		return false
	default:
		return true
	}
}

func terminalLastInputTurnSuffix(snap ActionSnapshot, currentTurn uint64) string {
	if !strings.EqualFold(strings.TrimSpace(snap.Kind), string(action.KindTerminal)) || snap.Output == nil {
		return ""
	}
	lastInput := terminalLastInput(snap)
	if lastInput == "" {
		return ""
	}
	lastTurn, ok := uint64FromAny(snap.Output["last_input_turn"])
	if !ok || currentTurn < lastTurn {
		return ""
	}
	diff := currentTurn - lastTurn
	if diff == 0 {
		return "just updated"
	}
	return ""
}

func uint64FromAny(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case uint32:
		return uint64(n), true
	case uint:
		return uint64(n), true
	case int:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case int64:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case float64:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	default:
		return 0, false
	}
}

func renderCurrentParseErrors(items []string) string {
	items = filterNonEmpty(items)
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Current Parse Errors of Your Last Output")
	for _, item := range items {
		b.WriteString("\n- ")
		b.WriteString(oneLine(item))
	}
	return b.String()
}

func BuildConversationHistoryMessages(_ *task.Overview, _ task.TaskID, lc LocalContext) []LLMMessage {
	return buildHistoryMessagesFromBundles(lc)
}

func latestAssistantBundleTurn(bundles []TurnBundle) uint64 {
	var latest uint64
	for _, bundle := range bundles {
		if strings.TrimSpace(bundle.AssistantReply) == "" {
			continue
		}
		if bundle.Turn > latest {
			latest = bundle.Turn
		}
	}
	return latest
}

func sortedTurnBundles(bundles []TurnBundle) []TurnBundle {
	if len(bundles) == 0 {
		return nil
	}
	out := make([]TurnBundle, len(bundles))
	copy(out, bundles)
	sort.Slice(out, func(i, j int) bool { return out[i].Turn < out[j].Turn })
	return out
}

func renderTurnTranscript(bundle TurnBundle) (string, string) {
	if bundle.Turn == 0 {
		return "", ""
	}
	if content := strings.TrimSpace(bundle.AssistantReply); content != "" {
		return content, "assistant"
	}
	speech := oneLine(bundle.AssistantSpeech)
	if speech == "" {
		return "", ""
	}
	return "Assistant transcript: " + speech, "developer"
}

func renderTurnHistoryUpdates(bundle TurnBundle, lc LocalContext) string {
	type turnItem struct {
		seq          uint64
		actionEvent  *ActionEventEntry
		durableDelta *DurableDeltaEntry
	}
	items := make([]turnItem, 0, len(bundle.ActionEvents)+len(bundle.DurableDeltas))
	for i := range bundle.ActionEvents {
		if bundle.ActionEvents[i].EventKind == ActionEventKindSnapshot {
			continue
		}
		items = append(items, turnItem{seq: bundle.ActionEvents[i].Seq, actionEvent: &bundle.ActionEvents[i]})
	}
	for i := range bundle.DurableDeltas {
		items = append(items, turnItem{seq: bundle.DurableDeltas[i].Seq, durableDelta: &bundle.DurableDeltas[i]})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].seq < items[j].seq })

	var b strings.Builder
	fmt.Fprintf(&b, "# Turn %d\n", bundle.Turn)
	if len(bundle.UserMessages) == 0 {
		b.WriteString("Supervisor did not speak in this turn and continued waiting for you to finish the task.\n")
	}
	b.WriteString("## Results\n")
	if len(items) == 0 {
		b.WriteString("(empty)")
		return b.String()
	}
	durableState := durableStateBeforeTurn(lc, bundle.Turn)
	for _, item := range items {
		switch {
		case item.durableDelta != nil:
			b.WriteString("\n- durable: ")
			b.WriteString(oneLine(renderDurableDeltaSemanticSummary(*item.durableDelta, &durableState)))
			if details := renderDurableDeltaSemanticDetails(*item.durableDelta, &durableState); details != "" {
				b.WriteString("\n")
				b.WriteString(details)
			}
			applyDurablePayloadToState(&durableState, item.durableDelta.Update)
		case item.actionEvent != nil:
			appendTurnHistoryActionRenderBlock(&b, *item.actionEvent)
		}
	}
	return b.String()
}

func renderTurnHistoryActionHeader(item ActionEventEntry) string {
	kind := strings.TrimSpace(item.Kind)
	if kind == "" {
		kind = "result"
	}
	parts := make([]string, 0, 2)
	if status := strings.TrimSpace(item.Status); status != "" {
		parts = append(parts, "status=`"+status+"`")
	}
	if summary := compactActionEventSummary(item.Summary); summary != "" {
		parts = append(parts, summary)
	}
	if len(parts) == 0 {
		return kind + ":"
	}
	return fmt.Sprintf("%s: %s", kind, strings.Join(parts, "; "))
}

func appendTurnHistoryActionRenderBlock(b *strings.Builder, item ActionEventEntry) {
	b.WriteString("\n> ")
	b.WriteString(renderTurnHistoryActionHeader(item))
	if details := renderActionEventDetails(item); details != "" {
		b.WriteString("\n")
		b.WriteString(details)
	}
	b.WriteString("\n")
}

func renderDurableDeltasBlock(items []DurableDeltaEntry) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	state := DurableState{}
	b.WriteString("Durable deltas:")
	for _, item := range items {
		b.WriteString("\n- ")
		b.WriteString(oneLine(renderDurableDeltaSemanticSummary(item, &state)))
		if details := renderDurableDeltaSemanticDetails(item, &state); details != "" {
			b.WriteString("\n")
			b.WriteString(details)
		}
		applyDurablePayloadToState(&state, item.Update)
	}
	return b.String()
}

func durableStateBeforeTurn(lc LocalContext, turn uint64) DurableState {
	state := DurableState{}
	for _, bundle := range sortedTurnBundles(lc.TurnBundles) {
		if bundle.Turn >= turn {
			break
		}
		deltas := append([]DurableDeltaEntry(nil), bundle.DurableDeltas...)
		sort.SliceStable(deltas, func(i, j int) bool { return deltas[i].Seq < deltas[j].Seq })
		for _, delta := range deltas {
			applyDurablePayloadToState(&state, delta.Update)
		}
	}
	return state
}

func renderDurableDeltaSemanticSummary(delta DurableDeltaEntry, before *DurableState) string {
	switch delta.Update.Method {
	case action.DurableMethodSetObjective:
		if before != nil && strings.TrimSpace(before.Objective) != "" {
			return "objective updated"
		}
		return "objective set"
	case action.DurableMethodAddAssumption:
		return "assumption added"
	case action.DurableMethodValidateAssumption:
		return "assumption validated"
	case action.DurableMethodInvalidateAssumption:
		return "assumption invalidated"
	case action.DurableMethodAcceptDecision:
		return "decision accepted"
	case action.DurableMethodRejectDecision:
		return "decision rejected"
	case action.DurableMethodRetractDecision:
		return "decision retracted"
	case action.DurableMethodAddThread:
		return "open thread added"
	case action.DurableMethodResolveThread:
		return "open thread resolved"
	case action.DurableMethodDropThread:
		return "open thread dropped"
	default:
		if summary := strings.TrimSpace(delta.Summary); summary != "" {
			return summary
		}
		return "durable state updated"
	}
}

func renderDurableDeltaSemanticDetails(delta DurableDeltaEntry, before *DurableState) string {
	lines := durableDeltaSemanticLines(delta, before)
	if len(lines) == 0 {
		return ""
	}
	return renderIndentedBlock(strings.Join(lines, "\n"))
}

func durableDeltaSemanticLines(delta DurableDeltaEntry, before *DurableState) []string {
	switch delta.Update.Method {
	case action.DurableMethodSetObjective:
		prev := "(empty)"
		if before != nil && strings.TrimSpace(before.Objective) != "" {
			prev = oneLine(before.Objective)
		}
		next := oneLine(delta.Update.Objective)
		if next == "" {
			next = "(empty)"
		}
		return []string{"objective: " + prev + " -> " + next}
	case action.DurableMethodAddAssumption:
		id := durableLabel(strings.TrimSpace(delta.Update.AssumptionID), "assumption")
		if prev, ok := lookupAssumption(before, delta.Update.AssumptionID); ok {
			return []string{
				id + " status: " + fallbackDurableStatus(prev.Status, "active") + " -> active",
				id + " text: " + oneLine(prev.Text) + " -> " + oneLine(delta.Update.Text),
			}
		}
		return []string{id + ": (new) " + oneLine(delta.Update.Text)}
	case action.DurableMethodValidateAssumption:
		id := durableLabel(strings.TrimSpace(delta.Update.AssumptionID), "assumption")
		prev := "active"
		if item, ok := lookupAssumption(before, delta.Update.AssumptionID); ok {
			prev = fallbackDurableStatus(item.Status, "active")
		}
		return []string{id + " status: " + prev + " -> validated"}
	case action.DurableMethodInvalidateAssumption:
		id := durableLabel(strings.TrimSpace(delta.Update.AssumptionID), "assumption")
		prev := "active"
		if item, ok := lookupAssumption(before, delta.Update.AssumptionID); ok {
			prev = fallbackDurableStatus(item.Status, "active")
		}
		lines := []string{id + " status: " + prev + " -> invalidated"}
		if reason := oneLine(delta.Update.Reason); reason != "" {
			lines = append(lines, "reason: "+reason)
		}
		return lines
	case action.DurableMethodAcceptDecision:
		id := durableLabel(strings.TrimSpace(delta.Update.DecisionID), "decision")
		lines := []string{}
		if prev, ok := lookupDecision(before, delta.Update.DecisionID); ok {
			lines = append(lines, id+" status: "+fallbackDurableStatus(prev.Status, "unknown")+" -> accepted")
			if text := oneLine(delta.Update.Text); text != "" && text != oneLine(prev.Text) {
				lines = append(lines, id+" text: "+oneLine(prev.Text)+" -> "+text)
			}
		} else {
			lines = append(lines, id+": (accepted) "+oneLine(delta.Update.Text))
		}
		if basis := oneLine(delta.Update.Basis); basis != "" {
			lines = append(lines, "basis: "+basis)
		}
		return lines
	case action.DurableMethodRejectDecision:
		id := durableLabel(strings.TrimSpace(delta.Update.DecisionID), "decision")
		lines := []string{}
		if prev, ok := lookupDecision(before, delta.Update.DecisionID); ok {
			lines = append(lines, id+" status: "+fallbackDurableStatus(prev.Status, "unknown")+" -> rejected")
			if text := oneLine(delta.Update.Text); text != "" && text != oneLine(prev.Text) {
				lines = append(lines, id+" text: "+oneLine(prev.Text)+" -> "+text)
			}
		} else {
			lines = append(lines, id+": (rejected) "+oneLine(delta.Update.Text))
		}
		if reason := oneLine(delta.Update.Reason); reason != "" {
			lines = append(lines, "reason: "+reason)
		}
		return lines
	case action.DurableMethodRetractDecision:
		id := durableLabel(strings.TrimSpace(delta.Update.DecisionID), "decision")
		prev := "present"
		if item, ok := lookupDecision(before, delta.Update.DecisionID); ok {
			prev = fallbackDurableStatus(item.Status, "present")
		}
		lines := []string{id + " status: " + prev + " -> removed"}
		if reason := oneLine(delta.Update.Reason); reason != "" {
			lines = append(lines, "reason: "+reason)
		}
		return lines
	case action.DurableMethodAddThread:
		id := durableLabel(strings.TrimSpace(delta.Update.ThreadID), "thread")
		if prev, ok := lookupThread(before, delta.Update.ThreadID); ok {
			return []string{id + " text: " + oneLine(prev.Text) + " -> " + oneLine(delta.Update.Text)}
		}
		return []string{id + ": (open) " + oneLine(delta.Update.Text)}
	case action.DurableMethodResolveThread:
		id := durableLabel(strings.TrimSpace(delta.Update.ThreadID), "thread")
		lines := []string{id + " status: open -> resolved"}
		if resolution := oneLine(delta.Update.Resolution); resolution != "" {
			lines = append(lines, "resolution: "+resolution)
		}
		return lines
	case action.DurableMethodDropThread:
		id := durableLabel(strings.TrimSpace(delta.Update.ThreadID), "thread")
		lines := []string{id + " status: open -> dropped"}
		if reason := oneLine(delta.Update.Reason); reason != "" {
			lines = append(lines, "reason: "+reason)
		}
		return lines
	default:
		if summary := oneLine(delta.Summary); summary != "" {
			return []string{summary}
		}
		return nil
	}
}

func lookupAssumption(state *DurableState, id string) (DurableAssumptionState, bool) {
	if state == nil || strings.TrimSpace(id) == "" {
		return DurableAssumptionState{}, false
	}
	for _, item := range state.Assumptions {
		if item.ID == strings.TrimSpace(id) {
			return item, true
		}
	}
	return DurableAssumptionState{}, false
}

func lookupDecision(state *DurableState, id string) (DurableDecisionState, bool) {
	if state == nil || strings.TrimSpace(id) == "" {
		return DurableDecisionState{}, false
	}
	for _, item := range state.Decisions {
		if item.ID == strings.TrimSpace(id) {
			return item, true
		}
	}
	return DurableDecisionState{}, false
}

func lookupThread(state *DurableState, id string) (DurableOpenThreadState, bool) {
	if state == nil || strings.TrimSpace(id) == "" {
		return DurableOpenThreadState{}, false
	}
	for _, item := range state.OpenThreads {
		if item.ID == strings.TrimSpace(id) {
			return item, true
		}
	}
	return DurableOpenThreadState{}, false
}

func fallbackDurableStatus(status, fallback string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return fallback
	}
	return status
}

func durableLabel(id, kind string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return kind
	}
	return kind + " " + id
}

func renderTurnActionUpdates(bundle TurnBundle, lc LocalContext) string {
	return renderTurnHistoryUpdates(bundle, lc)
}

func renderOverviewChildStatuses(overview *task.Overview, focus task.TaskID) string {
	return renderOverviewChildStatusesWithTitle(overview, focus, "Child Status")
}

func renderOverviewChildStatusesWithTitle(overview *task.Overview, focus task.TaskID, title string) string {
	if overview == nil || overview.Graph == nil {
		return ""
	}
	ft, ok := overview.Graph.Get(focus)
	if !ok {
		return ""
	}
	if len(ft.Children) == 0 {
		return "### " + title + "\n(no child tasks yet)"
	}

	childIDs := append([]task.TaskID(nil), ft.Children...)
	sort.Slice(childIDs, func(i, j int) bool { return childIDs[i] < childIDs[j] })

	var b strings.Builder
	b.WriteString("### ")
	b.WriteString(title)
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
