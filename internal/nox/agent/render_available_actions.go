package agent

import (
	"fmt"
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
	for i, id := range ids {
		if i > 0 {
			b.WriteString("\n")
		}
		switch id.Kind {
		case action.KindFilesystem:
			b.WriteString("- filesystem: tracked filesystem action for list/read_range/search. It's read-only. It never mutates files.\n")
			b.WriteString("  method(string, required): one of list, read_range, search.\n")
			b.WriteString("  path(string or repeated field, required): workspace-relative path within the project root. list/search may repeat it to union multiple files or directories; read_range requires exactly one path.\n")
			b.WriteString("  start_line(int, read_range only): 1-based first line to read.\n")
			b.WriteString("  line_count(int, read_range only): number of lines to read from start_line. A single read_range is always clamped to at most 500 lines to avoid blowing up context.\n")
			b.WriteString("  filename_regex(string, list only, optional): regexp matched against entry file names. Omit it to list everything.\n")
			b.WriteString("  recurse(bool, list/search optional): recurse into subdirectories when true. For search on a directory, omission defaults to true.\n")
			b.WriteString("  exclude(string or literal block, list/search only, repeatable): workspace-relative path prefix to skip, such as `build`, `runs`, or `./build`.\n")
			b.WriteString("  content(string or literal block, search only, repeatable): one plain-text content needle per field. Repeated fields are OR conditions, not AND.\n")
			b.WriteString("  content_regex(string or literal block, search only, repeatable): one regexp pattern per field. Repeated fields are OR conditions.\n")
			b.WriteString("  search requires at least one content or content_regex field.\n")
			b.WriteString("  search matches file content only. Each rendered result line is `relative/path:line| content`.\n")
			b.WriteString("  search skips hidden entries, common noisy directories like .git/node_modules, and likely binary files by default.\n")
			b.WriteString("  If a filesystem action outlives its inline grace window, it may later appear as a snapshot in Current Active State.\n")
			b.WriteString("  Snapshots always mean the tracked action is still in progress; they are not completed results.\n")
			b.WriteString("  example list:\n")
			b.WriteString("```filesystem\n")
			b.WriteString("method: list\n")
			b.WriteString("path: .\n")
			b.WriteString("path: internal/nox\n")
			b.WriteString("recurse: true\n")
			b.WriteString("exclude: build\n")
			b.WriteString("filename_regex: .*\\\\.go$\n")
			b.WriteString("```\n")
			b.WriteString("  example read_range:\n")
			b.WriteString("```filesystem\n")
			b.WriteString("method: read_range\n")
			b.WriteString("path: go.mod\n")
			b.WriteString("start_line: 1\n")
			b.WriteString("line_count: 21\n")
			b.WriteString("```\n")
			b.WriteString("  example search:\n")
			b.WriteString("```filesystem\n")
			b.WriteString("method: search\n")
			b.WriteString("path: .\n")
			b.WriteString("path: runs/latest.log\n")
			b.WriteString("recurse: true\n")
			b.WriteString("exclude: runs\n")
			b.WriteString("content: needle\n")
			b.WriteString("content: fallback needle\n")
			b.WriteString("content_regex: Action[A-Za-z_ ]+\n")
			b.WriteString("```\n")
		case action.KindTerminal:
			b.WriteString("- terminal: tracked terminal action that executes content in either a new terminal or an existing pid\n")
			b.WriteString("  content(string or literal block, required): command text to execute.\n")
			b.WriteString("  pid(int, optional): send content to an existing terminal. Mutually exclusive with terminal_type.\n")
			b.WriteString("  terminal_type(string, optional): create a new terminal of this type and run content. Mutually exclusive with pid.\n")
			b.WriteString("  Exactly one of terminal_type or pid is required.\n")
			b.WriteString("  Use terminal when other tools cannot hit the information you need, for example when inspecting third-party libraries, external command help, or other environment data outside the workspace.\n")
			b.WriteString("  If a terminal action outlives its inline grace window, it may later appear as a snapshot in Current Active State.\n")
			b.WriteString("  Snapshots always mean the tracked action is still in progress; they are not completed results.\n")
			b.WriteString("  When using an existing terminal pid, prefer setting <next_wake> to at least 2s so command output has time to arrive unless you have a specific reason to wake sooner.\n")
			b.WriteString("  When creating a new terminal with terminal_type, prefer setting <next_wake> to at least 4s because startup and first output usually take longer.\n")
			b.WriteString("  example new terminal:\n")
			b.WriteString("```terminal\n")
			b.WriteString("terminal_type: ")
			b.WriteString(defaultPromptTerminalShell())
			b.WriteString("\n")
			b.WriteString("content: |\n")
			b.WriteString("|go doc github.com/rivo/tview.Application.SetInputCapture\n")
			b.WriteString("```\n")
			b.WriteString("  example existing terminal:\n")
			b.WriteString("```terminal\n")
			b.WriteString("pid: 1234\n")
			b.WriteString("content: |\n")
			b.WriteString("|go test ./...\n")
			b.WriteString("```\n")
		case action.KindApplyPatch:
			b.WriteString("- apply_patch: apply a workspace patch using the custom patch format; use this for file mutations instead of filesystem\n")
			b.WriteString("  content(literal block, required): patch body in the custom *** Begin Patch / *** End Patch format.\n")
			b.WriteString("  Paths inside the patch must stay within the project root and current task scope.\n")
			b.WriteString("  Always write patch text in UTF-8. If the target file uses another text encoding, the runtime will decode and convert it automatically.\n")
			b.WriteString("  example:\n")
			b.WriteString("```apply_patch\n")
			b.WriteString("content: |\n")
			b.WriteString("|*** Begin Patch\n")
			b.WriteString("|*** Update File: internal/nox/agent/prompt.go\n")
			b.WriteString("|@@\n")
			b.WriteString("|-old line\n")
			b.WriteString("|+new line\n")
			b.WriteString("|*** End Patch\n")
			b.WriteString("```\n")
		case action.KindTask:
			b.WriteString("- task: unified task-graph action for add_child, patch, and delete\n")
			b.WriteString("  method(string, required): one of add_child, patch, delete.\n")
			b.WriteString("  task_id(int, patch/delete only): target task id. Omit for add_child because the focused task is the parent.\n")
			b.WriteString("  summary(string, add_child required, patch optional): child intent for add_child, replacement summary for patch.\n")
			b.WriteString("  acceptance(string, optional): child acceptance for add_child, replacement acceptance for patch.\n")
			b.WriteString("  priority(string, optional): one of P0, P1, P2, P3.\n")
			b.WriteString("  deps(comma-separated ints, optional): existing task id dependencies. Used by add_child and patch.\n")
			b.WriteString("  ref(string, add_child only): local alias for this new child, usable by later task method=add_child blocks in the same reply.\n")
			b.WriteString("  dep_refs(comma-separated strings, add_child only): depend on earlier same-reply add_child refs.\n")
			b.WriteString("  scope_path(string, repeatable): extra workspace path scopes.\n")
			b.WriteString("  scope_perms(string, optional): one of ro, rw, exec.\n")
			b.WriteString("  scope_network(string, optional): allow or deny.\n")
			b.WriteString("  note(string, repeatable): child initial notes for add_child, appended notes for patch.\n")
			b.WriteString("  splittable(bool, optional): whether the target/new task may emit task actions.\n")
			b.WriteString("  method=delete deletes a non-working task only. The runtime rejects deleting a running task, a task with children, or a task still depended on by others.\n")
			b.WriteString("  If later add_child blocks in the same reply should depend on earlier ones, use ref + dep_refs instead of guessing future task ids.\n")
			b.WriteString("  example add_child:\n")
			b.WriteString("```task\n")
			b.WriteString("method: add_child\n")
			b.WriteString("ref: config_loader\n")
			b.WriteString("summary: implement config loading\n")
			b.WriteString("acceptance: config file can be loaded and existing tests pass\n")
			b.WriteString("deps: 123\n")
			b.WriteString("splittable: false\n")
			b.WriteString("```\n")
			b.WriteString("  example patch:\n")
			b.WriteString("```task\n")
			b.WriteString("method: patch\n")
			b.WriteString("task_id: 123\n")
			b.WriteString("note: need supervisor decision on compatibility path\n")
			b.WriteString("```\n")
			b.WriteString("  example delete:\n")
			b.WriteString("```task\n")
			b.WriteString("method: delete\n")
			b.WriteString("task_id: 123\n")
			b.WriteString("```\n")
		case action.KindSay:
			b.WriteString("- say: send a non-blocking message to a child task's agent\n")
			b.WriteString("  target_task_id(int, optional): explicit child task id. Omit only when the focused task has exactly one child.\n")
			b.WriteString("  message(string, required): message text delivered to the child agent.\n")
			b.WriteString("  When a child is idle or requests your decision, prefer this to reply and get it back to work.\n")
			b.WriteString("  example:\n")
			b.WriteString("```say\n")
			b.WriteString("target_task_id: 123\n")
			b.WriteString("message: continue with the compatibility path\n")
			b.WriteString("```\n")
		case action.KindStop:
			b.WriteString("- stop: gracefully stop/pause this agent at a safe point\n")
			b.WriteString("  target_task_id(int, optional): explicit target task id; defaults to the focused task.\n")
			b.WriteString("  reason(string, optional): operator-readable reason for the stop.\n")
			b.WriteString("  example:\n")
			b.WriteString("```stop\n")
			b.WriteString("target_task_id: 123\n")
			b.WriteString("reason: supervisor requested a pause\n")
			b.WriteString("```\n")
		case action.KindKill:
			b.WriteString("- kill: emergency terminate this agent\n")
			b.WriteString("  target_task_id(int, optional): explicit target task id; defaults to the focused task.\n")
			b.WriteString("  reason(string, optional): operator-readable reason for the kill.\n")
			b.WriteString("  example:\n")
			b.WriteString("```kill\n")
			b.WriteString("target_task_id: 123\n")
			b.WriteString("reason: terminate the stuck child immediately\n")
			b.WriteString("```\n")
		default:
			b.WriteString(fmt.Sprintf("- %s/%s\n", id.Kind, id.Name))
			b.WriteString("  example:\n")
			b.WriteString(fmt.Sprintf("```%s\n", id.Kind))
			b.WriteString("field: value\n")
			b.WriteString("```\n")
		}
	}
	return strings.TrimRight(b.String(), "\\n")
}
