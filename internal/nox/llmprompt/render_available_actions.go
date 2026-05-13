package llmprompt

import (
	"strings"

	"github.com/nox/internal/nox/llmreply"
)

func RenderAvailableActions(permissionGroups *PermissionGroups, replyProtocol llmreply.Protocol) string {
	var b strings.Builder
	b.WriteString("\n## Script Rules\n")
	b.WriteString("- Methods that may fail return zero or more normal values followed by `err: str` as the last return value. `err == \"\"` means success; a non-empty `err` means that call failed.\n")
	b.WriteString("- If a failed call is severe and should stop the script, call `fail(err)` yourself. Otherwise, branch on `err` and continue deliberately.\n")
	b.WriteString("- For any `str | pattern` input, a plain `str` is treated as `matcher.contains(...)`.\n")
	b.WriteString("- Use `sorted(iterable, key=<callable>, reverse=False) -> list` instead of `list.sort()`: Starlark does not provide a `list.sort()` method. Omit `key` entirely when unused; do not pass `None`.\n")
	b.WriteString("- Respect quotas where they exist inside one script. Use `quota.*` to inspect capped methods or shared quota groups while scripting.\n")
	b.WriteString("- After you confirm the edits have landed completely, if the project includes tests, use `term.*` to first run focused tests; if they pass, run full tests; if all pass, run the formatter if available before handing off.\n")
	b.WriteString("- The script evaluation has a hard limit of `10_000_000` abstract Starlark steps.\n")
	b.WriteString("- Within the step budget and method quotas, prefer executing as much independent useful work as you can in one script.\n")

	b.WriteString("\n## Libraries \n")
	b.WriteString("- Built in by default: `math` for numeric helpers such as `math.ceil`, `math.floor`, `math.sqrt`, `math.pi`; `json` for `json.encode`, `json.decode`, `json.indent`. Use them directly as `math.*` and `json.*`; no `load(...)` is needed.\n")
	b.WriteString("- Other libraries and direct external access are disabled.\n")

	b.WriteString("\n## Nox Built-in Libraries\n")

	if allowPermission(permissionGroups, PermissionGroupLog) {
		b.WriteString("\n### log\n")
		b.WriteString("Use `log` to attach truncation hints to script output and to inject already imported non-text artifacts into `# Script Output`. Output compression keeps full logs first, then compacts newer logs by omitting their middle according to these hints, and only drops whole newer logs if that still is not enough.\n")
		b.WriteString("`print(...)` is redirected to `log.print(...)` with the same defaults as `log.medium(...)`.\n")
		b.WriteString("- `log.print(text: str, head: int = 160, tail: int = 160, delay_drop: bool = False)`: appends script output with explicit head/tail keep hints and an optional flag that delays whole-entry dropping until after non-delayed logs are dropped.\n")
		b.WriteString("- `log.short(text: str, head: int = 48, tail: int = 48)`: use for terse one-line progress or disposable noise.\n")
		b.WriteString("- `log.medium(text: str, head: int = 160, tail: int = 160)`: use for normal progress lines and short summaries.\n")
		b.WriteString("- `log.long(text: str, head: int = 640, tail: int = 640)`: use for file excerpts, diffs, or larger context blocks that should keep a wider head and tail.\n")
		b.WriteString("- `log.error(text: str, head: int = 320, tail: int = 320)`: use for errors; it still allows middle omission, but whole-entry dropping is delayed until non-error logs are gone.\n")
		b.WriteString("- `log.attach(name: str, detail: str = \"auto\") -> err: str`: appends an already imported image or PDF from the current session's named assets into this script step's non-text output so the next turn can consume it. For images, `detail` maps to the image detail hint.\n")
		b.WriteString("Quick pick: use `log.short(...)` for brief status, `log.medium(...)` for ordinary progress, `log.long(...)` for file content or multi-line context, and `log.error(...)` for failures or blockers.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupDurable) {
		b.WriteString("\n### durable\n")
		b.WriteString("Use `durable` for long-lived memory that must survive later prompt compression and stay visible as explicit state.\n")
		b.WriteString("Record accepted decisions, important assumptions, and unresolved threads here instead of burying them in transient reply text.\n")
		b.WriteString("- `durable.spoken_language(spoken_language: str) -> err: str`: persists the language you should use in ")
		b.WriteString(presentationChannelNoun(replyProtocol))
		b.WriteString(". Default to the user's language unless the user explicitly requests another language.\n")
		b.WriteString("- `durable.set_objective(objective: str) -> err: str`: sets or replaces the current long-lived objective summary.\n")
		b.WriteString("- `durable.add_assumption(text: str) -> (assumption_id: str, err: str)`: records a new durable assumption for later validation or invalidation.\n")
		b.WriteString("- `durable.validate_assumption(assumption_id: str) -> err: str`: marks an existing assumption as validated.\n")
		b.WriteString("- `durable.invalidate_assumption(assumption_id: str, reason: str) -> err: str`: marks an existing assumption as invalidated and records why.\n")
		b.WriteString("- `durable.accept_decision(text: str, basis: str) -> (decision_id: str, err: str)`: records a durable accepted decision together with its basis.\n")
		b.WriteString("- `durable.reject_decision(text: str, reason: str) -> (decision_id: str, err: str)`: records a durable rejected decision together with the rejection reason.\n")
		b.WriteString("- `durable.retract_decision(decision_id: str, reason: str) -> err: str`: retracts an earlier recorded decision by id.\n")
		b.WriteString("- `durable.add_thread(text: str) -> (thread_id: str, err: str)`: opens a new durable thread that should be resolved later.\n")
		b.WriteString("- `durable.resolve_thread(thread_id: str, resolution: str) -> err: str`: marks an open thread as resolved and records the resolution.\n")
		b.WriteString("- `durable.drop_thread(thread_id: str, reason: str) -> err: str`: closes an open thread without resolution and records why it was dropped.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupPlan) {
		b.WriteString("\n### plan\n")
		b.WriteString("Use `plan` as a live direction marker for substantial tasks. Simple tasks, roughly the first 25%, may skip it.\n")
		b.WriteString("Do not write a single-step plan. After finishing a subtask, update the plan. Do not stop at only producing a plan; keep executing real work.\n")
		b.WriteString("Before ending the task, every plan item must be marked `Done`, `Blocked`, or `Cancelled`.\n")
		b.WriteString("Avoid promising unexecuted refactors or tests inside plan steps; if they matter, add explicit `Next steps: ...` plan items instead of marking them as done.\n")
		b.WriteString("When you want to show or update the plan, use only `plan.*`; do not spend your optional ")
		b.WriteString(presentationChannelReference(replyProtocol))
		b.WriteString(" just restating the same plan.\n")
		b.WriteString("When you have to rework the plan, mark all items as `Cancelled` and then create again.\n")
		b.WriteString("- `plan.create(items: list[str]) -> err: str`: creates a new plan. It succeeds only when there is no current plan or every existing plan item is already `Done`, `Blocked`, or `Cancelled`. New items start as `Pending`.\n")
		b.WriteString("- `plan.update(step: int, status: str) -> err: str`: updates one existing plan item by its 1-based position. `status` must be `Pending`, `InProgress`, `Done`, `Blocked`, or `Cancelled`.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupMatcher) {
		b.WriteString("\n### matcher\n")
		b.WriteString("Use `matcher` to build explicit string matchers for `fs.find(..., filename=...)` and `fs.grep(..., content=..., filename=...)`, and direct string checks or replacements.\n")
		b.WriteString("- `matcher.exact(value: str) -> pattern`: builds an exact-match pattern.\n")
		b.WriteString("- `matcher.begin_with(value: str) -> pattern`: builds a prefix-match pattern.\n")
		b.WriteString("- `matcher.end_with(value: str) -> pattern`: builds a suffix-match pattern.\n")
		b.WriteString("- `matcher.contains(value: str) -> pattern`: builds a substring-match pattern.\n")
		b.WriteString("- `matcher.regex(value: str) -> pattern`: builds an RE2 regular-expression pattern.\n")
		b.WriteString("- `matcher.matches(pattern: str | pattern, text: str) -> bool`: tests whether the string matches.\n")
		b.WriteString("- `matcher.replace(pattern: str | pattern, text: str, repl: str, count: int = -1) -> str`: returns replaced text. For regex patterns, `repl` follows Go RE2 replacement rules.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupFS) {
		b.WriteString("\n### fs\n")
		b.WriteString("Use `fs` to inspect the workspace before deciding what to change.\n")
		b.WriteString("- `fs.find(path: str, recurse: bool = False, filename: str | pattern | list[str | pattern] | None = None, excludes: list[str | pattern] | None = None, limit: int = 200) -> (entries: list[dict], err: str)`: returns workspace-relative entries with `path`, `kind`, `size`, and `ext`.\n")
		b.WriteString("- `fs.stat(path: str) -> (info: dict, err: str)`: returns one workspace-relative entry dict with `path`, `kind`, `size`, and `ext`.\n")
		b.WriteString("- `fs.grep(path: str, content: str | pattern | list[str | pattern], filename: str | pattern | list[str | pattern] | None = None, recurse: bool = True, excludes: list[str | pattern] | None = None, max_matched_files: int = 100) -> (matches: dict[str, list[int]], err: str)`: returns workspace-relative file paths mapped to non-empty matched line-number lists.\n")
		b.WriteString("- `fs.read(path: str, ranges: list[(int, int)]) -> (chunks: list[dict], err: str)`: reads one file using one or more inclusive line ranges. Each chunk has `start_line`, `end_line`, and `lines`, where `lines` is a list of `(line_number, line_text)` tuples. Positive line numbers are 1-based from the start of the file; negative line numbers count back from the end (`-1` is the last line). `0` is invalid. Returns at most `2000` total lines across all requested ranges.\n")
		b.WriteString("- `fs.match_context(path: str, content: str | pattern | list[str | pattern], before: int = 3, after: int = 3, max_matches: int = 20) -> (matches: list[dict], err: str)`: searches one known file and returns one item per match. Each item has `match_line`, `start_line`, `end_line`, and `lines`, where `lines` is a list of `(line_number, line_text)` tuples for that match window. Use this when you already know the file and want direct per-match context without a separate `grep -> read` step.\n")
		b.WriteString("- `fs.exists(path: str) -> (exists: bool, err: str)`: reports whether the target path currently exists in the workspace.\n")
		b.WriteString("Quick pick:\n")
		b.WriteString("- Need file discovery by directory or filename shape: `fs.find(...)`.\n")
		b.WriteString("- Need content matches across files: `fs.grep(...)`, then `fs.read(...)` for nearby windows.\n")
		b.WriteString("- Need direct per-match context inside one known file: `fs.match_context(...)`.\n")
		b.WriteString("- Need exact slices from one known file: `fs.stat(...)` if needed, then `fs.read(...)`.\n")

		b.WriteString("\n### asset\n")
		b.WriteString("Use `asset` when you want to make a workspace PDF or image directly viewable in the conversation, instead of only reading it as plain text or command output.\n")
		b.WriteString("Think of imported assets as session references: import the file once with a stable `name`, then use `log.attach(name=...)` whenever you want to directly look at that PDF or image.\n")
		b.WriteString("- `asset.import_image(path: str, name: str) -> (meta: dict, err: str)`: imports one workspace image into your session references under the chosen `name`, so you can later inspect it with `log.attach(...)`. Returns metadata including `name`, `kind`, `mime_type`, `original_name`, `size_bytes`, `width`, `height`, and `page_count`.\n")
		b.WriteString("- `asset.import_pdf(path: str, name: str) -> (meta: dict, err: str)`: imports one workspace PDF into your session references under the chosen `name`, so you can later inspect it with `log.attach(...)`. Returns the same metadata shape. `page_count` is populated when available.\n")
		b.WriteString("- `asset.list() -> list[dict]`: shows which session references you can currently refer to by `name`.\n")
		b.WriteString("- `asset.remove(name: str) -> err: str`: removes one session reference name when you no longer need it.\n")
		b.WriteString("Quick pick:\n")
		b.WriteString("- Need to directly look at a PDF: `asset.import_pdf(...)` -> `log.attach(...)`.\n")
		b.WriteString("- Need to directly inspect an image: `asset.import_image(...)` -> `log.attach(...)`.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupWeb) {
		b.WriteString("\n### web\n")
		b.WriteString("Use `web` when you need network search or to fetch a specific page for current external context.\n")
		b.WriteString("Prefer `web.search(...)` to discover candidate pages first, then `web.fetch(...)` only for the URLs worth reading.\n")
		b.WriteString("- `web.search(query: str, limit: int = 5, timeout: str = \"20s\") -> (results: list[dict], err: str)`: searches the web and returns ordered result dicts with `title`, `url`, `snippet`, and `rank`.\n")
		b.WriteString("- `web.fetch(url: str, timeout: str = \"20s\", max_chars: int = 12000) -> (page: dict, err: str)`: fetches one page and returns a dict with `url`, `final_url`, `title`, `status_code`, `content_type`, and extracted plain-text `content`.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupCode) {
		b.WriteString("\n### code\n")
		b.WriteString("Use `code` when the change is local and straightforward enough that you can perform it directly instead of creating a subtask.\n")
		b.WriteString("Before `code.apply_patch`, ensure the exact context exists in the current file; do not rely on stale memory—only trusted, freshly read content may be used.\n")
		b.WriteString("If a patch fails, you MUST re-read all relevant file content from the first failed match position through the end of the patch (or the entire file if failure occurs at the start), and only retry after full verification.\n")
		b.WriteString("Text reads are normalized to UTF-8 in the script. Text writes preserve the file's current encoding unless you explicitly change it with `code.transcode(...)`.\n")
		b.WriteString("- `code.apply_patch(content: str) -> (results: list[(path: str, path_exists: bool, err: str)], err: str)`: applies a full `*** Begin Patch` document and executes file blocks independently, so one file miss does not discard other file blocks. " +
			"Use raw triple-quoted strings: `r\"\"\"...\"\"\"`. Do NOT use plain `\"\"\"...\"\"\"`. If you need to include triple quotes inside, construct them via string concatenation. If the patch needs literal tabs, keep the main patch in a raw string and splice leading tabs in with `\"\\t\"` string concatenation instead of replacing them with spaces. " +
			"Each tuple reports the block's source `path`, whether that path existed before that block ran, and that block's own `err`. The final `err` is still used for whole-document failures and aggregated partial-failure signaling. Before each patch, make sure the file content you read is still current. You may split one edit across multiple `code.apply_patch(...)` calls. Do not immediately `fail(err)` on the returned final error. First inspect `results`, re-read the failed patch paths, and use `log.long(...)` to record the relevant current file content before deciding whether to `fail(err)`.\n")
		b.WriteString("- `code.move(from_path: str, to_path: str) -> err: str`: moves or renames a file.\n")
		b.WriteString("- `code.transcode(path: str, encoding: str) -> (changed: bool, err: str)`: rewrites the file using one of the supported encodings without changing its decoded text content. Available encodings: `utf-8`, `utf-8-bom`, `utf-16le`, `utf-16le-bom`, `utf-16be`, `utf-16be-bom`, `gbk`.\n")
		b.WriteString("Quick pick:\n")
		b.WriteString("- Common patch workflow: read the full area you plan to edit -> `code.apply_patch(...)` -> if `err == \"\"`, continue or run tests; if `err != \"\"`, inspect per-file patch errors and immediately use `fs.match_context(...)` or `fs.read(...)` on the failed file paths before retrying.\n")
		b.WriteString("- If patching the same file fails twice consecutively, stop retrying and re-read the relevant content range using `fs.read(...)` until sufficient context is gathered.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupSession) {
		b.WriteString("\n### session\n")
		b.WriteString("Use `session` to create or reshape real subproblems that should live in the session tree and can later run as their own child agents.\n")
		b.WriteString("Do not create a child session for small, linear work you can just finish in the current script.\n")
		b.WriteString("`priority` accepts `P0`, `P1`, `P2`, `P3`: lower number = higher urgency; `P2` is the default normal priority.\n")
		b.WriteString("`deps` is a list of session ids that must finish before the session can run.\n")
		b.WriteString("`scope` is a dict with `paths: list[str]`, `perms: \"ro\"|\"rw\"|\"exec\"`, and `network: \"deny\"|\"allow\"`.\n")
		b.WriteString("`splittable=True` means the session may be further decomposed into child sessions later; use `False` for leaf execution work.\n")
		b.WriteString("- `session.add_child(summary: str, acceptance: str = \"\", priority: str = \"P2\", deps: list[int] | None = None, scope: dict | None = None, splittable: bool | None = None) -> (session_id: int, err: str)`: creates a new child session under the current focus session.\n")
		b.WriteString("- `session.delete(session_id: int) -> err: str`: requests deletion of the specified session when runtime rules allow it.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupTerm) {
		b.WriteString("\n### term\n")
		b.WriteString("Use `term` when you need shell/process execution, program output, or an interactive terminal session.\n")
		b.WriteString("Prefer `term.exec(...)` for one-shot non-interactive commands. Use `term.run(...)` only when you truly need a persistent interactive session.\n")
		b.WriteString("Always choose and pass the terminal type explicitly.\n")
		b.WriteString("Use `term.run(...)` to start a new session, then `term.wait(...)`, `term.write(...)`, `term.tail(...)`, `term.status(...)`, or `term.cancel(...)` against its returned `pid`.\n")
		b.WriteString("- `term.exec(terminal_type: str, cmd: str, args: list[str], cwd: str = \".\", env_allowlist: list[str] = [], timeout: str = \"30s\") -> (exit_code: int, stdout: str, stderr: str, timed_out: bool, err: str)`: runs one non-interactive command once with the chosen terminal type and returns structured process output.\n")
		b.WriteString("- `term.run(terminal_type: str, content: str) -> (pid: int, err: str)`: starts a new terminal session with the chosen shell and writes `terminal_type` plus `pid` into the script output.\n")
		b.WriteString("- `term.wait(pid: int, duration: str) -> (text: str, running: bool, err: str)`: waits up to the given duration for fresh terminal state, then returns the latest rendered output and running flag.\n")
		b.WriteString("- `term.write(pid: int, content: str) -> err: str`: sends more input to an existing terminal session.\n")
		b.WriteString("- `term.tail(pid: int) -> (text: str, running: bool, err: str)`: returns the latest rendered terminal output and whether the session is still running.\n")
		b.WriteString("- `term.status(pid: int) -> (running: bool, summary: str, err: str)`: returns the latest running flag and summary for an existing terminal session.\n")
		b.WriteString("- `term.cancel(pid: int) -> err: str`: requests cancellation of an existing terminal session.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupControl) {
		b.WriteString("\n### control\n")
		b.WriteString("Not implemented yet.\n")
	}

	if allowPermission(permissionGroups, PermissionGroupQuota) {
		b.WriteString("\n### quota\n")
		b.WriteString("Use `quota` after choosing commands when you need to inspect shared budget groups.\n")
		b.WriteString("`quota.*` calls do not consume any quota.\n")
		b.WriteString("- `quota.limit(name: str) -> int | None`: accepts either a method name such as `term.exec` or a group name such as `dangerous`, and returns that shared cap in the current script.\n")
		b.WriteString("- `quota.used(name: str) -> int`: accepts either a method name or a group name, and returns the shared consumed count.\n")
		b.WriteString("- `quota.remaining(name: str) -> int | None`: accepts either a method name or a group name, and returns the shared remaining budget.\n")
		b.WriteString("- `quota.methods() -> list[str]`: returns supported method names such as `web.search`, `code.apply_patch`, `term.exec`, and `control.say`.\n")
		b.WriteString("- `quota.groups() -> list[str]`: returns shared quota groups such as `edit`, `session_graph`, `durable_memory`, `dangerous`, and `control`.\n")
		b.WriteString("Quota groups:\n")
		b.WriteString("- When any command in a quota group pushes that shared usage past the group's limit, that command fails immediately with a quota error.\n")
		b.WriteString("- `edit`: limit `8`; shared by all `code.*` methods\n")
		b.WriteString("- `session_graph`: limit `6`; shared by all `session.*` methods\n")
		b.WriteString("- `durable_memory`: limit `8`; shared by all `durable.*` methods\n")
		b.WriteString("- `dangerous`: limit `4`; shared by `web.search`, `web.fetch`, `term.exec`, `term.run`, and `term.write`\n")
		b.WriteString("- `control`: limit `4`; shared by all `control.*` methods\n")
		b.WriteString("- Unlimited: `fs.find`, `fs.stat`, `fs.grep`, `fs.read`, `fs.match_context`, `fs.exists`, `log.*`, `plan.*`, `matcher.*`, `quota.*`, plus `term.wait`, `term.tail`, `term.status`, and `term.cancel`\n")
	}

	b.WriteString("\n## Example\n")
	b.WriteString("queries = [\"TODO\", \"FIXME\", \"HACK\"]\n")
	b.WriteString("for needle in queries:\n")
	b.WriteString("    matches, err = fs.grep(path=\"src\", content=needle, filename=matcher.end_with(\".go\"), max_matched_files=20)\n")
	b.WriteString("    if err:\n")
	b.WriteString("        log.error(\"fs.grep failed for \" + needle + \": \" + err)\n")
	b.WriteString("        continue\n")
	b.WriteString("\n")
	b.WriteString("    if len(matches) == 0:\n")
	b.WriteString("        log.short(\"no matches for \" + needle)\n")
	b.WriteString("        continue\n")
	b.WriteString("\n")
	b.WriteString("    paths = sorted(matches.keys())\n")
	b.WriteString("    log.medium(\"matches for \" + needle + \": \" + str(len(paths)) + \" file(s)\")\n")
	b.WriteString("    for path in paths:\n")
	b.WriteString("        log.short(path)\n")
	b.WriteString("\n")
	b.WriteString("    for path in paths:\n")
	b.WriteString("        lines = matches[path]\n")
	b.WriteString("        ranges = []\n")
	b.WriteString("        for line in lines:\n")
	b.WriteString("            start_line = line - 4\n")
	b.WriteString("            if start_line < 1:\n")
	b.WriteString("                start_line = 1\n")
	b.WriteString("            ranges.append((start_line, line + 5))\n")
	b.WriteString("\n")
	b.WriteString("        chunks, err = fs.read(path=path, ranges=ranges)\n")
	b.WriteString("        if err:\n")
	b.WriteString("            log.error(\"fs.read failed for \" + path + \" (query: \" + needle + \"): \" + err)\n")
	b.WriteString("            continue\n")
	b.WriteString("\n")
	b.WriteString("        for chunk in chunks:\n")
	b.WriteString("            parts = []\n")
	b.WriteString("            for line_no, text in chunk[\"lines\"]:\n")
	b.WriteString("                parts.append(str(line_no) + \":\" + text)\n")
	b.WriteString("            block = \"query \" + needle + \" | \" + path + \" | range \" + str(chunk[\"start_line\"]) + \"-\" + str(chunk[\"end_line\"]) + \"\\n\" + \"\\n\".join(parts)\n")
	b.WriteString("            log.long(block)\n")
	return strings.TrimRight(b.String(), "\n")
}

func presentationChannelNoun(replyProtocol llmreply.Protocol) string {
	switch replyProtocol {
	case llmreply.ProtocolResponsesJSON:
		return "`speak` replies"
	case llmreply.ProtocolXMLReply:
		return "`<speak>...</speak>` replies"
	default:
		return "the protocol-defined presentation channel"
	}
}

func presentationChannelReference(replyProtocol llmreply.Protocol) string {
	switch replyProtocol {
	case llmreply.ProtocolResponsesJSON:
		return "`speak` field"
	case llmreply.ProtocolXMLReply:
		return "`<speak>...</speak>` block"
	default:
		return "presentation channel"
	}
}
