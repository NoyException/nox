# Action Starlark V1

This document proposes replacing per-action fenced blocks with one agent-authored Starlark script block after `</cancel>`.

The goal is not just prettier syntax. The goal is to let the agent write small imperative programs that can:

- inspect current workspace state
- branch on observed facts
- perform direct command-style operations
- receive printed output and unfinished work snapshots back through developer logs on later turns

## Decision

Adopt a direct interpreter-driven model under `dispatch`.

The Starlark program is not lowered into a user-visible `[]action.Action` plan and it does not build explicit effect values inside the script.

Instead:

- the script calls host APIs directly
- observation APIs return normal Starlark values
- command APIs return `None`
- the execution layer creates and tracks internal effects behind those calls

The mental model should be:

```text
LLM reply
-> four required envelope sections ending at `</cancel>`
-> optional `<script_...>...</script_...>` Starlark script block after `</cancel>`
-> dispatch/starlark interpreter
-> immediate host API calls
-> execution layer creates internal effects as needed
-> result / snapshot / print logs are written back into next-turn developer context
```

## Why Not Explicit Effect Values

An explicit `Effect` object model inside the script adds a second layer the agent must keep in mind:

- construct effect
- remember to propose effect
- distinguish "value exists" from "effect scheduled"

That is unnecessary cognitive overhead.

The agent should be able to write:

```starlark
files = fs.glob("internal/**/*.go")

if len(files) > 0:
    text = fs.read_text(files[0])
    if "TODO" in text:
        code.replace(
            path=files[0],
            old="TODO",
            new="DONE",
        )
```

not:

```starlark
edit = code.replace(...)
effects.propose(edit)
```

The command surface should feel direct and imperative.

## Core Execution Model

Each agent turn still returns:

1. `<working_memory>...</working_memory>`
2. `<status>...</status>`
3. an optional top-level `<speech>...</speech>` block immediately after `</status>`
4. `<next_wake>...</next_wake>`
5. `<cancel>...</cancel>`
6. an optional `<script_...>...</script_...>` Starlark script block after `</cancel>`

If the block is non-empty, it is evaluated once per agent step.

During that evaluation, calls fall into two categories.

### 1. Observation calls

These are read-only and return normal Starlark values.

Examples:

- `fs.glob(...) -> list[str]`
- `fs.read_text(...) -> str`
- `fs.exists(...) -> bool`

### 2. Command calls

These request side effects but return `None`.

Examples:

- `code.replace(...)`
- `task.add_child(...)`
- `durable.add_thread(...)`
- `term.run(...)`
- `control.say(target_task_id=...)`

The script sees these as direct imperative commands.

The execution layer is responsible for turning them into tracked internal effects, dispatch steps, approvals, and event flow.

## Snapshot Semantics

Snapshot semantics should be defined in turn-oriented language, not action-object language.

A snapshot is:

- an unfinished effect from the previous accepted assistant turn
- still not complete at the time of the next LLM call

So snapshots are not script values and not first-class program objects.

They are runtime feedback records shown to the agent later.

This means:

- current turn script issues commands
- runtime executes or starts internal effects
- any effect that is still unfinished by the next LLM request is rendered as a snapshot in developer context

Examples of snapshot-worthy unfinished work:

- a still-running terminal session
- a long filesystem search if kept tracked
- a pending approval-gated mutation
- a child task operation not yet reflected as complete

## Feedback Model

The agent should reason about feedback in a simple way.

### 1. Observation calls return values now

These return values immediately inside the current script.

Examples:

- `fs.glob(...)`
- `fs.read_text(...)`
- `fs.exists(...)`

If the agent needs a value for branching in the current script, it should use these directly.

### 2. `print(...)` output comes back next turn

`print(...)` is for short agent-visible notes, not for dumping large file contents.

Example:

```starlark
files = fs.glob("internal/nox/**/*.go")
print("matched", len(files), "files")
```

This should be captured and rendered in the next-turn developer context as log lines, not as user-visible chat.

