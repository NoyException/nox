# Action Starlark V1

Current nox agent turns are plain Starlark script only.

There is no XML reply wrapper, no deferred `None` command queue, and no user-visible intermediate action plan. The LLM writes one script, and the runtime executes it directly through the Starlark host libraries.

## Core Model

- A turn reply is exactly one Starlark script.
- Host methods execute immediately when called.
- Methods that may fail return zero or more ordinary values followed by a trailing `err: str`.
- `err == ""` means success.
- `err != ""` means that call failed.
- If the script should stop on that failure, call `nox.fail(err)`.

Example:

```python
err = nox.update_status(state="working", summary="editing config loader")
if err:
    nox.fail(err)

changed, err = code.replace(path="config.go", old="TODO", new="DONE")
if err:
    nox.fail(err)

if changed:
    err = nox.speak(text="config.go updated")
    if err:
        nox.fail(err)
```

## Required `nox` Calls

Every reply script must end with:

- `nox.update_status(state=..., summary=...)`

Optional:

- `nox.speak(text=...)`
- `nox.cancel(action_id=...)`
- `nox.fail(message)`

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

`term.wait`, `term.tail`, `term.status`, `term.write`, and `term.cancel` are currently unlimited.

## Terminal Model

`term.run(...)` is the last resort and requires direct user approval.

Current terminal API:

- `term.run(content: str, terminal_type: str) -> (pid: int, err: str)`
- `term.wait(pid: int, duration: str) -> (text: str, running: bool, err: str)`
- `term.write(pid: int, content: str) -> err: str`
- `term.tail(pid: int) -> (text: str, running: bool, err: str)`
- `term.status(pid: int) -> (running: bool, summary: str, err: str)`
- `term.cancel(pid: int) -> err: str`

Typical shape:

```python
pid, err = term.run(content="go test ./...", terminal_type="powershell.exe")
if err:
    nox.fail(err)

text, running, err = term.wait(pid, "2s")
if err:
    nox.fail(err)

print(text)
```

## Library Summary

Observation:

- `fs.glob(...) -> (paths: list[str], err: str)`
- `fs.list(...) -> (entries: list[dict], err: str)`
- `fs.search(...) -> (matches: dict[str, list[int]], err: str)`
- `fs.read_lines(...) -> (lines: list[dict], err: str)`
- `fs.exists(...) -> (exists: bool, err: str)`

Code writes:

- `code.apply_patch(...) -> (changed: bool, last_match_line: int | None, last_match_path: str, err: str)`
- `code.transcode(...) -> (changed: bool, err: str)`
- `code.replace(...) -> (changed: bool, err: str)`
- `code.replace_all(...) -> (changed: bool, err: str)`
- `code.insert_before(...) -> (changed: bool, err: str)`
- `code.insert_after(...) -> (changed: bool, err: str)`

Task graph:

- `task.add_child(...) -> (task_id: int, err: str)`
- `task.patch(...) -> err: str`
- `task.delete(...) -> err: str`

Durable state:

- `durable.set_objective(...) -> err: str`
- `durable.add_assumption(...) -> (assumption_id: str, err: str)`
- `durable.validate_assumption(...) -> err: str`
- `durable.invalidate_assumption(...) -> err: str`
- `durable.accept_decision(...) -> (decision_id: str, err: str)`
- `durable.reject_decision(...) -> (decision_id: str, err: str)`
- `durable.retract_decision(...) -> err: str`
- `durable.add_thread(...) -> (thread_id: str, err: str)`
- `durable.resolve_thread(...) -> err: str`
- `durable.drop_thread(...) -> err: str`

Child control:

- `control.say(...) -> err: str`
- `control.stop(...) -> err: str`
- `control.kill(...) -> err: str`

## Execution Notes

- Effects happen at call time, inside the script.
- There is no hidden post-script commit queue.
- A later call can still fail even if an earlier write already succeeded.
- Script output and action result history are shown back to the agent on later turns through developer context.

This is the intended mental model: normal scripting, explicit `err`, explicit abort, explicit terminal handles.
