package agent

import (
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
)

func RenderAvailableActions(actionSet *ActionSet) string {
	if actionSet == nil {
		return "(no action set)"
	}

	ids := actionSet.List()
	if len(ids) == 0 {
		return "(no actions allowed)"
	}

	sort.Slice(ids, func(i, j int) bool {
		if ids[i].Kind != ids[j].Kind {
			return ids[i].Kind < ids[j].Kind
		}
		return ids[i].Name < ids[j].Name
	})

	var b strings.Builder
	writeActionBlockRules(&b)
	b.WriteString("\n\n")
	writeTrackedActionSemantics(&b)

	for _, id := range ids {
		b.WriteString("\n\n")
		switch id.Kind {
		case action.KindFilesystem:
			writeFilesystemAction(&b)
		case action.KindTerminal:
			writeTerminalAction(&b)
		case action.KindApplyPatch:
			writeApplyPatchAction(&b)
		case action.KindTask:
			writeTaskAction(&b)
		case action.KindDurable:
			writeDurableAction(&b)
		case action.KindSay:
			writeSayAction(&b)
		case action.KindStop:
			writeStopAction(&b)
		case action.KindKill:
			writeKillAction(&b)
		default:
			writeGenericAction(&b, id.Kind, id.Name)
		}
	}

	return strings.TrimRight(b.String(), "\n")
}

func writeActionBlockRules(b *strings.Builder) {
	b.WriteString("## Action Block Rules\n")
	b.WriteString("- One action = one fenced code block.\n")
	b.WriteString("- The fence language tag MUST be the action kind, for example: filesystem, terminal, task, durable.\n")
	b.WriteString("- Inside a block, only use fields listed for the chosen method.\n")
	b.WriteString("- Field syntax:\n")
	b.WriteString("  - single-line: key: value\n")
	b.WriteString("  - multi-line: key: | then each following line starts with |\n")
	b.WriteString("- Field types:\n")
	b.WriteString("  - string: plain text\n")
	b.WriteString("  - int: decimal integer, for example 1\n")
	b.WriteString("  - bool: true or false\n")
	b.WriteString("- Repeated fields are allowed only when a method explicitly marks them as repeatable.\n")
	b.WriteString("- Actions are issued in the order you output them.\n")
	b.WriteString("- If independent work can proceed at the same time, prefer outputting multiple actions in the same reply so the runtime can make more progress in parallel.\n")
}

func writeTrackedActionSemantics(b *strings.Builder) {
	b.WriteString("## Tracked Action Semantics\n")
	b.WriteString("- Some actions are tracked.\n")
	b.WriteString("- If a tracked action outlives its inline grace window, it may appear as a snapshot in Current Active State.\n")
	b.WriteString("- A snapshot means the action is still in progress, not completed.\n")
	b.WriteString("- Only attached running snapshots are shown with A{id} and can be cancelled through <cancel>.\n")
}

