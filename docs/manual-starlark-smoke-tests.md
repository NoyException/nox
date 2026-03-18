# Manual Starlark Smoke Tests

Use these inside a single `<script_...>...</script_...>` block after `</cancel>`.

Minimal reply skeleton:

```text
<reply>
<working_memory>
test script
</working_memory>
<status>
<state>working</state>
<summary>running smoke test</summary>
</status>
<next_wake>1s</next_wake>
<cancel>none</cancel>
<script_smoke1>
PASTE SCRIPT HERE
</script_smoke1>
</reply>
```

All examples below only touch `test/*`.

## 0. Bootstrap Workspace

Create a deterministic workspace once before the later scenarios.

```python
code.apply_patch(content="""*** Begin Patch
*** Add File: test/a.txt
+alpha
+TODO filesystem alpha
+beta
*** Add File: test/b.txt
+hello
+filesystem TODO beta
+world
*** Add File: test/c.txt
+123
+456
+filesystem 789
*** Add File: test/sub/nested.go
+package test
+
+// TODO nested
+func run() {}
*** End Patch""")

fs.pin(path="test/a.txt", start_line=1, line_count=20)
fs.pin(path="test/b.txt", start_line=1, line_count=20)
```

Expected:

- `test/a.txt`, `test/b.txt`, `test/c.txt`, and `test/sub/nested.go` exist.
- Two pinned snapshots appear for `test/a.txt` and `test/b.txt`.

## 1. Inspection + Search + Matcher + Pure Libraries

This is the main read-side smoke test. It covers:

- `fs.list`
- `fs.search`
- `fs.read_lines`
- `matcher.*`
- `quota.*`
- `load("math", "math")`
- `load("json", "json")`

```python
load("math", "math")
load("json", "json")

entries = fs.list(
    path="test",
    recurse=True,
    filename=[matcher.end_with(".txt"), matcher.end_with(".go")],
)
matches = fs.search(
    path="test",
    content=[matcher.contains("filesystem"), matcher.regex("TODO\\s+nested")],
    filename=[matcher.end_with(".txt"), matcher.end_with(".go")],
    before=1,
    after=1,
)
head = fs.read_lines(path="test/a.txt", end_line=2)
tail = fs.read_lines(path="test/b.txt", start_line=2)
summary = {
    "entry_count": len(entries),
    "match_count": len(matches),
    "fs_remaining": quota.remaining(library="fs"),
    "ceil_demo": math.ceil(1.2),
}
print("summary", json.encode(summary))
print("head", head[0]["line"], head[0]["text"], head[1]["line"], head[1]["text"])
for item in tail:
    print("tail", item["line"], item["text"])
for item in matches:
    print("match", item["path"], item["line"], item["text"])
print("contains", matcher.matches(pattern="TODO", text="TODO filesystem alpha"))
print("prefix", matcher.matches(pattern=matcher.begin_with("hello"), text="hello world"))
print("replace", matcher.replace(pattern=matcher.regex("TODO|filesystem"), text="TODO filesystem alpha", repl="DONE"))
```

Expected:

- `summary` JSON appears in the Work Log.
- `ceil_demo` is `2`.
- Matches include:
  - `test/a.txt`
  - `test/b.txt`
  - `test/c.txt`
  - `test/sub/nested.go`
- `head` shows lines 1-2 of `test/a.txt`.
- `tail` shows lines 2+ of `test/b.txt`.
- `contains True`
- `prefix True`
- `replace DONE DONE alpha`

## 2. Edit + Pin + Encoding Round Trip

This is the main write-side smoke test. It covers:

- `code.insert_before`
- `code.insert_after`
- `code.replace_all`
- `code.apply_patch`
- `code.transcode`
- `fs.read_lines`
- `fs.pin`

```python
lines = fs.read_lines(path="test/a.txt", end_line=20)
has_begin = False
has_end = False
for item in lines:
    if item["text"] == "BEGIN":
        has_begin = True
    if item["text"] == "END":
        has_end = True

if not has_begin:
    code.insert_before(path="test/a.txt", pattern="alpha", text="BEGIN\n")
if not has_end:
    code.insert_after(path="test/a.txt", pattern=matcher.exact("beta"), text="\nEND")

code.replace_all(path="test/a.txt", old="TODO", new="DONE")
code.apply_patch(content="""*** Begin Patch
*** Update File: test/c.txt
@@
-123
+123 patched
*** End Patch""")
code.transcode(path="test/b.txt", encoding="utf-16le-bom")

print("b-lines")
for item in fs.read_lines(path="test/b.txt", end_line=20):
    print(item["line"], item["text"])

fs.pin(path="test/a.txt", start_line=1, line_count=20)
fs.pin(path="test/c.txt", start_line=1, line_count=20)
```

Expected `test/a.txt` content:

```text
BEGIN
alpha
DONE filesystem alpha
beta
END
```

Expected additional outcomes:

- `test/c.txt` line 1 becomes `123 patched`.
- `test/b.txt` stays readable in the Work Log after transcoding.
- New pinned snapshots appear for `test/a.txt` and `test/c.txt`.

## 3. Long-Running Terminal + Cancel + Verification

This is the detached-work smoke test.

### 3.1 Start terminal work

```python
term.run(
    content="Set-Content -Path test/term-started.txt -Value 'started'; Start-Sleep -Seconds 20; Set-Content -Path test/term-finished.txt -Value 'finished'",
    terminal_type="powershell.exe",
)
```

Expected:

- A running terminal snapshot appears in Current Active State with some `A{id}`.
- `test/term-started.txt` should appear quickly.
- `test/term-finished.txt` should appear only after the sleep completes.

### 3.2 Cancel the running terminal

This is not a script. On the next turn, reply with:

```text
<reply>
<working_memory>
cancel terminal
</working_memory>
<status>
<state>working</state>
<summary>cancelling terminal</summary>
</status>
<next_wake>1s</next_wake>
<cancel>A{id}</cancel>
</reply>
```

Replace `A{id}` with the actual running terminal snapshot id.

Expected:

- The running terminal snapshot disappears.
- If you cancel before the sleep finishes, `test/term-started.txt` should exist but `test/term-finished.txt` should not.

### 3.3 Verify cancellation state

```python
print("started", fs.exists("test/term-started.txt"))
print("finished", fs.exists("test/term-finished.txt"))
print("files", fs.glob("test/*.txt"))
```

Expected when cancellation worked early enough:

- `started True`
- `finished False`

## 4. Cancel A Pin Snapshot

First create or refresh a pin:

```python
fs.pin(path="test/a.txt", start_line=1, line_count=20)
```

Then on the next turn cancel the shown pin snapshot id through `<cancel>A{id}</cancel>`.

Expected:

- The pin snapshot disappears from Current Active State.
- The file itself remains unchanged.
