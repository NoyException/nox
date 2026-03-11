# Action Syntax V2

## Goals

Action syntax must optimize for:

- low bracket-mismatch risk for LLM output
- readable multi-line payloads
- strict, small parser surface
- no dependency on YAML or JSON parsers for agent-facing syntax

This document defines the new agent-facing action syntax and the migration plan from the current JSON-fenced syntax.

## Core Form

Each action remains a fenced block. The fence tag is the action kind.

Example:


```filesystem
method: read_range
path: go.mod
start_line: 1
line_count: 20
```

The block body uses a restricted key-value syntax. It is YAML-like in appearance, but it is not YAML.

## Grammar

Inside an action fence, each field must use one of these forms:

```text
key: value
key: |
|line 1
|line 2
```

Rules:

1. `key` must match `[a-z][a-z0-9_]*`
2. `key: value` stores a single-line string value
3. `key: |` starts a literal multi-line block
4. lines inside a literal block must start with `|`
5. the first `|` of each literal line is stripped; remaining content is preserved verbatim
6. `|` by itself represents a blank line inside the literal block
7. comments are not supported
8. nested objects are not supported
9. arrays are not supported as a generic syntax feature
10. duplicate keys are allowed only when the target action explicitly marks the field as repeatable

All parsed values start as strings. Action-specific parsers are responsible for converting them to integers, booleans, lists, or structured payloads.

## Type Conversion Rules

The generic parser does not apply YAML-style implicit typing.

Allowed conversions at the action layer:

- integer: decimal only
- boolean: `true` or `false` only
- repeated field list: same key repeated multiple times
- comma-separated list: only when the action spec explicitly allows it

Unsupported:

- hexadecimal numbers
- quoted-string escape processing
- YAML booleans like `yes` / `on`
- YAML null semantics

## Action Mappings

### `filesystem`

Allowed fields:

- `method` string, required
  - execution mode
  - one of `list`, `read_range`, `search`
- `path` string, required and repeatable for `list` / `search`
  - workspace-relative path within project root and task scope
  - `list` / `search` union all specified files and directories
  - `read_range` requires exactly one `path`
- `start_line` integer, `read_range` only
  - 1-based first line to read
- `line_count` integer, `read_range` only
  - number of lines to read starting from `start_line`
  - runtime clamps one `read_range` to at most `500` lines even if a larger value is requested
- `filename_regex` string, `list` only, optional
  - regexp matched against candidate entry file names
  - omit it to list everything
- `recurse` boolean, `list` / `search` optional
  - recurse into subdirectories when `true`
  - for `search`, omitting `recurse` on a directory defaults to `true`
- `exclude` string or literal block, `list` / `search` only, repeatable
  - workspace-relative path prefix to skip, such as `build`, `runs`, or `./build`
- `content` string or literal block, `search` only, repeatable and required
  - one content needle per field
  - repeating `content` unions the match set
- `content_regex` string or literal block, `search` only, repeatable
  - one regexp pattern per field
  - repeating `content_regex` unions the match set
  - `search` requires at least one `content` or `content_regex`

Search semantics:

- `search` checks file content only
- plain-text `content` and regexp `content_regex` are both supported and are ORed together
- `search` no longer filters by `filename_regex`
- `search` skips hidden entries, common noisy directories such as `.git` / `node_modules`, and likely binary files by default
- each rendered match line is `relative/path:line| content`
- for very long lines, render truncates around the first match instead of showing the full line
- `update()` keeps at most `50` matched lines per file for diversity
- render explicitly marks files that hit the per-file cap
- `update()` stops after `1000` matched lines globally
- when more matches exist beyond that cap, render appends `... (more matches omitted)`

Example:

```filesystem
method: list
path: .
path: internal/nox
recurse: true
exclude: build
filename_regex: .*\.go$
```

```filesystem
method: search
path: .
path: runs/latest.log
recurse: true
exclude: runs/archive
content: HandleAction
content: Dispatch
content_regex: Action[A-Za-z_ ]+
```

### `terminal`

Allowed fields:

- `content` string or literal block, required
  - command text to execute
- `pid` integer, optional
  - send `content` into an existing terminal session
- `terminal_type` string, optional
  - create a new terminal session of this type, then execute `content`

Constraints:

- `content` is required
- exactly one of `pid` or `terminal_type` is required
- `content` should prefer `|` for multi-line commands
- all terminal actions are dangerous operations and require approval
- when using `pid`, prefer `next_wake >= 2s`
- when using `terminal_type`, prefer `next_wake >= 4s`

Example:

```terminal
terminal_type: powershell.exe
content: |
|go test ./...
```

### `task`

`task` is the unified task-graph action. It replaces the old separate `task_patch` and `add_child` actions.

