# Manual Starlark Smoke Tests

Use these as script tails after `</cancel>`.

Minimal reply skeleton:

```text
<working_memory>
test script
</working_memory>
<status>
state: working
summary: running smoke test
</status>
<next_wake>1s</next_wake>
<cancel>none</cancel>
PASTE SCRIPT HERE
```

All examples below only touch `test/*.txt`.

## 0. Bootstrap Files

Creates a few text files under `test/` so the later scripts have something deterministic to work with.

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
*** End Patch""")

fs.pin(path="test/a.txt", start_line=1, line_count=20)
fs.pin(path="test/b.txt", start_line=1, line_count=20)
```

Expected:

- `test/a.txt`, `test/b.txt`, `test/c.txt` are created.
- Two pinned snapshots appear for `test/a.txt` and `test/b.txt`.

## 1. `fs.glob` + `fs.read_text` + `print`

Finds lines containing `filesystem` and prints file path, line number, and line text.

```python
files = fs.glob("test/*.txt")
print("matched", len(files), "files")
for file in files:
    for line_no, line in enumerate(fs.read_text(file).split("\n"), 1):
        if "filesystem" in line:
            print(file + ":" + str(line_no), line)
```

Expected:

- Work Log shows one `matched ... files` line.
- Work Log shows matches from `test/a.txt`, `test/b.txt`, and `test/c.txt`.

## 2. `regex` Module

Uses RE2 regex helpers for search, find, findall, and replace.

```python
load("regex", "regex")

text = fs.read_text("test/b.txt")
print("search", regex.search("filesystem\\s+TODO", text))
print("find", regex.find("filesystem\\s+TODO", text))
print("findall", regex.findall("[a-z]+", text))
print("replace", regex.replace("filesystem\\s+TODO", text, "filesystem DONE", 1))
```

Expected:

- `search True`
- `find filesystem TODO`
- `findall [...]`
- `replace ... filesystem DONE ...`

## 3. `math` + `json`

Verifies allowed pure libraries.

```python
load("math", "math")
load("json", "json")

files = fs.glob("test/*.txt")
payload = {
    "file_count": len(files),
    "ceil_demo": math.ceil(1.2),
}
print(json.encode(payload))
```

Expected:

- Work Log contains JSON like `{"ceil_demo":2,"file_count":3}`.

## 4. `code.replace_all` + `insert_before` + `insert_after` + `pin`

Does real edits to `test/a.txt` and pins the result.

```python
text = fs.read_text("test/a.txt")

if "BEGIN" not in text:
    code.insert_before(path="test/a.txt", anchor="alpha", text="BEGIN\n")

text = fs.read_text("test/a.txt")
if "END" not in text:
    code.insert_after(path="test/a.txt", anchor="beta", text="\nEND")

code.replace_all(path="test/a.txt", old="TODO", new="DONE")
fs.pin(path="test/a.txt", start_line=1, line_count=20)
```

Expected `test/a.txt` content:

```text
BEGIN
alpha
DONE filesystem alpha
beta
END
```

## 5. `code.apply_patch`

Applies a full patch document directly.

```python
code.apply_patch(content="""*** Begin Patch
*** Update File: test/c.txt
@@
-123
+123 patched
*** End Patch""")

fs.pin(path="test/c.txt", start_line=1, line_count=20)
```

Expected:

- `test/c.txt` line 1 becomes `123 patched`.

## 6. `code.transcode`

Changes file encoding explicitly, while text should remain readable through `fs.read_text`.

```python
code.transcode(path="test/b.txt", encoding="utf-16le-bom")
print(fs.read_text("test/b.txt"))
```

Expected:

- Work Log still shows decoded text correctly.
- File encoding on disk changes to `utf-16le-bom`.

## 7. Long-Running `term.run` Snapshot

Starts a long-running PowerShell command.
It writes one file immediately, then sleeps, then writes another file.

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

## 8. Cancel The Long-Running Terminal

This is not a script. On the next turn, reply with:

```text
<working_memory>
cancel terminal
</working_memory>
<status>
state: working
summary: cancelling terminal
</status>
<next_wake>1s</next_wake>
<cancel>A{id}</cancel>
```

Replace `A{id}` with the actual running terminal snapshot id.

Expected:

- The running terminal snapshot disappears.
- If you cancel before the sleep finishes, `test/term-started.txt` should exist but `test/term-finished.txt` should not.

## 9. Verify Cancel Actually Released

Run this after cancellation:

```python
print("started", fs.exists("test/term-started.txt"))
print("finished", fs.exists("test/term-finished.txt"))
files = fs.glob("test/*.txt")
print("files", files)
```

Expected when cancellation worked early enough:

- `started True`
- `finished False`

## 10. Cancel A Pin Snapshot

First create or refresh a pin:

```python
fs.pin(path="test/a.txt", start_line=1, line_count=20)
```

Then on the next turn cancel the shown pin snapshot id through `<cancel>A{id}</cancel>`.

Expected:

- The pin snapshot disappears from Current Active State.
- The file itself remains unchanged.