func writeFilesystemAction(b *strings.Builder) {
	b.WriteString("### filesystem\n")
	b.WriteString("Purpose: read-only filesystem inspection. It never mutates files.\n")
	b.WriteString("Tracked: yes\n\n")
	writeMethodHeader(b, "list", "List files or directories.")
	writeField(b, "method", "string", "required", false, "must be list")
	writeField(b, "path", "string", "required", true, "workspace-relative path; repeat to union multiple roots")
	writeField(b, "recurse", "bool", "optional", false, "recurse into subdirectories")
	writeField(b, "exclude", "string or literal block", "optional", true, "workspace-relative path prefix to skip")
	writeField(b, "filename_regex", "string", "optional", false, "regexp matched against entry file names")
	writeExample(b, "filesystem", []string{
		"method: list",
		"path: .",
		"path: internal/nox",
		"recurse: true",
		"exclude: build",
		"filename_regex: .*\\\\.go$",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "read_range", "Read a specific line range from one file.")
	writeField(b, "method", "string", "required", false, "must be read_range")
	writeField(b, "path", "string", "required", false, "exactly one workspace-relative file path")
	writeField(b, "start_line", "int", "required", false, "1-based first line to read")
	writeField(b, "line_count", "int", "required", false, "number of lines to read; clamped to at most 500")
	writeExample(b, "filesystem", []string{
		"method: read_range",
		"path: go.mod",
		"start_line: 1",
		"line_count: 21",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "search", "Search file contents across one or more paths.")
	writeField(b, "method", "string", "required", false, "must be search")
	writeField(b, "path", "string", "required", true, "workspace-relative file or directory path; repeat to search multiple roots")
	writeField(b, "recurse", "bool", "optional", false, "recurse into subdirectories; for directory search omission defaults to true")
	writeField(b, "exclude", "string or literal block", "optional", true, "workspace-relative path prefix to skip")
	writeField(b, "content", "string or literal block", "optional", true, "plain-text search needle; repeated fields are OR conditions")
	writeField(b, "content_regex", "string or literal block", "optional", true, "regexp search pattern; repeated fields are OR conditions")
	writeRule(b, "Provide at least one of content or content_regex.")
	writeRule(b, "Search matches file content only.")
	writeRule(b, "Search skips hidden entries, common noisy directories like .git/node_modules, and likely binary files by default.")
	writeExample(b, "filesystem", []string{
		"method: search",
		"path: .",
		"path: runs/latest.log",
		"recurse: true",
		"exclude: runs",
		"content: needle",
		"content: fallback needle",
		"content_regex: Action[A-Za-z_ ]+",
	})
}

func writeTerminalAction(b *strings.Builder) {
	b.WriteString("### terminal\n")
	b.WriteString("Purpose: execute shell commands when other actions cannot answer the question.\n")
	b.WriteString("Tracked: yes\n\n")
	writeMethodHeader(b, "run", "Run command text in a new terminal or an existing pid.")
	writeField(b, "content", "string or literal block", "required", false, "command text to execute")
	writeField(b, "pid", "int", "optional", false, "send content to an existing terminal")
	writeField(b, "terminal_type", "string", "optional", false, "create a new terminal of this type and run content")
	writeRule(b, "Provide exactly one of pid or terminal_type.")
	writeRule(b, "When using an existing pid, prefer setting <next_wake> to at least 2s unless you have a specific reason to wake sooner.")
	writeRule(b, "When creating a new terminal, prefer setting <next_wake> to at least 4s because startup and first output usually take longer.")
	writeExampleWithTitle(b, "example new terminal", "terminal", []string{
		"terminal_type: " + defaultPromptTerminalShell(),
		"content: |",
		"|go doc github.com/rivo/tview.Application.SetInputCapture",
	})
	writeExampleWithTitle(b, "example existing terminal", "terminal", []string{
		"pid: 1234",
		"content: |",
		"|go test ./...",
	})
}

func writeApplyPatchAction(b *strings.Builder) {
	b.WriteString("### apply_patch\n")
	b.WriteString("Purpose: mutate workspace files. Use this instead of filesystem for edits.\n")
	b.WriteString("Tracked: no\n\n")
	writeMethodHeader(b, "apply", "Apply a workspace patch using the custom patch format.")
	writeField(b, "content", "literal block", "required", false, "patch body in the custom *** Begin Patch / *** End Patch format")
	writeRule(b, "Paths inside the patch must stay within the project root and current task scope.")
	writeRule(b, "Always write patch text in UTF-8. If the target file uses another text encoding, the runtime will decode and convert it automatically.")
	writeExample(b, "apply_patch", []string{
		"content: |",
		"|*** Begin Patch",
		"|*** Update File: internal/nox/agent/prompt.go",
		"|@@",
		"|-old line",
		"|+new line",
		"|*** End Patch",
	})
}

func writeTaskAction(b *strings.Builder) {
	b.WriteString("### task\n")
	b.WriteString("Purpose: change the task graph by adding a child, patching a task, or deleting a task.\n")
	b.WriteString("Tracked: no\n\n")
	writeMethodHeader(b, "add_child", "Create a child task under the focused task.")
	writeField(b, "method", "string", "required", false, "must be add_child")
	writeField(b, "summary", "string", "required", false, "child intent")
	writeField(b, "acceptance", "string", "optional", false, "child acceptance criteria")
	writeField(b, "priority", "string", "optional", false, "one of P0, P1, P2, P3")
	writeField(b, "deps", "comma-separated ints", "optional", false, "existing task id dependencies")
	writeField(b, "ref", "string", "optional", false, "local alias for this new child, usable by later task add_child blocks in the same reply")
	writeField(b, "dep_refs", "comma-separated strings", "optional", false, "depend on earlier same-reply add_child refs")
	writeField(b, "scope_path", "string", "optional", true, "extra workspace path scope")
	writeField(b, "scope_perms", "string", "optional", false, "one of ro, rw, exec")
	writeField(b, "scope_network", "string", "optional", false, "allow or deny")
	writeField(b, "note", "string", "optional", true, "initial child note")
	writeField(b, "splittable", "bool", "optional", false, "whether the new task may emit task actions")
	writeRule(b, "If later add_child blocks in the same reply should depend on earlier ones, use ref + dep_refs instead of guessing future task ids.")
	writeExample(b, "task", []string{
		"method: add_child",
		"ref: config_loader",
		"summary: implement config loading",
		"acceptance: config file can be loaded and existing tests pass",
		"deps: 123",
		"splittable: false",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "patch", "Patch an existing task.")
	writeField(b, "method", "string", "required", false, "must be patch")
	writeField(b, "task_id", "int", "required", false, "target task id")
	writeField(b, "summary", "string", "optional", false, "replacement summary")
	writeField(b, "acceptance", "string", "optional", false, "replacement acceptance criteria")
	writeField(b, "priority", "string", "optional", false, "one of P0, P1, P2, P3")
	writeField(b, "deps", "comma-separated ints", "optional", false, "replacement dependency list")
	writeField(b, "scope_path", "string", "optional", true, "extra workspace path scope")
	writeField(b, "scope_perms", "string", "optional", false, "one of ro, rw, exec")
	writeField(b, "scope_network", "string", "optional", false, "allow or deny")
	writeField(b, "note", "string", "optional", true, "note appended to the task")
	writeField(b, "splittable", "bool", "optional", false, "whether the target task may emit task actions")
	writeExample(b, "task", []string{
		"method: patch",
		"task_id: 123",
		"note: need supervisor decision on compatibility path",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "delete", "Delete an existing task.")
	writeField(b, "method", "string", "required", false, "must be delete")
	writeField(b, "task_id", "int", "required", false, "target task id")
	writeRule(b, "The runtime rejects deleting a running task, a task with children, or a task still depended on by others.")
	writeExample(b, "task", []string{
		"method: delete",
		"task_id: 123",
	})
}

func writeDurableAction(b *strings.Builder) {
	b.WriteString("### durable\n")
	b.WriteString("Purpose: maintain long-lived semantic state such as objective, assumptions, decisions, and open threads.\n")
	b.WriteString("Tracked: no\n\n")
	writeMethodHeader(b, "set_objective", "Replace the current durable objective.")
	writeField(b, "method", "string", "required", false, "must be set_objective")
	writeField(b, "objective", "string", "required", false, "replacement durable objective")
	writeExample(b, "durable", []string{
		"method: set_objective",
		"objective: add nonce-based challenge to the login protocol",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "add_assumption", "Add a long-lived assumption.")
	writeField(b, "method", "string", "required", false, "must be add_assumption")
	writeField(b, "text", "string or literal block", "required", false, "assumption text")
	writeRule(b, "Do not invent an assumption id. The runtime assigns it.")
	writeExample(b, "durable", []string{
		"method: add_assumption",
		"text: runtime emits status_updated before agent_spoke",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "validate_assumption", "Mark an existing assumption as validated.")
	writeField(b, "method", "string", "required", false, "must be validate_assumption")
	writeField(b, "assumption_id", "string", "required", false, "system-issued assumption id from Current Durable State")
	writeExample(b, "durable", []string{
		"method: validate_assumption",
		"assumption_id: ASM-12",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "invalidate_assumption", "Mark an existing assumption as invalid.")
	writeField(b, "method", "string", "required", false, "must be invalidate_assumption")
	writeField(b, "assumption_id", "string", "required", false, "system-issued assumption id from Current Durable State")
	writeField(b, "reason", "string or literal block", "required", false, "why the assumption is invalid")
	writeExample(b, "durable", []string{
		"method: invalidate_assumption",
		"assumption_id: ASM-12",
		"reason: projection applies agent speech before status update in this path",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "accept_decision", "Record a durable accepted decision.")
	writeField(b, "method", "string", "required", false, "must be accept_decision")
	writeField(b, "text", "string or literal block", "required", false, "decision text")
	writeField(b, "basis", "string or literal block", "required", false, "why this decision was accepted")
	writeRule(b, "Do not invent a decision id. The runtime assigns it.")
	writeExample(b, "durable", []string{
		"method: accept_decision",
		"text: keep pending SAY logic in projection",
		"basis: avoids changing runtime delivery semantics",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "reject_decision", "Record a durable rejected decision.")
	writeField(b, "method", "string", "required", false, "must be reject_decision")
	writeField(b, "text", "string or literal block", "required", false, "rejected decision text")
	writeField(b, "reason", "string or literal block", "required", false, "why this decision was rejected")
	writeRule(b, "Do not invent a decision id. The runtime assigns it.")
	writeExample(b, "durable", []string{
		"method: reject_decision",
		"text: move SAY timing into runtime",
		"reason: would couple UI timing to runtime semantics",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "retract_decision", "Retract an existing accepted or rejected decision.")
	writeField(b, "method", "string", "required", false, "must be retract_decision")
	writeField(b, "decision_id", "string", "required", false, "system-issued decision id from Current Durable State")
	writeField(b, "reason", "string or literal block", "required", false, "why the earlier decision is no longer current")
	writeExample(b, "durable", []string{
		"method: retract_decision",
		"decision_id: DEC-7",
		"reason: user changed requirement",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "add_thread", "Add a long-lived open thread.")
	writeField(b, "method", "string", "required", false, "must be add_thread")
	writeField(b, "text", "string or literal block", "required", false, "open thread text")
	writeRule(b, "Do not invent a thread id. The runtime assigns it.")
	writeExample(b, "durable", []string{
		"method: add_thread",
		"text: extend LoginRequest with nonce",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "resolve_thread", "Resolve an existing open thread.")
	writeField(b, "method", "string", "required", false, "must be resolve_thread")
	writeField(b, "thread_id", "string", "required", false, "system-issued thread id from Current Durable State")
	writeField(b, "resolution", "string or literal block", "required", false, "how the thread was resolved")
	writeExample(b, "durable", []string{
		"method: resolve_thread",
		"thread_id: THR-3",
		"resolution: request format updated to include nonce",
	})

	b.WriteString("\n")
	writeMethodHeader(b, "drop_thread", "Drop an existing open thread without resolving it.")
	writeField(b, "method", "string", "required", false, "must be drop_thread")
	writeField(b, "thread_id", "string", "required", false, "system-issued thread id from Current Durable State")
	writeField(b, "reason", "string or literal block", "required", false, "why the thread is no longer relevant")
	writeExample(b, "durable", []string{
		"method: drop_thread",
		"thread_id: THR-3",
		"reason: user dropped this requirement",
	})
}

func writeSayAction(b *strings.Builder) {
	b.WriteString("### say\n")
	b.WriteString("Purpose: send a non-blocking message to a child task's agent.\n")
	b.WriteString("Tracked: no\n\n")
	writeMethodHeader(b, "send", "Send guidance or information to a child.")
	writeField(b, "target_task_id", "int", "optional", false, "explicit child task id; omit only when the focused task has exactly one child")
	writeField(b, "message", "string", "required", false, "message text delivered to the child agent")
	writeRule(b, "When a child is idle or requests your decision, prefer say to get it back to work.")
	writeExample(b, "say", []string{
		"target_task_id: 123",
		"message: continue with the compatibility path",
	})
}

func writeStopAction(b *strings.Builder) {
	b.WriteString("### stop\n")
	b.WriteString("Purpose: gracefully stop or pause an agent at a safe point.\n")
	b.WriteString("Tracked: no\n\n")
	writeMethodHeader(b, "stop", "Stop the focused task or an explicit target task.")
	writeField(b, "target_task_id", "int", "optional", false, "explicit target task id; defaults to the focused task")
	writeField(b, "reason", "string", "optional", false, "operator-readable reason for the stop")
	writeExample(b, "stop", []string{
		"target_task_id: 123",
		"reason: supervisor requested a pause",
	})
}

func writeKillAction(b *strings.Builder) {
	b.WriteString("### kill\n")
	b.WriteString("Purpose: emergency terminate an agent.\n")
	b.WriteString("Tracked: no\n\n")
	writeMethodHeader(b, "kill", "Kill the focused task or an explicit target task immediately.")
	writeField(b, "target_task_id", "int", "optional", false, "explicit target task id; defaults to the focused task")
	writeField(b, "reason", "string", "optional", false, "operator-readable reason for the kill")
	writeExample(b, "kill", []string{
		"target_task_id: 123",
		"reason: terminate the stuck child immediately",
	})
}

func writeGenericAction(b *strings.Builder, kind action.ActionKind, name string) {
	b.WriteString("### ")
	b.WriteString(string(kind))
	b.WriteString("\n")
	b.WriteString("Purpose: ")
	b.WriteString(name)
	b.WriteString("\n")
	b.WriteString("Tracked: unknown\n\n")
	writeMethodHeader(b, "use", "Use the fields supported by this action kind.")
	writeExample(b, string(kind), []string{"field: value"})
}

func writeMethodHeader(b *strings.Builder, method, useWhen string) {
	b.WriteString("Method: ")
	b.WriteString(method)
	b.WriteString("\n")
	b.WriteString("Use when: ")
	b.WriteString(useWhen)
	b.WriteString("\n")
	b.WriteString("Fields:\n")
}

func writeField(b *strings.Builder, name, typ, requirement string, repeatable bool, desc string) {
	b.WriteString("- ")
	b.WriteString(name)
	b.WriteString(" (")
	b.WriteString(typ)
	b.WriteString(", ")
	b.WriteString(requirement)
	if repeatable {
		b.WriteString(", repeatable")
	}
	b.WriteString("): ")
	b.WriteString(desc)
	b.WriteString("\n")
}

func writeRule(b *strings.Builder, rule string) {
	b.WriteString("Rule: ")
	b.WriteString(rule)
	b.WriteString("\n")
}

func writeExample(b *strings.Builder, kind string, lines []string) {
	writeExampleWithTitle(b, "Minimal valid example", kind, lines)
}

func writeExampleWithTitle(b *strings.Builder, title, kind string, lines []string) {
	b.WriteString(title)
	b.WriteString(":\n")
	b.WriteString("```")
	b.WriteString(kind)
	b.WriteString("\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("```\n")
}