Allowed fields:

- `method` string, required
  - one of `add_child`, `patch`, `delete`
- `task_id` integer, `patch` / `delete` only
  - target task id
- `summary` string
  - required for `add_child`
  - optional for `patch`
  - ignored for `delete`
- `acceptance` string, optional
  - child acceptance for `add_child`
  - replacement acceptance for `patch`
- `priority` string, optional
  - one of `P0`, `P1`, `P2`, `P3`
- `deps` comma-separated integer list, optional
  - existing task id dependencies
  - used by `add_child` and `patch`
- `ref` string, `add_child` only
  - local alias for this new child within the current reply
- `dep_refs` comma-separated string list, `add_child` only
  - depend on earlier same-reply `task method=add_child` blocks by their `ref`
- `scope_path` string, repeatable
  - workspace-relative scope path entries
- `scope_perms` string, optional
  - one of `ro`, `rw`, `exec`
- `scope_network` string, optional
  - `allow` or `deny`
- `splittable` boolean, optional
  - whether the target or new task may emit task actions
- `note` string, repeatable
  - initial notes for `add_child`
  - appended notes for `patch`

Semantics:

- `method=add_child` creates a child under the current focused task
- multiple `method=add_child` blocks may appear in one reply
- `dep_refs` can only point to earlier same-reply `ref` values; they cannot point forward
- `method=patch` updates an existing task
- `method=delete` deletes a non-working task
- the runtime rejects `delete` when the task is still `running`, still has child tasks, or is still depended on by other tasks

Example `add_child`:

```task
method: add_child
ref: parser
summary: implement parser stage
```

Example `add_child` with same-reply dependency:

```task
method: add_child
summary: implement validation stage
dep_refs: parser
```

Example `patch`:

```task
method: patch
task_id: 123
acceptance: cover detached action prompt rendering
priority: P1
deps: 7, 8
scope_path: internal/nox/agent
scope_perms: rw
scope_network: deny
note: follow new action syntax v2
```

Example `delete`:

```task
method: delete
task_id: 123
```

### `say`

Allowed fields:

- `message` string, required
  - message text delivered to the child agent
- `target_task_id` integer, optional
  - explicit child task id; may be omitted only when runtime can infer a single child target

`target_task_id` may be omitted when runtime semantics allow implicit single-child targeting.

### `stop`

Allowed fields:

- `target_task_id` integer, optional
  - explicit target task id; defaults to current focused task
- `reason` string, optional
  - operator-readable stop reason

### `kill`

Allowed fields:

- `target_task_id` integer, optional
  - explicit target task id; defaults to current focused task
- `reason` string, optional
  - operator-readable kill reason

## Reserved Future Action

### `apply_patch`

`apply_patch` must be a standalone action kind. It must not be represented as `filesystem.method`.

Allowed fields:

- `content` literal block, required
  - patch body in the custom `*** Begin Patch` / `*** End Patch` format
  - agent should always emit patch text as UTF-8; runtime will decode and convert target file encodings automatically when supported

Planned shape:

```apply_patch
content: |
|*** Begin Patch
|*** Update File: foo.go
|@@
|-old
|+new
|*** End Patch
```

Reason:

- raw multi-line patch text must not go through JSON escaping
- task graph patching and file patching should remain different action kinds

## Error Semantics

The parser must fail clearly on:

- missing fence tag
- invalid field line without `:`
- invalid key name
- duplicate non-repeatable field
- invalid literal block line format
- missing required field
- unsupported field for the given action
- invalid integer / boolean / enum conversion

Parse errors should be explicit and local, for example:

- `terminal: exactly one of pid or terminal_type is required`
- `task: duplicate field "summary"`
- `filesystem: read_range.start_line must start from 1`

## Migration Plan

### Phase 0

- finalize this syntax spec
- unify `add_child` and `task_patch` into `task`

Status: complete

### Phase 1

- add a strict restricted-block parser
- keep JSON-fenced syntax temporarily for compatibility
- teach `action.ParseActionBlock` to accept both formats

Status: complete

### Phase 2

- switch prompt examples and instructions to v2 syntax
- switch synthetic LLM tests to v2 syntax
- add parser coverage for every public action kind

Status: complete

### Phase 3

- remove JSON action parsing from the agent-facing action path
- keep only restricted-block syntax

Status: complete

### Phase 4

- add `apply_patch` as a new action kind using `content: |`
- remove any remaining overloading of file mutation into unrelated actions

Status: complete

## Implementation Notes

- parser code should stay in `internal/nox/action`
- the generic syntax parser should only know about fields, blocks, and repeated keys
- type conversion and semantic validation should stay action-specific
- prompt migration should happen after dual-parse support exists, not before
