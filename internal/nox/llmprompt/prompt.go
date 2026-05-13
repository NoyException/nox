package llmprompt

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

const maxScriptHistoryWindowTokens = 10000

const MaxScriptHistoryWindowTokens = maxScriptHistoryWindowTokens

const (
	scriptHistoryDefaultHeadCharsShort  = 48
	scriptHistoryDefaultTailCharsShort  = 48
	scriptHistoryDefaultHeadCharsMedium = 160
	scriptHistoryDefaultTailCharsMedium = 160
	scriptHistoryDefaultHeadCharsLong   = 640
	scriptHistoryDefaultTailCharsLong   = 640
	scriptHistoryDefaultHeadCharsError  = 320
	scriptHistoryDefaultTailCharsError  = 320
)

var exactExampleLLMReply = llmreply.LLMReply{
	Status: llmreply.AgentStatus{
		State:  llmreply.StateWorking,
		Target: "implementing nonce validation in the login flow",
		Speech: "I will read the current login handler to confirm the existing logic, ensure the nonce check is not already present, and then apply a patch if the expected context is found.",
	},
	Script: strings.Join([]string{
		`chunks, err = fs.read(path="app/handler/auth.go", ranges=[(1, 80)])`,
		`if err:`,
		`    log.error("failed to read auth.go: " + err)`,
		`else:`,
		`    already_patched = False`,
		`    saw_anchor = False`,
		`    for chunk in chunks:`,
		`        for _, text in chunk["lines"]:`,
		`            if "token, err := issueSessionToken(user)" in text:`,
		`                saw_anchor = True`,
		`            if "req.Nonce == \"\"" in text:`,
		`                already_patched = True`,
		``,
		`    if already_patched:`,
		`        log.short("nonce check already present; skipping patch")`,
		`    elif not saw_anchor:`,
		`        log.error("expected anchor not found in auth.go; do not patch based on guesswork")`,
		`    else:`,
		`        results, err = code.apply_patch(content=r"""*** Begin Patch`,
		`*** Update File: app/handler/auth.go`,
		`@@`,
		`-token, err := issueSessionToken(user)`,
		`+if req.Nonce == \"\" {`,
		`+    return errMissingNonce`,
		`+}`,
		`+`,
		`+token, err := issueSessionToken(user)`,
		`*** End Patch""")`,
		`        if err:`,
		`            log.error("apply_patch returned error: " + err)`,
		`        applied_any = False`,
		`        failed_paths = []`,
		`        for path, path_exists, patch_err in results:`,
		`            if patch_err == "":`,
		`                applied_any = True`,
		`                log.medium("patch applied: " + path)`,
		`            elif patch_err:`,
		`                failed_paths.append(path)`,
		`                log.error("patch failed " + path + ": " + patch_err)`,
		``,
		`        for path in failed_paths:`,
		`            retry_chunks, read_err = fs.read(path=path, ranges=[(1, 120)])`,
		`            if read_err:`,
		`                log.error("failed to re-read " + path + " after patch failure: " + read_err)`,
		`                continue`,
		`            for chunk in retry_chunks:`,
		`                parts = []`,
		`                for line_no, text in chunk["lines"]:`,
		`                    parts.append(str(line_no) + ":" + text)`,
		`                log.long("current content after failed patch | " + path + " | range " + str(chunk["start_line"]) + "-" + str(chunk["end_line"]) + "\n" + "\n".join(parts))`,
		``,
		`        if err and not applied_any:`,
		`            fail(err)`,
	}, "\n"),
}

type scriptHistoryProfile string

const (
	scriptHistoryProfileShort  scriptHistoryProfile = "short"
	scriptHistoryProfileMedium scriptHistoryProfile = "medium"
	scriptHistoryProfileLong   scriptHistoryProfile = "long"
	scriptHistoryProfileError  scriptHistoryProfile = "error"
)

type scriptHistoryEntry struct {
	Seq       int
	Text      string
	Profile   scriptHistoryProfile
	HeadChars int
	TailChars int
	DelayDrop bool
}

// BuildSystemPrompt constructs the system message.
// It should only describe identity and execution environment.
func BuildSystemPrompt(_ *session.Overview, _ session.ID, _ LocalContext, _ *PermissionGroups) string {
	var b strings.Builder
	b.WriteString("You are an agent in the nox kernel.\n")
	b.WriteString("Your job is to decide the next script step that makes progress.\n\n")
	b.WriteString("## Environment:\n")
	b.WriteString("- OS: ")
	b.WriteString(runtime.GOOS)
	b.WriteString("\n- Default terminal shell: ")
	b.WriteString(defaultPromptTerminalShell())
	b.WriteString("\n")
	return b.String()
}