If the agent wants file content to stay visible across turns, it should use `fs.pin(...)`, not `print(fs.read_text(...))`.

### 3. Commands that return `None` report back later

Commands that return `None` do not produce inline values.

Instead, their visible outcomes come back on later turns through:

- Work Log entries for completed or failed commands
- snapshots in Current Active State for still-running work
- pinned file snapshots created by `fs.pin(...)`

Examples:

- completed result
- failed result
- timeout
- approval requested
- still-running snapshot

So the next LLM call can observe:

- what the script printed
- which commands completed
- which commands failed
- which commands are still in flight

## Programming Model

The script should feel like a small command language, not a declarative plan builder.

Example:

```starlark
files = fs.glob("internal/nox/**/*.go")
print("candidate files:", len(files))

if len(files) == 0:
    print("nothing to do")
else:
    text = fs.read_text(files[0])
    if "TODO" in text:
        code.replace(
            path=files[0],
            old="TODO",
            new="DONE",
        )
        print("queued TODO->DONE replacement for", files[0])
```

Important properties:

- reads return real values immediately
- commands read like imperative statements
- commands do not need explicit "commit" calls
- later turns show results through Work Log and snapshots

## Allowed Official Libraries

`load()` is not fully open. It should remain a small whitelist of official pure-compute or pure-data modules.

Allowed modules:

- `load("math", "math")`
- `load("json", "json")`
- `load("regex", "regex")`

Rule:

- `load(...)` statements must appear first at top level before other statements

Meaning:

- `math` provides pure numeric helpers and constants such as `ceil`, `floor`, `sqrt`, `pow`, `pi`
- `json` provides pure JSON conversion helpers such as `encode`, `decode`, and `indent`
- `regex` provides pure RE2-style helpers such as `search`, `find`, `findall`, and `replace`

Not allowed:

- arbitrary `load()` targets
- host access through custom modules
- network access

Also note:

- there is no separate enabled official strings module here
- normal string processing should use core Starlark string methods
- normal data-structure work should use core Starlark `list`, `dict`, `set`, `tuple`, `range`, `sorted`, `enumerate`, and `zip`

## API Families

The API should be organized by semantics.

### `fs`

Read-only workspace observation.

Use `fs` before mutating anything. It is for inspecting the current workspace snapshot and branching on observed facts.

Suggested initial surface:

- `fs.glob(pattern: str) -> list[str]`
- `fs.read_text(path: str) -> str`
- `fs.pin(path: str, start_line: int, line_count: int) -> None`
- `fs.exists(path: str) -> bool`

Rules:

- `fs.glob/read_text/exists` never mutate files
- `fs` is allowed during evaluation
- every call is scope-checked immediately
- `pattern` is workspace-relative glob syntax; use `**` for recursive matches
- use `fs.read_text(...)` when you need file content for branching now
- `fs.pin` adds line ranges into a long-lived pinned file snapshot shown in Current Active State
- use `fs.pin(...)` when you want file content to remain visible on later turns
- remove a pinned snapshot later through its shown `A{id}` in `<cancel>`
- newly pinned lines start with empty hashes
- later snapshot refreshes validate previously hashed lines against current file content and prune mismatches
- the rendered snapshot content is revalidated against the current file before each prompt so displayed lines stay latest and accurate

### `code`

Code mutation commands.

Use `code` when the edit is local and straightforward enough that you should just perform it now instead of creating a new task.

Suggested initial surface:

- `code.apply_patch(content: str) -> None`: applies a full `*** Begin Patch` document using the runtime patch engine.
- `code.transcode(path: str, encoding: str) -> None`: rewrites the file using a supported encoding without changing its decoded text content.
- `code.replace(path: str, old: str, new: str) -> None`: replaces the first matching occurrence of `old` in the target file.
- `code.replace_all(path: str, old: str, new: str) -> None`: replaces every matching occurrence of `old` in the target file.
- `code.insert_before(path: str, pattern: str | pattern, text: str) -> None`: inserts `text` immediately before the first matched span. A plain string means contains-match.
- `code.insert_after(path: str, pattern: str | pattern, text: str) -> None`: inserts `text` immediately after the first matched span. A plain string means contains-match.

