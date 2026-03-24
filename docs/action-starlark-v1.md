# Action Starlark V1

Current nox agent replies use an XML-like reply envelope plus an optional Starlark body.

## Reply Format

```text
<reply>
<state>working | idle | finished | request_decision</state>
<target>one-sentence runtime-visible target</target>
<speak>optional multi-line user-facing text</speak>
<script lang="starlark">
...raw multi-line Starlark script...
</script>
</reply>
```

Rules:

- `<reply>` must wrap the entire response.
- `<state>` and `<target>` are required exactly once.
- `<speak>` is optional only while `<state>working</state>`.
- While still `working`, omit `<speak>` only when the user did not send a new message and you have no new progress worth reporting.
- `<script lang="starlark">` is allowed only while `<state>working</state>`. Bare `<script>` is also accepted, but the explicit `lang` form is preferred.
- The content inside `<script ...>` is raw multi-line Starlark source.
- If the script source needs the literal string `</script>`, write it as `"<"+"/script>"`.
- Do not place a raw `</speak>` at the start of a line inside `<speak>`. If you must mention it literally, write `` `</speak>` `` instead.
- Parser boundaries only recognize `</speak>` and `</script>` when they start at column 0 with no prefix.

## Core Model

- Host methods execute immediately when called.
- Methods that may fail return zero or more ordinary values followed by a trailing `err: str`.
- `err == ""` means success.
- `err != ""` means that call failed.
- If the script should stop on that failure, call `fail(err)`.
- Use `sorted(iterable, key=<callable>, reverse=False) -> list` instead of `list.sort()`: Starlark does not provide a `list.sort()` method. Omit `key` entirely when unused; do not pass `None`.

Example:

```text
<reply>
<state>working</state>
<target>editing config loader</target>
<speak>
config.go is being updated now.
</speak>
<script lang="starlark">
results, err = code.apply_patch(content=r"""*** Begin Patch
*** Update File: config.go
@@
-TODO
+DONE
*** End Patch""")
if err:
    print("apply_patch reported a partial or aggregate error; inspect results before failing")

applied_any = False
for path, path_exists, patch_err in results:
    if patch_err == "":
        applied_any = True
    elif patch_err:
        print(path + " failed: " + patch_err)

if err and not applied_any:
    fail(err)
</script>
</reply>
```

## Official `load(...)`

Only these official modules are allowed:

- `load("math", "math")`
- `load("json", "json")`

## Quotas

Quotas are method-level, not library-level.

Current shared groups are narrow by design. In particular, the `read_only` quota only applies to `fs.read` and `fs.match_context`; `fs.find`, `fs.stat`, `fs.grep`, and `fs.exists` are not quota-limited.

`code.move(from=..., to=...)` is available for moving or renaming files. It consumes the `edit` quota like other code-writing operations. If either the source or destination resolves outside the workspace root, the runtime requests approval before executing it.

Use:

- `quota.limit(name)`
- `quota.used(name)`
- `quota.remaining(name)`
- `quota.methods()`

Examples:

- `quota.remaining("fs.grep")`
- `quota.remaining("code.apply_patch")`
- `quota.remaining("term.run")`