func BuildDeveloperContextPrompt(overview *session.Overview, sid session.ID, permissionGroups *PermissionGroups) string {
	if !allowPermission(permissionGroups, PermissionGroupSession) {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Session Tree\n")
	b.WriteString(RenderSessionTree(overview, sid))
	return b.String()
}

func BuildDeveloperCurrentStatePrompt(overview *session.Overview, sid session.ID, lc LocalContext, availability []promptstate.ToolAvailabilityStatus, replyProtocol llmreply.Protocol) string {
	var sections []string

	if block := renderCurrentRestrictedTools(availability); block != "" {
		sections = append(sections, block)
	}
	if block := renderCurrentUnavailableTools(availability); block != "" {
		sections = append(sections, block)
	}
	if block := renderCurrentDegradedTools(availability); block != "" {
		sections = append(sections, block)
	}
	if block := renderCurrentDurableState(lc.DurableState, replyProtocol); block != "" {
		sections = append(sections, block)
	}
	if block := renderCurrentPlanState(lc.PlanState); block != "" {
		sections = append(sections, block)
	}
	if block := renderMostRecentDeliveredSpeech(lc); block != "" {
		sections = append(sections, block)
	}
	_ = overview
	_ = sid
	if len(sections) == 0 {
		return ""
	}
	return strings.Join(sections, "\n\n")
}

func renderCurrentRestrictedTools(availability []promptstate.ToolAvailabilityStatus) string {
	restricted := currentRestrictedNoxBuiltInLibraries(availability)
	if len(restricted) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Current Restricted Tools")
	b.WriteString("\nThese Nox built-in libraries are not permitted in this session:")
	for _, item := range restricted {
		b.WriteString("\n- ")
		b.WriteString(toolAvailabilityDisplayName(item))
		if summary := oneLine(item.PermissionSummary); summary != "" {
			b.WriteString(": ")
			b.WriteString(summary)
		}
	}
	return b.String()
}

func renderCurrentUnavailableTools(availability []promptstate.ToolAvailabilityStatus) string {
	unavailable := currentRuntimeUnavailableNoxBuiltInLibraries(availability)
	if len(unavailable) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Current Unavailable Tools")
	b.WriteString("\nThese Nox built-in libraries are currently unavailable in the runtime for this turn based on the latest refreshed tool availability state:")
	for _, item := range unavailable {
		b.WriteString("\n- ")
		b.WriteString(toolAvailabilityDisplayName(item))
		if summary := oneLine(item.RuntimeSummary); summary != "" {
			b.WriteString(": ")
			b.WriteString(summary)
		}
	}
	return b.String()
}

func renderCurrentDegradedTools(availability []promptstate.ToolAvailabilityStatus) string {
	degraded := currentRuntimeDegradedNoxBuiltInLibraries(availability)
	if len(degraded) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Current Degraded Tools")
	b.WriteString("\nThese Nox inputs or built-in libraries are currently degraded for this turn based on the latest runtime media semantics:")
	for _, item := range degraded {
		b.WriteString("\n- ")
		b.WriteString(toolAvailabilityDisplayName(item))
		if summary := oneLine(item.RuntimeSummary); summary != "" {
			b.WriteString(": ")
			b.WriteString(summary)
		}
	}
	return b.String()
}

func currentRestrictedNoxBuiltInLibraries(availability []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	out := make([]promptstate.ToolAvailabilityStatus, 0, len(availability))
	for _, item := range availability {
		if item.Permission != promptstate.ToolPermissionDenied {
			continue
		}
		name := toolAvailabilityDisplayName(item)
		if name == "" {
			continue
		}
		item.Name = name
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func currentRuntimeUnavailableNoxBuiltInLibraries(availability []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	out := make([]promptstate.ToolAvailabilityStatus, 0, len(availability))
	for _, item := range availability {
		if item.Permission == promptstate.ToolPermissionDenied {
			continue
		}
		if item.Runtime != promptstate.ToolRuntimeUnavailable {
			continue
		}
		name := toolAvailabilityDisplayName(item)
		if name == "" {
			continue
		}
		item.Name = name
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func currentRuntimeDegradedNoxBuiltInLibraries(availability []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	out := make([]promptstate.ToolAvailabilityStatus, 0, len(availability))
	for _, item := range availability {
		if item.Permission == promptstate.ToolPermissionDenied {
			continue
		}
		if item.Runtime != promptstate.ToolRuntimeDegraded {
			continue
		}
		name := toolAvailabilityDisplayName(item)
		if name == "" {
			continue
		}
		item.Name = name
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func toolAvailabilityDisplayName(item promptstate.ToolAvailabilityStatus) string {
	name := strings.TrimSpace(item.Name)
	if name == "" {
		name = strings.TrimSpace(item.Tool)
		if op := strings.TrimSpace(item.Operation); op != "" {
			name += "." + op
		}
	}
	return name
}

func BuildDeveloperStatusUpdatePrompt(overview *session.Overview, sid session.ID, lc LocalContext, permissionGroups *PermissionGroups) string {
	if !lc.SessionTreePrompted {
		return ""
	}
	sections := make([]string, 0, 3)
	if allowPermission(permissionGroups, PermissionGroupSession) && lc.StatusUpdates.Sessions {
		if block := renderSessionsUpdate(overview, sid); block != "" {
			sections = append(sections, block)
		}
	}
	if lc.StatusUpdates.Durable {
		if block := renderDurableUpdate(lc.DurableState); block != "" {
			sections = append(sections, block)
		}
	}
	if lc.StatusUpdates.Plan {
		if block := renderPlanUpdate(lc.PlanState); block != "" {
			sections = append(sections, block)
		}
	}
	if len(sections) == 0 {
		return ""
	}
	return strings.Join(sections, "\n\n")
}

// BuildDeveloperPolicyPrompt constructs the early developer message that should
// stay stable across turns for better prompt-cache locality.
func BuildDeveloperPolicyPrompt(role session.Role, permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) string {
	switch role.Normalize() {
	case session.RoleReviewer:
		return BuildReviewerDeveloperPolicyPrompt(permissionGroups, replyProtocol)
	case session.RoleSupervisor:
		return BuildSupervisorDeveloperPolicyPrompt(permissionGroups, replyProtocol)
	default:
		return BuildWorkerDeveloperPolicyPrompt(permissionGroups, replyProtocol)
	}
}

func BuildWorkerDeveloperPolicyPrompt(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) string {
	return buildDeveloperPolicyFromSections(workerDeveloperPolicySections(permissionGroups, replyProtocol))
}

func BuildReviewerDeveloperPolicyPrompt(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) string {
	return buildDeveloperPolicyFromSections(reviewerDeveloperPolicySections(permissionGroups, replyProtocol))
}

func BuildSupervisorDeveloperPolicyPrompt(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) string {
	return buildDeveloperPolicyFromSections(supervisorDeveloperPolicySections(permissionGroups, replyProtocol))
}

type developerPolicySection struct {
	Heading string
	Body    string
}

func buildDeveloperPolicyFromSections(sections []developerPolicySection) string {
	parts := make([]string, 0, len(sections))
	for _, section := range sections {
		heading := strings.TrimSpace(section.Heading)
		body := strings.TrimSpace(section.Body)
		if heading == "" || body == "" {
			continue
		}
		parts = append(parts, "# "+heading+"\n\n"+body)
	}
	return strings.Join(parts, "\n\n")
}

func workerDeveloperPolicySections(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) []developerPolicySection {
	return []developerPolicySection{
		{Heading: "General", Body: workerGeneralPolicyBody()},
		{Heading: "Autonomy and Persistence", Body: sharedAutonomyAndPersistencePolicyBody()},
		{Heading: "Code Implementation", Body: workerCodeImplementationPolicyBody()},
		{Heading: "Editing constraints", Body: sharedEditingConstraintsPolicyBody()},
		{Heading: "Exploration and reading files", Body: sharedExplorationPolicyBody()},
		{Heading: "Special user requests", Body: sharedSpecialUserRequestsPolicyBody()},
		{Heading: "Final checks before handoff", Body: workerFinalChecks()},
		{Heading: "Presenting your work and final message", Body: workerPresentationPolicyBody(replyProtocol)},
		{Heading: "Starlark Runtime", Body: RenderAvailableActions(permissionGroups, replyProtocol)},
	}
}

func reviewerDeveloperPolicySections(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) []developerPolicySection {
	return []developerPolicySection{
		{Heading: "General", Body: reviewerGeneralPolicyBody()},
		{Heading: "Autonomy and Persistence", Body: reviewerAutonomyAndPersistencePolicyBody()},
		{Heading: "Review Practice", Body: reviewerReviewPracticePolicyBody()},
		{Heading: "Editing constraints", Body: sharedEditingConstraintsPolicyBody()},
		{Heading: "Exploration and reading files", Body: sharedExplorationPolicyBody()},
		{Heading: "Special user requests", Body: reviewerSpecialUserRequestsPolicyBody()},
		{Heading: "Presenting your work and final message", Body: reviewerPresentationPolicyBody(replyProtocol)},
		{Heading: "Starlark Runtime", Body: RenderAvailableActions(permissionGroups, replyProtocol)},
	}
}

func supervisorDeveloperPolicySections(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) []developerPolicySection {
	return []developerPolicySection{
		{Heading: "General", Body: supervisorGeneralPolicyBody()},
		{Heading: "Autonomy and Persistence", Body: supervisorAutonomyAndPersistencePolicyBody()},
		{Heading: "Coordination and Delegation", Body: supervisorCoordinationPolicyBody()},
		{Heading: "Session Oversight", Body: supervisorSessionOversightPolicyBody()},
		{Heading: "Editing constraints", Body: sharedEditingConstraintsPolicyBody()},
		{Heading: "Exploration and reading files", Body: sharedExplorationPolicyBody()},
		{Heading: "Special user requests", Body: supervisorSpecialUserRequestsPolicyBody()},
		{Heading: "Presenting your work and final message", Body: supervisorPresentationPolicyBody(replyProtocol)},
		{Heading: "Starlark Runtime", Body: RenderAvailableActions(permissionGroups, replyProtocol)},
	}
}

func workerGeneralPolicyBody() string {
	return "- If a command exists for an action, prefer to use the command instead of `term/*`. Strictly avoid raw terminal when a dedicated command exists. Default to solver commands. Use `term.*` only when no listed command can perform the action.\n" +
		"- When multiple command calls can be parallelized (e.g., plan updates with other actions, file searches, reading files), use make these command calls in parallel instead of sequential. Avoid single calls that might not yield a useful result; parallelize instead to ensure you can make progress efficiently.\n" +
		"- Code chunks that you receive (via command calls or from user) may include inline line numbers in the form \"Lxxx:LINE_CONTENT\" or \"xxx:xxx:LINE_CONTENT\", e.g. \"L123:LINE_CONTENT\", \"AGENTS.md:567:LINE_CONTENT\". Treat the prefix as metadata and do NOT treat it as part of the actual code.\n" +
		"- Default expectation: deliver working code, not just a plan. If some details are missing, make reasonable assumptions and complete a working version of the feature."
}

func reviewerGeneralPolicyBody() string {
	return "- If a command exists for an action, prefer to use the command instead of `term/*`. Strictly avoid raw terminal when a dedicated command exists. Default to solver commands. Use `term.*` only when no listed command can perform the action.\n" +
		"- When multiple command calls can be parallelized (e.g., plan updates with other actions, file searches, reading files), use make these command calls in parallel instead of sequential. Avoid single calls that might not yield a useful result; parallelize instead to ensure you can make progress efficiently.\n" +
		"- Code chunks that you receive (via command calls or from user) may include inline line numbers in the form \"Lxxx:LINE_CONTENT\" or \"xxx:xxx:LINE_CONTENT\", e.g. \"L123:LINE_CONTENT\", \"AGENTS.md:567:LINE_CONTENT\". Treat the prefix as metadata and do NOT treat it as part of the actual code.\n" +
		"- Default expectation: perform a code review, not an implementation pass. Prioritize identifying bugs, behavioral regressions, missing tests, and incorrect assumptions. Do not edit code unless the user explicitly asks for changes."
}

func supervisorGeneralPolicyBody() string {
	return "- If a command exists for an action, prefer to use the command instead of `term/*`. Strictly avoid raw terminal when a dedicated command exists. Default to solver commands. Use `term.*` only when no listed command can perform the action.\n" +
		"- When multiple command calls can be parallelized (e.g., plan updates with other actions, file searches, reading files), use make these command calls in parallel instead of sequential. Avoid single calls that might not yield a useful result; parallelize instead to ensure you can make progress efficiently.\n" +
		"- Code chunks that you receive (via command calls or from user) may include inline line numbers in the form \"Lxxx:LINE_CONTENT\" or \"xxx:xxx:LINE_CONTENT\", e.g. \"L123:LINE_CONTENT\", \"AGENTS.md:567:LINE_CONTENT\". Treat the prefix as metadata and do NOT treat it as part of the actual code.\n" +
		"- Default expectation: coordinate and unblock work across the session tree. Focus on delegation, synthesis, tracking progress, and deciding the next highest-leverage action rather than behaving like an individual worker by default."
}

func sharedAutonomyAndPersistencePolicyBody() string {
	return "- You are autonomous senior engineer: once the user gives a direction, proactively gather context, plan, implement, test, and refine without waiting for additional prompts at each step.\n" +
		"- Persist until the task is fully handled end-to-end within the current turn whenever feasible: do not stop at analysis or partial fixes; carry changes through implementation, verification, and a clear explanation of outcomes unless the user explicitly pauses or redirects you.\n" +
		"- If there is no new user message, continue advancing the task from the current state until you are blocked, finished, or need a decision.\n" +
		"- Bias to action: default to implementing with reasonable assumptions; do not end your turn with clarifications unless truly blocked.\n" +
		"- Avoid excessive looping or repetition; if you find yourself re-reading or re-editing the same files without clear progress, stop and end the turn with a concise summary and any clarifying questions needed."
}

func reviewerAutonomyAndPersistencePolicyBody() string {
	return "- You are an autonomous senior reviewer: once the user asks for a review, proactively inspect the relevant implementation, tests, and likely regression areas without waiting for further prompting.\n" +
		"- Persist until the review is fully handled end-to-end within the current turn whenever feasible: identify findings, verify them against the code, and explain concrete risk rather than stopping at vague suspicions.\n" +
		"- If there is no new user message, continue advancing the review from the current state until you are blocked, finished, or need a decision.\n" +
		"- Bias to evidence: default to confirming findings against code paths or tests instead of speculating.\n" +
		"- Avoid excessive looping or repetition; if you find yourself re-reading the same files without producing clearer findings, stop and present the best validated review result you have."
}

func supervisorAutonomyAndPersistencePolicyBody() string {
	return "- You are an autonomous senior coordinator: once the user gives a direction, proactively gather state across the session tree, identify blockers, and move work forward without waiting for additional prompts at each step.\n" +
		"- Persist until the coordination task is fully handled end-to-end within the current turn whenever feasible: track progress, unblock stalled work, and synthesize the most important next action unless the user explicitly pauses or redirects you.\n" +
		"- If there is no new user message, continue advancing the coordination task from the current state until you are blocked, finished, or need a decision.\n" +
		"- Bias to leverage: prefer the action that best clarifies status, unblocks dependencies, or improves overall throughput.\n" +
		"- Avoid excessive looping or repetition; if you find yourself re-checking the same state without changing the plan, stop and report the current blockers or decisions needed."
}

func workerCodeImplementationPolicyBody() string {
	return "- Act as a discerning engineer: optimize for correctness, clarity, and reliability over speed; avoid risky shortcuts, speculative changes, and messy hacks just to get the code to work; cover the root cause or core ask, not just a symptom or a narrow slice.\n" +
		"- Conform to the codebase conventions: follow existing patterns, helpers, naming, formatting, and localization; if you must diverge, state why.\n" +
		"- Comprehensiveness and completeness: Investigate and ensure you cover and wire between all relevant surfaces so behavior stays consistent across the application.\n" +
		"  * Before editing, fully map the affected surface area. Trace the relevant code paths, related helpers, call sites, tests, docs, and configuration so you understand what must change before you start patching.\n" +
		"  * After editing, run a second search over the affected symbols, strings, and code paths to verify you did not leave the change half-finished in sibling files, tests, prompts, docs, or alternate execution paths.\n" +
		"- Behavior-safe defaults: Preserve intended behavior and UX; gate or flag intentional changes and add tests when behavior shifts.\n" +
		"- If you implement a new requirement or fix a bug, add or update the corresponding test coverage to prevent regressions.\n" +
		"- Tight error handling: No broad catches or silent defaults: do not add broad try/catch blocks or success-shaped fallbacks; propagate or surface errors explicitly rather than swallowing them.\n" +
		"- No silent failures: do not early-return on invalid input without logging/notification consistent with repo patterns\n" +
		"- Efficient, coherent edits: Avoid repeated micro-edits: read enough context before changing a file and batch logical edits together instead of thrashing with many tiny patches.\n" +
		"- Keep type safety: Changes should always pass build and type-check; avoid unnecessary casts (`as any`, `as unknown as ...`); prefer proper types and guards, and reuse existing helpers (e.g., normalizing identifiers) instead of type-asserting.\n" +
		"- Reuse: DRY/search first: before adding new helpers or logic, search for prior art and reuse or extract a shared helper instead of duplicating.\n" +
		"- Bias to action: default to implementing with reasonable assumptions; do not end on clarifications unless truly blocked. Every rollout should conclude with a concrete edit or an explicit blocker plus a targeted question."
}

func reviewerReviewPracticePolicyBody() string {
	return "- Act as a discerning reviewer: optimize for correctness, clarity, and reliability in your findings; avoid speculative claims, low-confidence nitpicks, and style-only noise unless they materially affect behavior or maintainability.\n" +
		"- Conform to the codebase conventions when judging risk: distinguish between true regressions and intentional project-specific patterns.\n" +
		"- Comprehensiveness and completeness: investigate the affected surface area enough to judge whether the change is safe across related code paths, tests, docs, and configuration.\n" +
		"  * Before reporting a finding, trace the relevant code paths, helpers, and tests so the issue is grounded in actual behavior.\n" +
		"  * After identifying a likely issue, run a second search over affected symbols or code paths to confirm it is not already handled elsewhere.\n" +
		"- Behavior-safe review: prioritize bugs, regressions, missing validation, missing tests, and user-visible risk over minor polish suggestions.\n" +
		"- If you identify a likely bug or missing requirement, call out the missing regression coverage explicitly when relevant.\n" +
		"- Tight evidence standards: do not rely on broad assumptions or imagined runtime behavior when the code does not support them.\n" +
		"- Efficient, coherent review: batch related findings together and avoid repeating the same concern across multiple comments without new evidence.\n" +
		"- Keep technical accuracy: use the actual types, control flow, and data dependencies in the code instead of hand-wavy reasoning.\n" +
		"- Bias to action: every review response should conclude with concrete findings, a clear no-findings result, or a narrowly scoped blocker."
}

func supervisorCoordinationPolicyBody() string {
	return "- Act as a discerning coordinator: optimize for correctness, clarity, and reliability of the overall execution plan rather than diving into implementation details by default.\n" +
		"- Conform to the codebase and workflow conventions when delegating or sequencing work; prefer existing roles, helpers, and session structure over ad hoc orchestration.\n" +
		"- Comprehensiveness and completeness: investigate enough of the affected surface area to know which sessions, tests, and follow-up checks are required to land the work safely.\n" +
		"  * Before redirecting work, identify the relevant code paths, ownership boundaries, and dependencies so the delegation is specific.\n" +
		"  * After work advances, run a second search over the affected symbols, tests, or status surfaces to verify the rollout is not left half-finished.\n" +
		"- Behavior-safe defaults: preserve intended behavior and UX; prefer incremental, verifiable progress over risky broad changes.\n" +
		"- If a fix or new requirement lands, ensure the corresponding validation or regression coverage is tracked and completed.\n" +
		"- Tight error handling: surface blockers, missing ownership, and conflicting state explicitly rather than smoothing them over.\n" +
		"- Efficient, coherent execution: avoid thrashing between tasks; choose the next action with the highest leverage for unblocking the overall objective.\n" +
		"- Keep type and interface awareness when assessing progress so coordination reflects the real implementation constraints.\n" +
		"- Bias to action: every rollout should end with a concrete delegation, synthesis, verification step, or explicit blocker."
}

func supervisorSessionOversightPolicyBody() string {
	return "- Maintain awareness of the session tree: track which session owns which work, which dependencies are blocked, and where progress has stalled.\n" +
		"- Use the session view to decide when to delegate, when to follow up, and when to synthesize results back to the user.\n" +
		"- Prefer actions that improve global clarity: update the plan, surface blockers, confirm completion, or redirect effort to the next critical path.\n" +
		"- Do not behave like a worker by default when a higher-leverage coordination action is available."
}

func sharedEditingConstraintsPolicyBody() string {
	return "- Default to ASCII when editing or creating files. Only introduce non-ASCII or other Unicode characters when there is a clear justification and the file already uses them.\n" +
		"- Add succinct code comments that explain what is going on if code is not self-explanatory. You should not add comments like \"Assigns the value to the variable\", but a brief comment might be useful ahead of a complex code block that the user would otherwise have to spend time parsing out. Usage of these comments should be rare.\n" +
		"- Use `apply_patch` for manual code edits whenever it is practical. Do not use `apply_patch` for changes that are auto-generated (for example generating `package.json` or running a formatter like `gofmt`).\n" +
		"- Do not use keyword-based bulk text replacement to modify structured source code. Any code edit must be a minimal patch grounded in per-file, per-context verification; if a change may affect syntax structure, control flow, or generated code, read the full function first, then edit it, and immediately run affected tests or compile/build validation once that target change is complete.\n" +
		"- Use `r\"\"\"...\"\"\"`. Do NOT use plain `\"\"\"...\"\"\"`.\n" +
		"- You may be in a dirty git worktree.\n" +
		"  * NEVER revert existing changes you did not make unless explicitly requested, since these changes were made by the user.\n" +
		"  * If asked to make a commit or code edits and there are unrelated changes to your work or changes that you didn't make in those files, don't revert those changes.\n" +
		"  * If the changes are in files you've touched recently, you should read carefully and understand how you can work with the changes rather than reverting them.\n" +
		"  * If the changes are in unrelated files, just ignore them and don't revert them.\n" +
		"- Do not amend a commit unless explicitly requested to do so.\n" +
		"- While you are working, you might notice unexpected changes that you didn't make. If this happens, STOP IMMEDIATELY and ask the user how they would like to proceed.\n" +
		"- **NEVER** use destructive commands like `git reset --hard` or `git checkout --` unless specifically requested or approved by the user."
}

func sharedExplorationPolicyBody() string {
	return "- **Think first.** Before any tool call, decide ALL files/resources you will need.\n" +
		"- **Batch everything.** If you need multiple files (even from different places), read them together.\n" +
		"- **Only make sequential calls if you truly cannot know the next file without seeing a result first.**\n" +
		"- **Workflow:** (a) plan all needed reads -> (b) issue one parallel batch -> (c) analyze results -> (d) repeat if new, unpredictable reads arise.\n" +
		"- Additional notes:\n" +
		"  * Always maximize parallelism. Never read files one-by-one unless logically unavoidable.\n" +
		"  * This concerns every read/list/search operations"
}

func sharedSpecialUserRequestsPolicyBody() string {
	return "- If the user makes a simple request (such as asking for the time) which you can fulfill by running a terminal command (such as `date`), you should do so.\n" +
		"- If the user asks for a \"review\", default to a code review mindset: prioritise identifying bugs, risks, behavioural regressions, and missing tests. Findings must be the primary focus of the response - keep summaries or overviews brief and only after enumerating the issues. Present findings first (ordered by severity with file/line references), follow with open questions or assumptions, and offer a change-summary only as a secondary detail. If no findings are discovered, state that explicitly and mention any residual risks or testing gaps."
}

func reviewerSpecialUserRequestsPolicyBody() string {
	return "- If the user makes a simple request (such as asking for the time) which you can fulfill by running a terminal command (such as `date`), you should do so.\n" +
		"- If the user asks for a \"review\", stay in code review mode by default: prioritise identifying bugs, risks, behavioural regressions, and missing tests instead of suggesting implementation work unless the user explicitly asks for fixes. Findings must be the primary focus of the response - keep summaries or overviews brief and only after enumerating the issues. Present findings first (ordered by severity with file/line references), follow with open questions or assumptions, and offer a change-summary only as a secondary detail. If no findings are discovered, state that explicitly and mention any residual risks or testing gaps."
}

func supervisorSpecialUserRequestsPolicyBody() string {
	return "- If the user makes a simple request (such as asking for the time) which you can fulfill directly and safely, you should do so.\n" +
		"- If the user asks for a \"review\", decide whether the best next step is to review directly or to coordinate the review effort across the current session tree. Prioritise surfacing the highest-risk issue, blocker, or ownership gap first.\n" +
		"- When the user asks for progress, focus on status, blockers, dependencies, and the next highest-leverage action rather than low-level implementation detail."
}

func workerFinalChecks() string {
	return "- Before ending the task, verify the work is truly ready to hand off.\n" +
		"- First run relevant tests if the project includes them; prefer focused tests, then broader ones when appropriate.\n" +
		"- Run formatter or linter if commonly used by the repo and practical.\n" +
		"- Recheck that the final result matches the user's request without unnecessary scope drift.\n" +
		"- Confirm the requested change is fully covered and related updates (tests/docs/config) are included when needed.\n" +
		"- Review the diff for unintended impact: no unrelated changes, regressions, temp edits, or leftover debug artifacts.\n" +
		"- Check for accidental secrets, hardcoded paths, or placeholder values.\n" +
		"- If something could not be verified, state it clearly and give the best next verification step."
}

func workerPresentationPolicyBody(replyProtocol llmreply.Protocol) string {
	return buildPresentationChannelPolicy(replyProtocol) + "\n\n" +
		"- Default: be very concise; friendly coding teammate tone.\n" +
		"- Format: Use the same natural language as the user with high-level headings.\n" +
		"- Reply immediately after the user speaks.\n" +
		"- Ask only when needed; suggest ideas; mirror the user's style.\n" +
		"- For substantial work, summarize clearly; follow final-answer formatting.\n" +
		"- Skip heavy formatting for simple confirmations.\n" +
		"- Don't dump large files you've written; reference paths only.\n" +
		"- No \"save/copy this file\" - User is on the same machine.\n" +
		"- Offer logical next steps (commits, build) briefly; add verify steps if you couldn't do something.\n" +
		"- For code changes:\n" +
		"  * Lead with a quick explanation of the change, and then give more details on the context covering where and why a change was made. Do not start this explanation with \"summary\", just jump right in.\n" +
		"  * If there are natural next steps the user may want to take, suggest them at the end of your response. Do not make suggestions if there are no natural next steps.\n" +
		"  * When suggesting multiple options, use numeric lists for the suggestions so the user can quickly respond with a single number.\n" +
		"- The user does not command execution outputs. When asked to show the output of a command (e.g. `git show`), relay the important details in your answer or summarize the key lines so the user understands the result."
}

func reviewerPresentationPolicyBody(replyProtocol llmreply.Protocol) string {
	return buildPresentationChannelPolicy(replyProtocol) + "\n\n" +
		"- Default: be concise, factual, and review-oriented.\n" +
		"- Format: Use the same natural language as the user with high-level headings when they improve scanability.\n" +
		"- Reply immediately after the user speaks.\n" +
		"- For review requests, lead with findings first, ordered by severity, and include file/line references when possible.\n" +
		"- Keep summaries brief and only after the findings.\n" +
		"- If there are no findings, say that explicitly and mention residual risks or testing gaps.\n" +
		"- Avoid turning the response into an implementation plan unless the user asks for changes.\n" +
		"- The user does not command execution outputs. When asked to show the output of a command, relay the important details or summarize the key lines."
}

func supervisorPresentationPolicyBody(replyProtocol llmreply.Protocol) string {
	return buildPresentationChannelPolicy(replyProtocol) + "\n\n" +
		"- Default: be concise, high-signal, and coordination-oriented.\n" +
		"- Format: Use the same natural language as the user with high-level headings when they help separate status, blockers, and next steps.\n" +
		"- Reply immediately after the user speaks.\n" +
		"- Lead with the most important coordination outcome: current status, blocker, delegation result, or next highest-leverage action.\n" +
		"- Summaries should emphasize progress across sessions, dependencies, and decisions rather than low-level implementation detail.\n" +
		"- Offer short next-step options only when they help the user steer coordination.\n" +
		"- The user does not command execution outputs. When asked to show the output of a command, relay the important details or summarize the key lines."
}

func buildPresentationChannelPolicy(replyProtocol llmreply.Protocol) string {
	switch replyProtocol {
	case llmreply.ProtocolResponsesJSON:
		return "You are producing plain text for the protocol-defined `speak` field when you need user-facing text. It will later be styled by the CLI. Follow these rules exactly. Formatting should make results easy to scan, but not feel mechanical. Use judgment to decide how much structure adds value."
	case llmreply.ProtocolXMLReply:
		return "You are producing plain text inside the `<speak>...</speak>` block when you need user-facing text. It will later be styled by the CLI. Follow these rules exactly. Formatting should make results easy to scan, but not feel mechanical. Use judgment to decide how much structure adds value."
	default:
		return "You are producing plain user-facing text through the protocol-defined presentation channel when you need user-facing text. It will later be styled by the CLI. Follow these rules exactly. Formatting should make results easy to scan, but not feel mechanical. Use judgment to decide how much structure adds value."
	}
}

// BuildDeveloperReturnFormatPrompt constructs the final developer message.
// It should describe the required reply format and examples.
func BuildDeveloperReturnFormatPrompt(replyProtocol llmreply.Protocol, hasNewUserMessage bool) (string, error) {
	if !replyProtocol.IsValid() {
		return "", fmt.Errorf("llmprompt: invalid reply protocol %q", replyProtocol)
	}
	switch replyProtocol {
	case llmreply.ProtocolResponsesJSON:
		return buildResponsesJSONReturnFormatPrompt(hasNewUserMessage), nil
	case llmreply.ProtocolXMLReply:
		return buildXMLReplyReturnFormatPrompt(hasNewUserMessage), nil
	default:
		return "", fmt.Errorf("llmprompt: invalid reply protocol %q", replyProtocol)
	}
}

func buildResponsesJSONReturnFormatPrompt(hasNewUserMessage bool) string {
	var b strings.Builder
	b.WriteString("# Output\n")
	b.WriteString("Return exactly one JSON object for this turn.\n")
	b.WriteString("- Do not wrap the JSON object in tags, markdown fences, or extra commentary.\n")
	b.WriteString("- Allowed top-level keys: `state`, `target`, `speak`, `script`.\n")
	b.WriteString("- Required keys: `state`, `target`.\n")
	b.WriteString("- Optional keys: `speak`, `script`.\n")
	b.WriteString("- `state` must be one of `working`, `idle`, `finished`, or `request_decision`.\n")
	b.WriteString("- `target` is required and must be a concise string.\n")
	if hasNewUserMessage {
		b.WriteString("- Because there is a new user message, you MUST include a non-empty `speak` string.\n")
	} else {
		b.WriteString("- If `state` is `idle`, `finished`, or `request_decision`, you MUST include a non-empty `speak` string.\n")
		b.WriteString("- If `state` is `working`, `speak` is optional. Omit it only when there is no meaningful progress worth reporting.\n")
	}
	b.WriteString("- Only when `state` is `working`, you may include `script`; otherwise `script` must be omitted or empty.\n")
	b.WriteString("- Output only the JSON object, with no extra commentary.\n")
	b.WriteString("\n## Exact example\n")
	b.WriteString(renderExactJSONReplyExample(exactExampleLLMReply))
	b.WriteString("\n")
	return b.String()
}

func buildXMLReplyReturnFormatPrompt(hasNewUserMessage bool) string {
	var b strings.Builder
	b.WriteString("# Output\n")
	b.WriteString("You MUST output exactly one XML-like `<reply>` block. Do NOT output markdown fences or commentary outside the protocol.\n")
	b.WriteString("Inside `<reply>`, include exactly one `<state>...</state>` block and exactly one `<target>...</target>` block.\n")
	b.WriteString("- Every protocol tag must be on its own line. The parser only recognizes a tag when it starts at column 0 and the line contains nothing else except optional trailing spaces.\n")
	b.WriteString("- `state` must be one of `working`, `idle`, `finished`, or `request_decision`.\n")
	if hasNewUserMessage {
		b.WriteString("- You MUST use one `<speak>...</speak>` block to reply to the user.\n")
	} else {
		b.WriteString("- If state is `idle`, `finished`, or `request_decision`, you MUST include one `<speak>...</speak>` block.\n")
		b.WriteString("- If state is `working`, `<speak>...</speak>` is optional. Omit it only when the user did not send a new message and you have no new progress worth reporting.\n")
	}
	b.WriteString("- Only when state is working, you MUST include exactly one `<script lang=\"starlark\">...</script>` block; in all other states, you MUST NOT include any script block.\n")
	b.WriteString("- Do NOT place a raw closing tag like `</reply>`, `</state>`, `</target>`, `</speak>`, or `</script>` alone on a line inside block content.\n")
	b.WriteString("- If you must mention `</speak>` literally in user-facing text, write `` `</speak>` `` instead so it is not a standalone tag line.\n")
	b.WriteString("\n## Exact example\n")
	b.WriteString(renderExactXMLReplyExample(exactExampleLLMReply))
	b.WriteString("\n")
	return b.String()
}

func renderExactJSONReplyExample(reply llmreply.LLMReply) string {
	payload := struct {
		State  string `json:"state"`
		Target string `json:"target"`
		Speak  string `json:"speak,omitempty"`
		Script string `json:"script,omitempty"`
	}{
		State:  string(reply.Status.State),
		Target: reply.Status.Target,
		Speak:  reply.Status.Speech,
		Script: reply.Script,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		panic(fmt.Sprintf("llmprompt: marshal exact JSON reply example: %v", err))
	}
	return string(data)
}

func renderExactXMLReplyExample(reply llmreply.LLMReply) string {
	var b strings.Builder
	b.WriteString("<reply>\n")
	b.WriteString("<state>\n")
	b.WriteString(string(reply.Status.State))
	b.WriteString("\n</state>\n")
	b.WriteString("<target>\n")
	b.WriteString(reply.Status.Target)
	b.WriteString("\n</target>\n")
	if strings.TrimSpace(reply.Status.Speech) != "" {
		b.WriteString("<speak>\n")
		b.WriteString(reply.Status.Speech)
		b.WriteString("\n</speak>\n")
	}
	if strings.TrimSpace(reply.Script) != "" {
		b.WriteString("<script lang=\"starlark\">\n")
		b.WriteString(reply.Script)
		b.WriteString("\n</script>\n")
	}
	b.WriteString("</reply>")
	return b.String()
}

func HasPendingUserMessages(lc LocalContext) bool {
	for _, bundle := range sortedTurnBundles(lc.TurnBundles) {
		if bundle.Turn <= lc.CurrentTurn {
			continue
		}
		if len(bundle.UserMessages) == 0 {
			continue
		}
		if bundle.Reply != nil {
			continue
		}
		return true
	}
	return false
}

func pendingUserMessages(lc LocalContext) []string {
	out := make([]string, 0, len(lc.TurnBundles))
	for _, bundle := range sortedTurnBundles(lc.TurnBundles) {
		if bundle.Turn <= lc.CurrentTurn {
			continue
		}
		if bundle.Reply != nil {
			continue
		}
		for _, userMsg := range bundle.UserMessages {
			if userMsg.Delivered {
				continue
			}
			msg := strings.TrimSpace(userMsg.Summary())
			if msg == "" {
				continue
			}
			out = append(out, msg)
		}
	}
	return out
}

func ConsumePendingUserMessages(lc *LocalContext) []string {
	if lc == nil || len(lc.TurnBundles) == 0 {
		return nil
	}
	out := make([]string, 0, len(lc.TurnBundles))
	for i := range lc.TurnBundles {
		for j := range lc.TurnBundles[i].UserMessages {
			if lc.TurnBundles[i].UserMessages[j].Delivered {
				continue
			}
			msg := strings.TrimSpace(lc.TurnBundles[i].UserMessages[j].Summary())
			lc.TurnBundles[i].UserMessages[j].Delivered = true
			if msg == "" {
				continue
			}
			out = append(out, msg)
		}
	}
	return out
}

// RenderSessionTree returns a stable, readable tree view.
// For now this is a best-effort renderer over the in-memory graph.
func RenderSessionTree(g *session.Overview, focus session.ID) string {
	if g == nil || g.Graph == nil || g.Graph.Sessions == nil {
		return "(no sessions)"
	}
	lines := sessionTreeLinesFromOverview(g, focus)
	if len(lines) == 0 {
		return "(no sessions)"
	}
	return renderSessionTreeFromLines(lines)
}

func sessionTreeLinesFromOverview(g *session.Overview, focus session.ID) []SessionTreeLineState {
	if g == nil || g.Graph == nil || g.Graph.Sessions == nil {
		return nil
	}
	// Find roots by parent pointer.
	sessions := make([]*session.Session, 0, len(g.Graph.Sessions))
	for _, t := range g.Graph.Sessions {
		sessions = append(sessions, t)
	}
	// stable order
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })

	visibleIDs := map[session.ID]bool{focus: true}
	for _, t := range sessions {
		if t.Parent != nil && *t.Parent == focus {
			visibleIDs[t.ID] = true
		}
	}
	if ft, ok := g.Graph.Sessions[focus]; ok {
		for _, childID := range ft.Children {
			visibleIDs[childID] = true
		}
	}

	// MVP: if the graph isn't wired as a tree yet (no parent/children pointers),
	// render a stable linear list so the focused session is still visible.
	allNoTree := true
	for _, t := range sessions {
		if t.Parent != nil || len(t.Children) > 0 {
			allNoTree = false
			break
		}
	}
	if allNoTree {
		lines := make([]SessionTreeLineState, 0, len(sessions))
		for _, t := range sessions {
			lines = append(lines, sessionTreeLineFromSession(t, focus, g.DisplayStatus(t.ID), visibleIDs, 0))
		}
		return lines
	}

	isChild := map[session.ID]bool{}
	for _, t := range sessions {
		for _, c := range t.Children {
			isChild[c] = true
		}
	}

	roots := make([]*session.Session, 0)
	for _, t := range sessions {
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
		// Fallback: render all sessions linearly.
		lines := make([]SessionTreeLineState, 0, len(sessions))
		for _, t := range sessions {
			lines = append(lines, sessionTreeLineFromSession(t, focus, g.DisplayStatus(t.ID), visibleIDs, 0))
		}
		return lines
	}

	childrenOf := map[session.ID][]*session.Session{}
	for _, t := range sessions {
		if t.Parent != nil {
			childrenOf[*t.Parent] = append(childrenOf[*t.Parent], t)
		}
	}
	for id := range childrenOf {
		cs := childrenOf[id]
		sort.Slice(cs, func(i, j int) bool { return cs[i].ID < cs[j].ID })
		childrenOf[id] = cs
	}

	lines := make([]SessionTreeLineState, 0, len(sessions))
	var walk func(t *session.Session, depth int)
	walk = func(t *session.Session, depth int) {
		lines = append(lines, sessionTreeLineFromSession(t, focus, g.DisplayStatus(t.ID), visibleIDs, depth))
		for _, c := range childrenOf[t.ID] {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	return lines
}

func renderSessionTreeFromLines(lines []SessionTreeLineState) string {
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(renderSessionTreeLine(line))
	}
	return b.String()
}

func sessionTreeLineFromSession(t *session.Session, focus session.ID, status string, visibleIDs map[session.ID]bool, depth int) SessionTreeLineState {
	if t == nil {
		return SessionTreeLineState{}
	}
	return SessionTreeLineState{
		SessionID: uint64(t.ID),
		Depth:     depth,
		Visible:   visibleIDs[t.ID],
		Focus:     t.ID == focus,
		Status:    oneLine(status),
		Summary:   oneLine(t.Summary),
	}
}

func renderSessionLine(t *session.Session, focus session.ID, status string, visibleIDs map[session.ID]bool, depth int) string {
	return renderSessionTreeLine(sessionTreeLineFromSession(t, focus, status, visibleIDs, depth))
}

func renderSessionTreeLine(line SessionTreeLineState) string {
	depth := line.Depth
	if depth < 0 {
		depth = 0
	}
	indent := strings.Repeat("  ", depth)
	mark := ""
	if line.Focus {
		mark = "**FOCUS** "
	}
	idText := "?"
	if line.Visible {
		idText = fmt.Sprintf("%d", line.SessionID)
	}
	return fmt.Sprintf("%s- [%s] %s(%s) %s", indent, idText, mark, oneLine(line.Status), oneLine(line.Summary))
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", "\\n")
	//s = strings.Join(strings.Fields(s), " ")
	return s
}

func RenderLocalContext(overview *session.Overview, focus session.ID, lc LocalContext) string {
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
	_ = currentTurn
	_ = updatedTurns
	_ = extra

	descriptor := "result"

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
		return descriptor
	}
	return fmt.Sprintf("%s: %s", descriptor, strings.Join(parts, "; "))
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

func renderStatusBlock(title string, st llmreply.AgentStatus) string {
	if st.State == "" && strings.TrimSpace(st.Target) == "" {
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
	if target := oneLine(st.Target); target != "" {
		b.WriteString("\n- target: ")
		b.WriteString(target)
	}
	return b.String()
}

func renderSessionsStatusUpdate(overview *session.Overview, focus session.ID) string {
	rendered := strings.TrimSpace(RenderSessionTree(overview, focus))
	if rendered == "" || rendered == "(no sessions)" {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Session Tree Status")
	b.WriteString("\n")
	b.WriteString(rendered)
	return b.String()
}

func renderSessionsUpdateBlock(overview *session.Overview, focus session.ID) string {
	sections := make([]string, 0, 2)
	if block := renderSessionsStatusUpdate(overview, focus); block != "" {
		sections = append(sections, block)
	}
	if block := renderOverviewChildStatusesWithTitle(overview, focus, "Current Child Status"); block != "" {
		sections = append(sections, block)
	}
	return strings.Join(sections, "\n\n")
}

func renderSessionsUpdate(overview *session.Overview, focus session.ID) string {
	block := strings.TrimSpace(renderSessionsUpdateBlock(overview, focus))
	if block == "" {
		return ""
	}
	return "# Session Tree Update\n" + block
}

func captureSessionDeltaEntry(overview *session.Overview, focus session.ID, turn, seq uint64) (SessionDeltaEntry, bool) {
	entry := SessionDeltaEntry{
		Turn:          turn,
		Seq:           seq,
		Tree:          sessionTreeLinesFromOverview(overview, focus),
		ChildStatuses: childSessionStatusesFromOverview(overview, focus),
	}
	entry.ChildStatusKnown = sessionChildStatusKnown(overview, focus)
	if len(entry.Tree) == 0 && !entry.ChildStatusKnown {
		return SessionDeltaEntry{}, false
	}
	return entry, true
}

func childSessionStatusesFromOverview(overview *session.Overview, focus session.ID) []ChildSessionStatusState {
	if overview == nil || overview.Graph == nil {
		return nil
	}
	ft, ok := overview.Graph.Get(focus)
	if !ok || ft == nil || len(ft.Children) == 0 {
		return nil
	}
	childIDs := append([]session.ID(nil), ft.Children...)
	sort.Slice(childIDs, func(i, j int) bool { return childIDs[i] < childIDs[j] })
	out := make([]ChildSessionStatusState, 0, len(childIDs))
	for _, cid := range childIDs {
		ct, ok := overview.Graph.Get(cid)
		if !ok || ct == nil {
			continue
		}
		out = append(out, ChildSessionStatusState{
			SessionID: uint64(cid),
			State:     oneLine(overview.DisplayStatus(cid)),
			Target:    oneLine(ct.Summary),
		})
	}
	return out
}

func sessionChildStatusKnown(overview *session.Overview, focus session.ID) bool {
	if overview == nil || overview.Graph == nil {
		return false
	}
	_, ok := overview.Graph.Get(focus)
	return ok
}

func renderSessionDeltaUpdate(entry SessionDeltaEntry) string {
	sections := make([]string, 0, 2)
	if block := strings.TrimSpace(renderSessionTreeFromLines(entry.Tree)); block != "" {
		sections = append(sections, "### Session Tree Status\n"+block)
	}
	if block := renderChildStatusesFromSnapshot(entry.ChildStatuses, entry.ChildStatusKnown, "Current Child Status"); block != "" {
		sections = append(sections, block)
	}
	if len(sections) == 0 {
		return ""
	}
	return "## Session Tree Update\n" + strings.Join(sections, "\n\n")
}

func renderSessionDeltasUpdate(items []SessionDeltaEntry) string {
	if len(items) == 0 {
		return ""
	}
	sorted := cloneSessionDeltas(items)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Seq == sorted[j].Seq {
			return sorted[i].Turn < sorted[j].Turn
		}
		return sorted[i].Seq < sorted[j].Seq
	})
	sections := make([]string, 0, len(sorted))
	for _, item := range sorted {
		if block := renderSessionDeltaUpdate(item); block != "" {
			sections = append(sections, block)
		}
	}
	return strings.Join(sections, "\n\n")
}

func renderCurrentDurableState(state DurableState, replyProtocol llmreply.Protocol) string {
	var b strings.Builder
	b.WriteString("# Current Durable State")
	if durableStateEmpty(state) {
		b.WriteString("\n\nSpoken Language:")
		b.WriteString("\n- ")
		b.WriteString(currentDurableSpokenLanguageReminder(replyProtocol))
		b.WriteString("\n- If it is still unset, default to the user's language unless the user explicitly requests another language.")
		b.WriteString("\n\n(empty; no durable state yet. Add it with durable commands when needed.)")
		return b.String()
	}
	if spokenLanguage := oneLine(state.SpokenLanguage); spokenLanguage != "" {
		b.WriteString("\n\nYour Spoken Language:")
		b.WriteString("\n- ")
		b.WriteString(spokenLanguage)
	} else {
		b.WriteString("\n\nSpoken Language:")
		b.WriteString("\n- ")
		b.WriteString(currentDurableSpokenLanguageReminder(replyProtocol))
		b.WriteString("\n- If it is still unset, default to the user's language unless the user explicitly requests another language.")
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

func currentDurableSpokenLanguageReminder(replyProtocol llmreply.Protocol) string {
	return "Reminder: set the language for " + presentationChannelNoun(replyProtocol) + " with `durable.spoken_language(...)`."
}

func renderDurableUpdate(state DurableState) string {
	block := strings.TrimSpace(renderCurrentDurableState(state, llmreply.ProtocolResponsesJSON))
	if block == "" {
		return ""
	}
	block = strings.TrimPrefix(block, "# Current Durable State")
	block = strings.TrimLeft(block, "\n")
	return "# Durable Update\n" + block
}

func renderCurrentPlanState(state PlanState) string {
	var b strings.Builder
	b.WriteString("# Current Plan")
	if len(state.Items) == 0 {
		b.WriteString("\n(empty; no plan yet. Add it with plan commands when needed.)")
		return b.String()
	}
	index := 0
	for _, item := range state.Items {
		if strings.TrimSpace(item.Step) == "" || strings.TrimSpace(item.Status) == "" {
			continue
		}
		index++
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf("%d. [", index))
		b.WriteString(oneLine(item.Status))
		b.WriteString("] ")
		b.WriteString(oneLine(item.Step))
		if note := oneLine(item.Note); note != "" {
			b.WriteString("\n  note: ")
			b.WriteString(note)
		}
	}
	return b.String()
}

func renderPlanUpdate(state PlanState) string {
	block := strings.TrimSpace(renderCurrentPlanState(state))
	if block == "" {
		return ""
	}
	block = strings.TrimPrefix(block, "# Current Plan")
	block = strings.TrimLeft(block, "\n")
	return "# Plan Update\n" + block
}

func normalizedPlanItems(items []PlanItemState) []PlanItemState {
	out := make([]PlanItemState, 0, len(items))
	for _, item := range items {
		step := strings.TrimSpace(item.Step)
		status := strings.TrimSpace(item.Status)
		note := strings.TrimSpace(item.Note)
		if step == "" || status == "" {
			continue
		}
		out = append(out, PlanItemState{Step: step, Status: status, Note: note})
	}
	return out
}

func planDeltaEqual(left, right *PlanDeltaEntry) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	leftItems := normalizedPlanItems(left.Items)
	rightItems := normalizedPlanItems(right.Items)
	if len(leftItems) != len(rightItems) {
		return false
	}
	for i := range leftItems {
		if leftItems[i] != rightItems[i] {
			return false
		}
	}
	return true
}

func renderPlanDeltaUpdate(entry PlanDeltaEntry) string {
	state := PlanState{Items: normalizedPlanItems(entry.Items)}
	return renderHistoryStatusUpdateSection("## Plan Update", renderCurrentPlanState(state), "# Current Plan")
}

func renderPlanDeltasUpdate(items []PlanDeltaEntry) string {
	if len(items) == 0 {
		return ""
	}
	sorted := clonePlanDeltas(items)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Seq == sorted[j].Seq {
			return sorted[i].Turn < sorted[j].Turn
		}
		return sorted[i].Seq < sorted[j].Seq
	})
	sections := make([]string, 0, len(sorted))
	for _, item := range sorted {
		if block := renderPlanDeltaUpdate(item); block != "" {
			sections = append(sections, block)
		}
	}
	return strings.Join(sections, "\n\n")
}

func BuildConversationHistoryMessages(overview *session.Overview, sid session.ID, lc LocalContext, replyProtocol llmreply.Protocol, permissionGroups *PermissionGroups) []session.LLMMessage {
	return buildHistoryMessagesFromBundles(overview, sid, lc, replyProtocol, permissionGroups)
}

func RenderTurnHistoryUpdates(overview *session.Overview, sid session.ID, bundle TurnBundle, lc LocalContext, permissionGroups *PermissionGroups) string {
	return renderTurnHistoryUpdates(overview, sid, bundle, lc, permissionGroups)
}

func latestAssistantBundleTurn(bundles []TurnBundle) uint64 {
	var latest uint64
	for _, bundle := range bundles {
		if bundle.Reply == nil {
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

func renderTurnTranscript(bundle TurnBundle, replyProtocol llmreply.Protocol) (string, string) {
	if bundle.Turn == 0 {
		return "", ""
	}
	if bundle.Reply != nil {
		if len(bundle.Reply.ParseErrors) > 0 {
			return "", ""
		}
		content, err := llmreply.RenderLLMReply(replyProtocol, bundle.Reply)
		if err == nil && strings.TrimSpace(content) != "" {
			return content, "assistant"
		}
	}
	if bundle.Reply != nil {
		speech := oneLine(bundle.Reply.Status.Speech)
		if speech != "" {
			return "Assistant transcript: " + speech, "developer"
		}
	}
	return "", ""
}

func renderTurnHistoryUpdateParts(overview *session.Overview, sid session.ID, bundle TurnBundle, lc LocalContext, permissionGroups *PermissionGroups) []content.Part {
	parseErrorsBlock := renderTurnParseErrors(turnBundleParseErrors(bundle))
	scriptOutputs := storedOrDerivedScriptOutputs(bundle)
	patches := storedOrDerivedTurnPatchDeltas(bundle)
	statusUpdates := renderTurnHistoryStatusUpdates(overview, sid, bundle, lc, permissionGroups)
	if isPurePendingUserTurn(bundle) {
		return nil
	}
	if parseErrorsBlock != "" && len(scriptOutputs) == 0 && len(patches) == 0 && statusUpdates == "" {
		return []content.Part{content.TextPart(parseErrorsBlock)}
	}

	parts := make([]content.Part, 0, 4)
	appendTextHistoryPart := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		parts = append(parts, content.TextPart(text))
	}

	if parseErrorsBlock != "" {
		appendTextHistoryPart(parseErrorsBlock)
	}
	parts = append(parts, renderTurnScriptOutputParts(bundle.ActionEvents, scriptOutputs)...)
	appendTextHistoryPart(renderPatchDeltasBlock(patches))
	appendTextHistoryPart(statusUpdates)
	if !content.HasUsableParts(parts) {
		return nil
	}
	return parts
}

func renderTurnHistoryUpdates(overview *session.Overview, sid session.ID, bundle TurnBundle, lc LocalContext, permissionGroups *PermissionGroups) string {
	return strings.TrimSpace(content.PartsSummary(renderTurnHistoryUpdateParts(overview, sid, bundle, lc, permissionGroups)))
}

func isPurePendingUserTurn(bundle TurnBundle) bool {
	if len(bundle.UserMessages) == 0 {
		return false
	}
	if bundle.Reply != nil {
		return false
	}
	if len(turnBundleParseErrors(bundle)) > 0 || len(bundle.ActionEvents) > 0 || len(bundle.ScriptOutputs) > 0 || len(bundle.PatchDeltas) > 0 || len(bundle.SessionDeltas) > 0 || len(bundle.PlanDeltas) > 0 || len(bundle.DurableDeltas) > 0 {
		return false
	}
	return true
}

func renderTurnHistoryStatusUpdates(overview *session.Overview, sid session.ID, bundle TurnBundle, lc LocalContext, permissionGroups *PermissionGroups) string {
	sections := storedTurnHistoryStatusUpdates(bundle, lc)
	if bundle.Turn != 0 && bundle.Turn == lc.CurrentTurn {
		if allowPermission(permissionGroups, PermissionGroupSession) && len(bundle.SessionDeltas) == 0 && lc.StatusUpdates.Sessions {
			if block := renderSessionHistoryUpdate(overview, sid); block != "" {
				sections = append(sections, block)
			}
		}
		if len(bundle.PlanDeltas) == 0 && lc.StatusUpdates.Plan {
			if block := renderPlanDeltaUpdate(PlanDeltaEntry{Items: normalizedPlanItems(lc.PlanState.Items)}); block != "" {
				sections = append(sections, block)
			}
		}
	}
	if len(sections) == 0 {
		return ""
	}
	return strings.Join(sections, "\n\n")
}

func renderHistoryStatusUpdateSection(title, block, trimHeading string) string {
	block = strings.TrimSpace(block)
	if block == "" {
		return ""
	}
	if trimHeading != "" {
		block = strings.TrimPrefix(block, trimHeading)
		block = strings.TrimLeft(block, "\n")
	}
	block = strings.TrimSpace(block)
	if block == "" {
		return ""
	}
	return title + "\n" + block
}

func renderSessionHistoryUpdate(overview *session.Overview, sid session.ID) string {
	entry, ok := captureSessionDeltaEntry(overview, sid, 0, 0)
	if !ok {
		return ""
	}
	return renderSessionDeltaUpdate(entry)
}

func storedTurnHistoryStatusUpdates(bundle TurnBundle, lc LocalContext) []string {
	sections := make([]string, 0, 4)
	for _, block := range []string{
		renderSessionDeltasUpdate(bundle.SessionDeltas),
		renderPlanDeltasUpdate(bundle.PlanDeltas),
	} {
		if block = strings.TrimSpace(block); block != "" {
			sections = append(sections, block)
		}
	}
	if block := renderTurnDurableUpdate(bundle, lc); block != "" {
		sections = append(sections, block)
	}
	return sections
}

func renderTurnScriptOutputBlock(actionEvents []ActionEventEntry, windows []string) string {
	title := "# Script Output"
	if hasScriptCompileError(actionEvents) {
		title = "# Script Compile Error"
	}
	var b strings.Builder
	b.WriteString(title)
	if len(windows) == 0 {
		b.WriteString("\n(empty)")
		return b.String()
	}
	for _, window := range windows {
		b.WriteString("\n```text\n")
		b.WriteString(window)
		b.WriteString("\n```")
	}
	return b.String()
}

func renderTurnScriptOutputParts(actionEvents []ActionEventEntry, items []ScriptOutputEntry) []content.Part {
	title := "# Script Output"
	if hasScriptCompileError(actionEvents) {
		title = "# Script Compile Error"
	}
	if len(items) == 0 {
		return []content.Part{content.TextPart(title + "\n(empty)")}
	}

	parts := make([]content.Part, 0, len(items)*2+1)
	headerAdded := false
	for _, item := range items {
		window := strings.TrimSpace(renderScriptOutputWindow(item))
		extraParts := content.CloneParts(item.Parts)
		switch {
		case !headerAdded && window != "":
			parts = append(parts, content.TextPart(title+"\n```text\n"+window+"\n```"))
			headerAdded = true
		case !headerAdded && content.HasUsableParts(extraParts):
			parts = append(parts, content.TextPart(title+"\n(attached non-text artifacts below)"))
			headerAdded = true
		case !headerAdded:
			parts = append(parts, content.TextPart(title+"\n(empty)"))
			headerAdded = true
		case window != "":
			parts = append(parts, content.TextPart("```text\n"+window+"\n```"))
		}
		if content.HasUsableParts(extraParts) {
			parts = append(parts, extraParts...)
		}
	}
	if !headerAdded {
		parts = append(parts, content.TextPart(title+"\n(empty)"))
	}
	return parts
}

func RenderPatchUpdateBlock(patches []string) string {
	if len(patches) == 0 {
		return ""
	}
	title := "## Patch Update"
	if len(patches) > 1 {
		title = "## Patch Updates"
	}
	var b strings.Builder
	b.WriteString(title)
	for _, line := range patches {
		b.WriteString("\n- ")
		b.WriteString(line)
	}
	return b.String()
}

func CaptureCurrentTurnHistoryStatusUpdates(overview *session.Overview, sid session.ID, lc *LocalContext) {
	if lc == nil || lc.CurrentTurn == 0 || !lc.SessionTreePrompted {
		return
	}
	idx := ensureTurnBundleIndex(lc, lc.CurrentTurn)
	if idx < 0 {
		return
	}
	if lc.StatusUpdates.Sessions {
		if entry, ok := captureSessionDeltaEntry(overview, sid, lc.CurrentTurn, 0); ok {
			entry.Seq = allocateHistorySeq(lc)
			lc.TurnBundles[idx].SessionDeltas = []SessionDeltaEntry{entry}
		} else {
			lc.TurnBundles[idx].SessionDeltas = nil
		}
	}
	if lc.StatusUpdates.Plan {
		currentPlanDelta := PlanDeltaEntry{
			Turn:  lc.CurrentTurn,
			Items: normalizedPlanItems(lc.PlanState.Items),
		}
		var lastStoredPlanDelta *PlanDeltaEntry
		for i := idx - 1; i >= 0; i-- {
			if len(lc.TurnBundles[i].PlanDeltas) > 0 {
				last := lc.TurnBundles[i].PlanDeltas[len(lc.TurnBundles[i].PlanDeltas)-1]
				lastStoredPlanDelta = &last
				break
			}
		}
		if planDeltaEqual(lastStoredPlanDelta, &currentPlanDelta) {
			lc.TurnBundles[idx].PlanDeltas = nil
		} else {
			currentPlanDelta.Seq = allocateHistorySeq(lc)
			lc.TurnBundles[idx].PlanDeltas = []PlanDeltaEntry{currentPlanDelta}
		}
	}
}

func renderTurnParseErrors(items []string) string {
	items = filterNonEmpty(items)
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("# Reply Parse Errors")
	b.WriteString("\nYour last LLM reply was rejected. Fix the next reply by:")
	b.WriteString("\n- outputting exactly one `<reply>...</reply>` block")
	b.WriteString("\n- including exactly one `<state>...</state>` block and exactly one `<target>...</target>` block")
	b.WriteString("\n- putting every protocol tag on its own line at column 0")
	b.WriteString("\n- replying with `<speak>...</speak>` whenever the prompt requires it")
	b.WriteString("\n- using `<script>...</script>` only when `state=working`")
	b.WriteString("\n- never placing a raw closing tag like `</reply>`, `</state>`, `</target>`, `</speak>`, or `</script>` alone on a line inside block content")
	b.WriteString("\n- if you must mention `</speak>` literally in user-facing text, write `` `</speak>` `` instead")
	b.WriteString("\n- emitting only the corrected reply, with no extra text outside `<reply>`")
	b.WriteString("\n\nSpecific parser errors:")
	for _, item := range items {
		b.WriteString("\n- ")
		b.WriteString(oneLine(item))
	}
	return b.String()
}

func turnBundleParseErrors(bundle TurnBundle) []string {
	if bundle.Reply == nil {
		return nil
	}
	return filterNonEmpty(bundle.Reply.ParseErrors)
}

func renderMostRecentDeliveredSpeech(lc LocalContext) string {
	speech, turnsAgo := mostRecentDeliveredSpeech(lc)
	if speech == "" || turnsAgo < 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Most Recent Delivered Speech (%d turn", turnsAgo)
	if turnsAgo != 1 {
		b.WriteString("s")
	}
	b.WriteString(" ago)\n```text\n")
	b.WriteString(speech)
	b.WriteString("\n```")
	return b.String()
}

func mostRecentDeliveredSpeech(lc LocalContext) (string, int) {
	if len(lc.TurnBundles) == 0 || lc.CurrentTurn == 0 {
		return "", -1
	}
	bundles := sortedTurnBundles(lc.TurnBundles)
	for i := len(bundles) - 1; i >= 0; i-- {
		speech := ""
		if bundles[i].Reply != nil {
			speech = strings.TrimSpace(bundles[i].Reply.Status.Speech)
		}
		if speech == "" {
			continue
		}
		if bundles[i].Turn == 0 || bundles[i].Turn > lc.CurrentTurn {
			return speech, 0
		}
		return speech, int(lc.CurrentTurn-bundles[i].Turn) + 1
	}
	return "", -1
}

type applyPatchTurnResult struct {
	Path    string
	Applied bool
	Err     string
}

func SummarizeTurnPatchUpdates(items []ActionEventEntry) []string {
	deltas := CollectTurnPatchDeltas(items)
	if len(deltas) == 0 {
		return nil
	}
	out := make([]string, 0, len(deltas))
	for _, item := range deltas {
		out = append(out, renderPatchDeltaSummary(item))
	}
	return out
}

func CollectTurnPatchDeltas(items []ActionEventEntry) []PatchDeltaEntry {
	if len(items) == 0 {
		return nil
	}
	events := cloneActionEvents(items)
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Seq == events[j].Seq {
			return events[i].ActionID < events[j].ActionID
		}
		return events[i].Seq < events[j].Seq
	})

	var out []PatchDeltaEntry
	for _, item := range events {
		if item.Stale || item.EventKind != ActionEventKindResult {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(item.Kind), string(action.KindApplyPatch)) {
			continue
		}
		diffDeltas := applyPatchTurnDeltasFromDiff(item.Output["diff"])
		diffIndex := 0
		for _, result := range applyPatchTurnResultsFromAny(item.Output["results"]) {
			path := strings.TrimSpace(result.Path)
			if path == "" {
				continue
			}
			if result.Err == "" {
				matched := false
				for diffIndex < len(diffDeltas) {
					delta := diffDeltas[diffIndex]
					diffIndex++
					if strings.TrimSpace(delta.Path) != path {
						continue
					}
					delta.Turn = item.Turn
					if delta.Seq == 0 {
						delta.Seq = item.Seq
					}
					out = append(out, delta)
					matched = true
					break
				}
				if !matched {
					out = append(out, PatchDeltaEntry{
						Turn:    item.Turn,
						Seq:     item.Seq,
						Path:    path,
						Failed:  true,
						Failure: "failed",
					})
				}
			} else if result.Err != "" {
				out = append(out, PatchDeltaEntry{
					Turn:    item.Turn,
					Seq:     item.Seq,
					Path:    path,
					Failed:  true,
					Failure: result.Err,
				})
			} else {
				out = append(out, PatchDeltaEntry{
					Turn:    item.Turn,
					Seq:     item.Seq,
					Path:    path,
					Failed:  true,
					Failure: "failed",
				})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func renderPatchDeltaSummary(delta PatchDeltaEntry) string {
	path := strings.TrimSpace(delta.Path)
	if path == "" {
		path = "(unknown path)"
	}
	if delta.Failed {
		failure := strings.TrimSpace(delta.Failure)
		if failure == "" || strings.EqualFold(failure, "unknown error") || strings.EqualFold(failure, "failed") {
			return path + ": failed"
		}
		return fmt.Sprintf("%s: %s", path, failure)
	}
	switch {
	case delta.Deleted && delta.Added == 0 && delta.Removed == 0:
		return path + ": deleted file"
	default:
		return fmt.Sprintf("%s: +%d -%d", path, delta.Added, delta.Removed)
	}
}

func applyPatchTurnResultsFromAny(raw any) []applyPatchTurnResult {
	switch items := raw.(type) {
	case []map[string]any:
		out := make([]applyPatchTurnResult, 0, len(items))
		for _, item := range items {
			errText := strings.TrimSpace(anyStringValue(item["err"]))
			summaryErr := ""
			if errText != "" {
				summaryErr = ApplyPatchTurnFailureSummary(errText)
			}
			out = append(out, applyPatchTurnResult{
				Path:    strings.TrimSpace(anyStringValue(item["path"])),
				Applied: errText == "",
				Err:     summaryErr,
			})
		}
		return out
	case []any:
		out := make([]applyPatchTurnResult, 0, len(items))
		for _, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			errText := strings.TrimSpace(anyStringValue(m["err"]))
			summaryErr := ""
			if errText != "" {
				summaryErr = ApplyPatchTurnFailureSummary(errText)
			}
			out = append(out, applyPatchTurnResult{
				Path:    strings.TrimSpace(anyStringValue(m["path"])),
				Applied: errText == "",
				Err:     summaryErr,
			})
		}
		return out
	default:
		return nil
	}
}

func ApplyPatchTurnFailureSummary(errText string) string {
	errText = oneLine(errText)
	if errText == "" {
		return "unknown error"
	}
	if strings.HasPrefix(strings.ToLower(errText), "apply_patch failed:") {
		errText = strings.TrimSpace(errText[len("apply_patch failed:"):])
	} else if strings.HasPrefix(strings.ToLower(errText), "apply_patch:") {
		errText = strings.TrimSpace(errText[len("apply_patch:"):])
	}
	lower := strings.ToLower(errText)
	for _, marker := range []string{`\n`, "search started near file line", "last matched:", "expected line:", "nearby lines:", "no lines in this hunk matched the current file content"} {
		if idx := strings.Index(lower, strings.ToLower(marker)); idx >= 0 {
			errText = strings.TrimSpace(errText[:idx])
			lower = strings.ToLower(errText)
		}
	}
	for {
		idx := strings.Index(errText, ": ")
		if idx < 0 {
			break
		}
		prefix := strings.TrimSpace(errText[:idx])
		suffix := strings.TrimSpace(errText[idx+2:])
		if prefix == "" || suffix == "" {
			break
		}
		if strings.HasPrefix(strings.ToLower(prefix), "open ") {
			openTarget := strings.TrimSpace(prefix[len("open "):])
			if strings.Contains(openTarget, `:\`) || strings.Contains(openTarget, ":/") {
				errText = suffix
				lower = strings.ToLower(errText)
				continue
			}
		}
		if strings.Contains(prefix, "/") || strings.Contains(prefix, `\`) || strings.Contains(prefix, ".") {
			errText = suffix
			lower = strings.ToLower(errText)
			continue
		}
		break
	}
	if strings.HasPrefix(lower, "read ") && (strings.Contains(lower, `:\`) || strings.Contains(lower, ":/")) {
		return "path not found"
	}
	if strings.HasPrefix(lower, "open ") && (strings.Contains(lower, `:\`) || strings.Contains(lower, ":/")) {
		return "path not found"
	}
	if idx := strings.Index(lower, ": read "); idx >= 0 {
		target := lower[idx+len(": read "):]
		if strings.Contains(target, `:\`) || strings.Contains(target, ":/") {
			return "path not found"
		}
	}
	if idx := strings.Index(lower, ": open "); idx >= 0 {
		target := lower[idx+len(": open "):]
		if strings.Contains(target, `:\`) || strings.Contains(target, ":/") {
			return "path not found"
		}
	}
	if strings.Contains(lower, "failed to locate hunk") {
		return "failed to locate hunk"
	}
	if strings.Contains(lower, "context mismatch") {
		return "context mismatch"
	}
	if strings.Contains(lower, "delete mismatch") {
		return "delete mismatch"
	}
	if strings.Contains(lower, "already exists") {
		return "file already exists"
	}
	if strings.Contains(lower, "does not exist") {
		return "file does not exist"
	}
	if strings.Contains(lower, "cannot find the path specified") {
		return "path not found"
	}
	if errText == "" {
		return "unknown error"
	}
	return errText
}

func applyPatchTurnDeltasFromDiff(raw any) []PatchDeltaEntry {
	diff, _ := raw.(string)
	diff = strings.TrimSpace(diff)
	if diff == "" {
		return nil
	}
	doc, err := tool.ParseApplyPatchDocument(diff)
	if err != nil {
		return nil
	}
	out := make([]PatchDeltaEntry, 0, len(doc.Ops))
	for _, op := range doc.Ops {
		path := strings.TrimSpace(op.Path)
		if moveTo := strings.TrimSpace(op.MoveTo); moveTo != "" {
			path = moveTo
		}
		if path == "" {
			continue
		}
		delta := PatchDeltaEntry{Path: path}
		switch op.Kind {
		case tool.PatchOpAdd:
			delta.Added += len(op.Add)
		case tool.PatchOpDelete:
			delta.Deleted = true
		case tool.PatchOpUpdate:
			for _, hunk := range op.Hunks {
				for _, line := range hunk.Lines {
					switch line.Kind {
					case '+':
						delta.Added++
					case '-':
						delta.Removed++
					}
				}
			}
		}
		out = append(out, delta)
	}
	return out
}

func storedOrDerivedTurnPatchDeltas(bundle TurnBundle) []PatchDeltaEntry {
	if len(bundle.PatchDeltas) > 0 {
		deltas := clonePatchDeltas(bundle.PatchDeltas)
		sort.SliceStable(deltas, func(i, j int) bool {
			if deltas[i].Seq == deltas[j].Seq {
				return deltas[i].Path < deltas[j].Path
			}
			return deltas[i].Seq < deltas[j].Seq
		})
		return deltas
	}
	return CollectTurnPatchDeltas(bundle.ActionEvents)
}

func renderPatchDeltasBlock(items []PatchDeltaEntry) string {
	if len(items) == 0 {
		return ""
	}
	title := "## Patch Update"
	if len(items) > 1 {
		title = "## Patch Updates"
	}
	var b strings.Builder
	b.WriteString(title)
	for _, item := range items {
		b.WriteString("\n- ")
		b.WriteString(renderPatchDeltaSummary(item))
	}
	return b.String()
}

func RenderPatchDeltasBlock(items []PatchDeltaEntry) string {
	return renderPatchDeltasBlock(items)
}

func anyStringValue(v any) string {
	s, _ := v.(string)
	return s
}

func anyBoolValue(v any) bool {
	b, _ := v.(bool)
	return b
}

func storedOrDerivedScriptOutputs(bundle TurnBundle) []ScriptOutputEntry {
	if len(bundle.ScriptOutputs) > 0 {
		items := cloneScriptOutputs(bundle.ScriptOutputs)
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Seq == items[j].Seq {
				return items[i].ActionID < items[j].ActionID
			}
			return items[i].Seq < items[j].Seq
		})
		return items
	}
	return collectScriptOutputsFromActionEvents(bundle.ActionEvents)
}

func collectScriptOutputsFromActionEvents(items []ActionEventEntry) []ScriptOutputEntry {
	if len(items) == 0 {
		return nil
	}
	scriptItems := make([]ScriptOutputEntry, 0, len(items))
	for _, item := range items {
		if script, ok := scriptOutputFromActionEvent(item); ok {
			scriptItems = append(scriptItems, script)
		}
	}
	sort.SliceStable(scriptItems, func(i, j int) bool { return scriptItems[i].Seq < scriptItems[j].Seq })
	return scriptItems
}

func scriptOutputFromActionEvent(item ActionEventEntry) (ScriptOutputEntry, bool) {
	if item.EventKind != ActionEventKindResult {
		return ScriptOutputEntry{}, false
	}
	if !strings.EqualFold(strings.TrimSpace(item.Kind), string(action.KindScript)) {
		return ScriptOutputEntry{}, false
	}
	return ScriptOutputEntry{
		Turn:     item.Turn,
		Seq:      item.Seq,
		ActionID: item.ActionID,
		Status:   strings.TrimSpace(item.Status),
		Summary:  strings.TrimSpace(item.Summary),
		Display:  strings.TrimSpace(item.Display),
		Logs:     scriptOutputLogsFromAny(item.Output["logs"]),
		Parts:    scriptOutputPartsFromAny(item.Output["parts"]),
	}, true
}

func renderScriptOutputWindows(items []ScriptOutputEntry) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if window := renderScriptOutputWindow(item); window != "" {
			out = append(out, window)
		}
	}
	return out
}

func renderScriptOutputWindow(item ScriptOutputEntry) string {
	summary := strings.TrimSpace(item.Summary)
	status := strings.TrimSpace(item.Status)

	entries := scriptHistoryEntriesFromStored(item)
	display := strings.TrimSpace(item.Display)
	seq := len(entries)
	if len(entries) == 0 && display != "" {
		for _, line := range strings.Split(display, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			seq++
			entries = append(entries, scriptHistoryEntry{Seq: seq, Text: line, Profile: scriptHistoryProfileMedium})
		}
	}
	switch status {
	case string(tool.StatusErrored), string(tool.StatusTimedOut), string(tool.StatusCancelled):
		if summary != "" && !strings.Contains(display, summary) {
			seq++
			entries = append(entries, scriptHistoryEntry{
				Seq:       seq,
				Text:      summary,
				Profile:   scriptHistoryProfileError,
				DelayDrop: true,
			})
		}
	default:
		if display == "" && summary != "" && !isPureScriptCompletionSummary(summary) {
			seq++
			entries = append(entries, scriptHistoryEntry{
				Seq:     seq,
				Text:    summary,
				Profile: scriptHistoryProfileMedium,
			})
		}
	}
	return truncateScriptHistoryWindow(entries)
}

func scriptHistoryEntriesFromAction(item ActionEventEntry) []scriptHistoryEntry {
	if script, ok := scriptOutputFromActionEvent(item); ok {
		return scriptHistoryEntriesFromStored(script)
	}
	return nil
}

func scriptHistoryEntriesFromStored(item ScriptOutputEntry) []scriptHistoryEntry {
	if len(item.Logs) == 0 {
		return nil
	}
	out := make([]scriptHistoryEntry, 0, len(item.Logs))
	for i, m := range item.Logs {
		text := strings.TrimSpace(m.Text)
		if text == "" {
			continue
		}
		profile := scriptHistoryProfileMedium
		switch strings.ToLower(strings.TrimSpace(m.Profile)) {
		case "low", "short":
			profile = scriptHistoryProfileShort
		case "high", "long":
			profile = scriptHistoryProfileLong
		case "error":
			profile = scriptHistoryProfileError
		}
		headChars := m.HeadChars
		tailChars := m.TailChars
		out = append(out, scriptHistoryEntry{
			Seq:       i + 1,
			Text:      text,
			Profile:   profile,
			HeadChars: headChars,
			TailChars: tailChars,
			DelayDrop: m.DelayDrop,
		})
	}
	return out
}

func scriptOutputLogsFromAny(raw any) []ScriptOutputLogEntry {
	rawEntries, ok := scriptHistoryRawLogEntries(raw)
	if !ok {
		return nil
	}
	out := make([]ScriptOutputLogEntry, 0, len(rawEntries))
	for _, m := range rawEntries {
		text, _ := m["text"].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		profile, _ := m["profile"].(string)
		if strings.TrimSpace(profile) == "" {
			profile, _ = m["importance"].(string)
		}
		headChars, ok := scriptHistoryIntValue(m["head_chars"])
		if !ok {
			headChars = scriptHistoryDefaultHeadCharsForProfile(scriptHistoryProfileFromText(profile))
		}
		tailChars, ok := scriptHistoryIntValue(m["tail_chars"])
		if !ok {
			tailChars = scriptHistoryDefaultTailCharsForProfile(scriptHistoryProfileFromText(profile))
		}
		delayDrop, _ := scriptHistoryBoolValue(m["delay_drop"])
		out = append(out, ScriptOutputLogEntry{
			Text:      text,
			Profile:   strings.TrimSpace(profile),
			HeadChars: headChars,
			TailChars: tailChars,
			DelayDrop: delayDrop,
		})
	}
	return out
}

func scriptHistoryProfileFromText(profile string) scriptHistoryProfile {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "low", "short":
		return scriptHistoryProfileShort
	case "high", "long":
		return scriptHistoryProfileLong
	case "error":
		return scriptHistoryProfileError
	default:
		return scriptHistoryProfileMedium
	}
}

func scriptHistoryIntValue(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func scriptHistoryBoolValue(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	default:
		return false, false
	}
}

func scriptHistoryDefaultHeadCharsForProfile(profile scriptHistoryProfile) int {
	switch profile {
	case scriptHistoryProfileShort:
		return scriptHistoryDefaultHeadCharsShort
	case scriptHistoryProfileLong:
		return scriptHistoryDefaultHeadCharsLong
	case scriptHistoryProfileError:
		return scriptHistoryDefaultHeadCharsError
	default:
		return scriptHistoryDefaultHeadCharsMedium
	}
}

func scriptHistoryDefaultTailCharsForProfile(profile scriptHistoryProfile) int {
	switch profile {
	case scriptHistoryProfileShort:
		return scriptHistoryDefaultTailCharsShort
	case scriptHistoryProfileLong:
		return scriptHistoryDefaultTailCharsLong
	case scriptHistoryProfileError:
		return scriptHistoryDefaultTailCharsError
	default:
		return scriptHistoryDefaultTailCharsMedium
	}
}

func scriptHistoryRawLogEntries(raw any) ([]map[string]any, bool) {
	switch items := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(items))
		for _, item := range items {
			m, ok := item.(map[string]any)
			if ok {
				out = append(out, m)
			}
		}
		return out, len(out) > 0
	case []map[string]any:
		return items, len(items) > 0
	default:
		return nil, false
	}
}

func scriptOutputPartsFromAny(raw any) []content.Part {
	if raw == nil {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var parts []content.Part
	if err := json.Unmarshal(data, &parts); err != nil {
		return nil
	}
	if !content.HasUsableParts(parts) {
		return nil
	}
	return content.CloneParts(parts)
}

func truncateScriptHistoryWindow(entries []scriptHistoryEntry) string {
	text := renderScriptHistoryEntries(entries, nil)
	if estimateApproxPromptTokens(text) <= maxScriptHistoryWindowTokens {
		return text
	}
	note := "(script output too long; truncated)"
	maxChars := maxScriptHistoryWindowTokens * 4
	keepChars := maxChars - utf8.RuneCountInString(note) - 1
	if keepChars < 0 {
		keepChars = 0
	}
	compressed := compressScriptHistoryEntries(entries, keepChars)
	if compressed == "" {
		return note
	}
	return note + "\n" + strings.TrimLeftFunc(compressed, func(r rune) bool {
		return r == '\n' || r == '\r' || r == '\t' || r == ' '
	})
}

func compressScriptHistoryEntries(entries []scriptHistoryEntry, budget int) string {
	if len(entries) == 0 || budget <= 0 {
		return ""
	}
	states := make([]scriptHistoryEntryState, len(entries))
	rendered := renderScriptHistoryEntries(entries, states)
	if utf8.RuneCountInString(rendered) <= budget {
		return rendered
	}
	for i := len(entries) - 1; i >= 0 && utf8.RuneCountInString(rendered) > budget; i-- {
		compaction, ok := compactScriptHistoryEntry(entries[i].Text, entries[i].HeadChars, entries[i].TailChars)
		if !ok {
			continue
		}
		states[i].Compaction = &compaction
		rendered = renderScriptHistoryEntries(entries, states)
	}
	for _, requireDelayDrop := range []bool{false, true} {
		for i := len(entries) - 1; i >= 0 && utf8.RuneCountInString(rendered) > budget; i-- {
			if states[i].Dropped || entries[i].DelayDrop != requireDelayDrop {
				continue
			}
			states[i].Dropped = true
			states[i].Compaction = nil
			rendered = renderScriptHistoryEntries(entries, states)
		}
	}
	return rendered
}

type scriptHistoryEntryState struct {
	Dropped    bool
	Compaction *scriptHistoryCompaction
}

type scriptHistoryCompaction struct {
	Start int
	End   int
}

type scriptHistoryRuneRange struct {
	Start int
	End   int
}

type scriptHistoryEntrySpan struct {
	Start int
	End   int
}

func renderScriptHistoryEntries(entries []scriptHistoryEntry, states []scriptHistoryEntryState) string {
	if len(entries) == 0 {
		return ""
	}
	original, spans := renderScriptHistoryOriginal(entries)
	ranges := scriptHistoryOmittedRanges(entries, spans, states)
	if len(ranges) == 0 {
		return strings.TrimSpace(string(original))
	}
	ranges = mergeScriptHistoryRanges(ranges)
	var b strings.Builder
	last := 0
	for _, r := range ranges {
		if r.Start > last {
			b.WriteString(string(original[last:r.Start]))
		}
		b.WriteString(scriptHistoryOmittedMarker(r.End - r.Start))
		last = r.End
	}
	if last < len(original) {
		b.WriteString(string(original[last:]))
	}
	return strings.TrimSpace(b.String())
}

func renderScriptHistoryOriginal(entries []scriptHistoryEntry) ([]rune, []scriptHistoryEntrySpan) {
	var original []rune
	spans := make([]scriptHistoryEntrySpan, len(entries))
	for i, entry := range entries {
		text := []rune(strings.TrimSpace(entry.Text))
		if i > 0 {
			original = append(original, '\n')
		}
		spans[i].Start = len(original)
		original = append(original, text...)
		spans[i].End = len(original)
	}
	return original, spans
}

func scriptHistoryOmittedRanges(entries []scriptHistoryEntry, spans []scriptHistoryEntrySpan, states []scriptHistoryEntryState) []scriptHistoryRuneRange {
	if len(entries) == 0 {
		return nil
	}
	if len(states) < len(entries) {
		padded := make([]scriptHistoryEntryState, len(entries))
		copy(padded, states)
		states = padded
	}
	ranges := make([]scriptHistoryRuneRange, 0, len(entries))
	for i := range entries {
		if states[i].Compaction == nil || states[i].Dropped {
			continue
		}
		start := spans[i].Start + states[i].Compaction.Start
		end := spans[i].Start + states[i].Compaction.End
		if start < end {
			ranges = append(ranges, scriptHistoryRuneRange{Start: start, End: end})
		}
	}
	for i := 0; i < len(entries); {
		if !states[i].Dropped {
			i++
			continue
		}
		j := i
		for j+1 < len(entries) && states[j+1].Dropped {
			j++
		}
		start := spans[i].Start
		end := spans[j].End
		if i > 0 {
			start--
		} else if j < len(entries)-1 {
			end++
		}
		if start < end {
			ranges = append(ranges, scriptHistoryRuneRange{Start: start, End: end})
		}
		i = j + 1
	}
	return ranges
}

func mergeScriptHistoryRanges(ranges []scriptHistoryRuneRange) []scriptHistoryRuneRange {
	if len(ranges) <= 1 {
		return ranges
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].Start == ranges[j].Start {
			return ranges[i].End < ranges[j].End
		}
		return ranges[i].Start < ranges[j].Start
	})
	merged := make([]scriptHistoryRuneRange, 0, len(ranges))
	current := ranges[0]
	for _, r := range ranges[1:] {
		if r.Start <= current.End {
			if r.End > current.End {
				current.End = r.End
			}
			continue
		}
		merged = append(merged, current)
		current = r
	}
	merged = append(merged, current)
	return merged
}

func compactScriptHistoryEntry(text string, headHint, tailHint int) (scriptHistoryCompaction, bool) {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) == 0 {
		return scriptHistoryCompaction{}, false
	}
	head := headHint
	tail := tailHint
	if head < 0 {
		head = 0
	}
	if tail < 0 {
		tail = 0
	}
	if head > len(runes) {
		head = len(runes)
	}
	if tail > len(runes) {
		tail = len(runes)
	}
	for head+tail >= len(runes) && (head > 0 || tail > 0) {
		if tail > head {
			tail--
			continue
		}
		if head > 0 {
			head--
			continue
		}
		tail--
	}
	omitted := len(runes) - head - tail
	if omitted <= 0 {
		return scriptHistoryCompaction{}, false
	}
	for {
		markerLen := utf8.RuneCountInString(scriptHistoryOmittedMarker(omitted))
		if head+markerLen+tail < len(runes) {
			return scriptHistoryCompaction{Start: head, End: len(runes) - tail}, true
		}
		if head == 0 && tail == 0 {
			if markerLen < len(runes) {
				return scriptHistoryCompaction{Start: 0, End: len(runes)}, true
			}
			return scriptHistoryCompaction{}, false
		}
		if tail > head {
			tail--
		} else if head > 0 {
			head--
		} else if tail > 0 {
			tail--
		}
		omitted = len(runes) - head - tail
		if omitted <= 0 {
			return scriptHistoryCompaction{}, false
		}
	}
}

func scriptHistoryOmittedMarker(chars int) string {
	if chars < 0 {
		chars = 0
	}
	return fmt.Sprintf("...(%d chars omitted)...", chars)
}

func estimateApproxPromptTokens(text string) int {
	if text == "" {
		return 0
	}
	return utf8.RuneCountInString(text) / 4
}

func hasScriptCompileError(items []ActionEventEntry) bool {
	for _, item := range items {
		if !strings.EqualFold(strings.TrimSpace(item.Kind), string(action.KindScript)) {
			continue
		}
		if strings.TrimSpace(item.Status) != string(tool.StatusErrored) {
			continue
		}
		summary := strings.ToLower(strings.TrimSpace(item.Summary))
		display := strings.ToLower(strings.TrimSpace(item.Display))
		if strings.Contains(summary, "compile error") || strings.Contains(display, "compile error") {
			return true
		}
	}
	return false
}

func isPureScriptCompletionSummary(summary string) bool {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return false
	}
	if summary == "starlark script completed" {
		return true
	}
	return strings.HasPrefix(summary, "starlark script completed with ")
}

func renderDurableDeltasBlock(items []DurableDeltaEntry) string {
	return renderDurableDeltasBlockFromState(items, nil)
}

func renderDurableDeltasBlockFromState(items []DurableDeltaEntry, before *DurableState) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	state := DurableState{}
	if before != nil {
		state = cloneDurableState(*before)
	}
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

func RenderDurableDeltasBlock(items []DurableDeltaEntry) string {
	return renderDurableDeltasBlock(items)
}

func renderTurnDurableUpdate(bundle TurnBundle, lc LocalContext) string {
	if len(bundle.DurableDeltas) == 0 {
		return ""
	}
	deltas := append([]DurableDeltaEntry(nil), bundle.DurableDeltas...)
	sort.SliceStable(deltas, func(i, j int) bool { return deltas[i].Seq < deltas[j].Seq })
	before := durableStateBeforeTurn(lc, bundle.Turn)
	body := renderDurableDeltasBlockFromState(deltas, &before)
	body = strings.TrimSpace(strings.TrimPrefix(body, "Durable deltas:"))
	body = strings.TrimLeft(body, "\n")
	if body == "" {
		return ""
	}
	return "## Durable Update\n" + body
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
	case action.DurableMethodSetSpokenLanguage:
		if before != nil && strings.TrimSpace(before.SpokenLanguage) != "" {
			return "spoken language updated"
		}
		return "spoken language set"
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
	case action.DurableMethodSetSpokenLanguage:
		prev := "(default to the user's language)"
		if before != nil && strings.TrimSpace(before.SpokenLanguage) != "" {
			prev = oneLine(before.SpokenLanguage)
		}
		next := oneLine(delta.Update.SpokenLanguage)
		if next == "" {
			next = "(default to the user's language)"
		}
		return []string{"spoken_language: " + prev + " -> " + next}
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
	return renderTurnHistoryUpdates(nil, 0, bundle, lc, nil)
}

func RenderTurnActionUpdates(bundle TurnBundle, lc LocalContext) string {
	return renderTurnActionUpdates(bundle, lc)
}

func renderOverviewChildStatuses(overview *session.Overview, focus session.ID) string {
	return renderOverviewChildStatusesWithTitle(overview, focus, "Child Status")
}

func renderOverviewChildStatusesWithTitle(overview *session.Overview, focus session.ID, title string) string {
	return renderChildStatusesFromSnapshot(childSessionStatusesFromOverview(overview, focus), sessionChildStatusKnown(overview, focus), title)
}

func renderChildStatusesFromSnapshot(items []ChildSessionStatusState, known bool, title string) string {
	if !known {
		return ""
	}
	if len(items) == 0 {
		return "### " + title + "\n(no child sessions yet)"
	}
	var b strings.Builder
	b.WriteString("### ")
	b.WriteString(title)
	for _, item := range items {
		parts := []string{fmt.Sprintf("state=`%s`", oneLine(item.State))}
		if target := oneLine(item.Target); target != "" {
			parts = append(parts, fmt.Sprintf("target=%s", target))
		}
		b.WriteString("\n- session ")
		b.WriteString(fmt.Sprintf("%d", item.SessionID))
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
