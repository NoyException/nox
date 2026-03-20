# Action Starlark V1

Current nox agent replies use a plain-text header plus an optional Starlark body.

## Reply Format

```text
state: working | idle | finished | request_decision
target: one-sentence runtime-visible target
speak: optional user-facing text; required for idle/finished/request_decision
[starlark_begin]
...raw multi-line Starlark script...
```

Rules:

- `state:` must be first.
- `target:` must be second.
- `speak:` is optional only while `state: working`.
- While still `working`, omit `speak` only when the user did not send a new message and you have no new progress worth reporting.
- `[starlark_begin]` is allowed only while `state: working`.
- Everything after `[starlark_begin]` is raw Starlark source.

## Core Model

- Host methods execute immediately when called.
- Methods that may fail return zero or more ordinary values followed by a trailing `err: str`.
- `err == ""` means success.
- `err != ""` means that call failed.
- If the script should stop on that failure, call `fail(err)`.

Example:

```text
state: working
target: editing config loader
speak: config.go is being updated now.
[starlark_begin]
results, err = code.apply_patch(content=r"""*** Begin Patch
*** Update File: config.go
@@
-TODO
+DONE
*** End Patch""")
if err:
    print("apply_patch reported a partial or aggregate error; inspect results before failing")

applied_any = False
for path, path_exists, applied, last_match_line, patch_err in results:
    if applied:
        applied_any = True
    elif patch_err:
        print(path + " failed: " + patch_err)

if err and not applied_any:
    fail(err)
```

## Official `load(...)`

Only these official modules are allowed:

- `load("math", "math")`
- `load("json", "json")`

All `load(...)` statements must appear first at top level.

## Quotas

Quotas are method-level, not library-level.

Use:

- `quota.limit(name)`
- `quota.used(name)`
- `quota.remaining(name)`
- `quota.methods()`

Examples:

- `quota.remaining("fs.search")`
- `quota.remaining("code.apply_patch")`
- `quota.remaining("term.run")`