These return `None`.

Internally they create mutation effects handled by the execution layer.
`fs.read_text(...)` decodes supported text files to UTF-8 for script use. `code.*` writes preserve the file's current encoding unless you explicitly call `code.transcode(...)`.
Available encodings for `code.transcode(...)`: `utf-8`, `utf-8-bom`, `utf-16le`, `utf-16le-bom`, `utf-16be`, `utf-16be-bom`, `gbk`.

### `task`

Task graph commands.

Use `task` for real subproblems that belong in the task tree and may later run as their own child agents.
Do not create a child task for small, linear work you can complete directly in the current script.

Suggested initial surface:

- `task.add_child(summary: str, acceptance: str = "", priority: str = "P2", deps: list[int] | None = None, scope: dict | None = None, splittable: bool | None = None) -> None`
- `task.patch(task_id: int, summary: str | None = None, acceptance: str | None = None, priority: str | None = None, deps: list[int] | None = None, scope: dict | None = None, note: str | None = None, splittable: bool | None = None) -> None`
- `task.delete(task_id: int) -> None`

Field notes:

`priority` accepts `P0`, `P1`, `P2`, `P3`; lower number means higher urgency and `P2` is the normal default.
`deps` is a list of task ids that must finish before this task becomes runnable.
`scope` is a dict with `paths: list[str]`, `perms: "ro"|"rw"|"exec"`, and `network: "deny"|"allow"`.
`splittable=True` means the task may later be decomposed into more child tasks; use `False` for leaf execution work.

These also return `None`.

If we later want same-script references, they should be runtime-assigned handles or plain returned ids only if the semantics are solid. Phase 1 does not need that.

### `durable`

Long-lived semantic-state commands.

Use `durable` for memory that must survive prompt compression. Put important assumptions, accepted decisions, and open threads here instead of burying them in `working_memory`.

Suggested initial surface:

- `durable.set_objective(objective: str) -> None`
- `durable.add_assumption(text: str) -> None`
- `durable.validate_assumption(assumption_id: str) -> None`
- `durable.invalidate_assumption(assumption_id: str, reason: str) -> None`
- `durable.accept_decision(text: str, basis: str) -> None`
- `durable.reject_decision(text: str, reason: str) -> None`
- `durable.retract_decision(decision_id: str, reason: str) -> None`
- `durable.add_thread(text: str) -> None`
- `durable.resolve_thread(thread_id: str, resolution: str) -> None`
- `durable.drop_thread(thread_id: str, reason: str) -> None`

These return `None`.

### `term`

Terminal execution commands.

Use `term` only when shell/process execution is actually required.

Suggested initial surface:

- `term.run(content: str, pid: int | None = None, terminal_type: str | None = None) -> None`

Field notes:

omit `pid` to start a new terminal.
set `pid` to reuse an existing terminal session.
`terminal_type` only matters when starting a new terminal and selects the shell/runtime.

This returns `None`.

Runtime may execute it inline, tracked, approval-gated, or detached depending on policy.

### `control`

HACP-style commands.

Use `control` for parent/child task control, not for normal workspace edits. All `control.*` commands target direct child tasks only, and `target_task_id` is always required.
`control.say(...)` is specifically for replying to a direct child task with guidance or missing information.

Suggested initial surface:

- `control.say(message: str, target_task_id: int) -> None`: sends a SAY control message to a direct child task; `target_task_id` is required.
- `control.stop(target_task_id: int, reason: str = "") -> None`
- `control.kill(target_task_id: int, reason: str = "") -> None`

These return `None`.

## Evaluation Semantics

The interpreter evaluates against one immutable read snapshot of the workspace for that turn.

That means:

- `fs.*` calls see a stable view during the script
- writes requested by `code.*` do not become visible to later `fs.*` reads in the same script
- newly requested mutations only become observable on later turns

This is the least confusing model.

Without it, a script could read a moving target while it is still executing commands.

## Dispatcher Integration

The interpreter should live under the dispatcher layer.

Recommended package direction:

```text
action/protocol
<- action/dispatch
<- action/dispatch/starlarkvm
```

Suggested shape:

- `dispatch.DefaultEngine` gains `ExecuteScript(...)`
- `starlarkvm` owns parsing, globals, evaluation, print capture, and command dispatch
- command builtins call into a narrow dispatcher-facing execution interface

Example:

```text
type ScriptExecutor interface {
    ReadFile(...)
    Glob(...)
    Transcode(...)
    Replace(...)
    AddChildTask(...)
    PatchTask(...)
    RunTerminal(...)
    AddDurableThread(...)
    Say(...)
}
```

This is intentionally command-oriented rather than value-lowering-oriented.

## Engine Changes

The current engine is action-centric:

```text
Dispatch(ctx, aid, tid, act action.Action, resume *action.ActionRequest) error
```

The new primary path should become script-centric:

```text
ExecuteScript(ctx, aid, tid, source string) error
```

Execution flow:

1. parse the Starlark source
2. create a scoped execution environment
3. capture `print(...)`
4. run observation and command calls
5. let runtime track any unfinished commands as internal effects
6. feed print logs and command outcomes into later developer logs

The old `Dispatch(action.Action)` path can remain temporarily as compatibility infrastructure, but it is no longer the main interface.

## Safety Model

Even without optimizing for replay yet, the interpreter still needs a strict host boundary.

### Allowed during evaluation

- scoped local filesystem reads
- pure string/list computation
- imperative command calls through provided libraries
- `print(...)`

### Not allowed during evaluation

- arbitrary file mutation APIs outside provided commands
- direct process spawning outside `term.*`
- raw network access
- arbitrary host reflection
- arbitrary `load()` targets outside the whitelist
- clock/random/environment access

### Guardrails

- script size limit
- evaluation step budget
- per-read file size limit
- per-glob match cap
- command count limit per turn

## Permission And Approval Semantics

The syntax change must not bypass runtime control.

Rules:

- read calls are scope-checked when invoked
- command calls are permission-checked by the execution layer
- dangerous commands still produce approval flows
- approval waits may turn into unfinished snapshots for the next turn

So this script:

```starlark
text = fs.read_text("foo.go")
if "TODO" in text:
    code.replace(path="foo.go", old="TODO", new="DONE")
term.run(terminal_type="powershell.exe", content="go test ./...")
```

still behaves correctly:

- reads happen now
- writes and terminal work go through runtime gating
- later turns see results or snapshots through developer logs

## Prompt Changes

The prompt should stop teaching fenced action block syntax.

Instead, it should teach:

- observation calls vs command calls
- `print(...)` as scratch reporting
- developer logs as the place where command results and snapshots return
- short examples of branching and direct commands

The return-format prompt should require:

- exactly one Starlark block when work is needed
- no legacy action fences

## Migration Direction

Since larger changes are acceptable, the migration can target the final direct-script model.

### Phase 1

- add Starlark block extraction to reply parsing
- add `dispatch/starlarkvm`
- add `ExecuteScript(...)` on the engine
- keep old action dispatch only as temporary compatibility infrastructure

### Phase 2

- add read-side `fs.*`
- add command-side `code.*`, `task.*`, `durable.*`, `term.*`, `control.*`
- add print capture into developer logs

### Phase 3

- make Starlark the default prompt format
- render command results and snapshots into next-turn developer state

### Phase 4

- shrink legacy action authoring support
- refactor old action structs/handlers only where they become an obstacle

## Recommendation

The right mental model is:

- Starlark is a small imperative control language
- `fs.*` returns observation values
- command APIs return `None`
- execution-layer internal effects are implicit, not script-visible
- unfinished work from the last accepted turn appears as snapshots on the next turn
- `print(...)` and command outcomes are fed back as developer logs

That is simpler for the agent than explicit effect objects, and it preserves the expressiveness that made you want a scripting layer in the first place.
