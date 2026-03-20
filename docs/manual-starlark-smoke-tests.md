# Manual Starlark Smoke Tests

All examples below are plain reply scripts. Do not wrap them in XML or markdown fences when sending them to the agent runtime.

Before each smoke test, include the required `nox.*` calls somewhere in the script:

```python
err = nox.update_status(state="working", summary="running smoke test")
if err:
    nox.fail(err)
```

All examples below only touch `test/*`.

## 0. Bootstrap Workspace

```python
err = nox.update_status(state="working", summary="bootstrapping smoke test workspace")
if err:
    nox.fail(err)

changed, last_match_line, last_match_path, err = code.apply_patch(content=r"""*** Begin Patch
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
if err:
    nox.fail(err)
exists_a, err = fs.exists(path="test/a.txt")
if err:
    nox.fail(err)
exists_b, err = fs.exists(path="test/b.txt")
if err:
    nox.fail(err)
print("bootstrapped", exists_a, exists_b)
```

Expected:

- `test/a.txt`, `test/b.txt`, `test/c.txt`, and `test/sub/nested.go` exist.
- Bootstrap script completes without error.

## 1. Inspection + Search + Matcher + Pure Libraries

```python
load("math", "math")
load("json", "json")

err = nox.update_status(state="working", summary="running read-side smoke test")
if err:
    nox.fail(err)

entries, err = fs.list(
    path="test",
    recurse=True,
    filename=[matcher.end_with(".txt"), matcher.end_with(".go")],
)
if err:
    nox.fail(err)
matches, err = fs.search(
    path="test",
    content=[matcher.contains("filesystem"), matcher.regex("TODO\\s+nested")],
    filename=[matcher.end_with(".txt"), matcher.end_with(".go")],
    max_matched_files=20,
)
if err:
    nox.fail(err)
head, err = fs.read_lines(path="test/a.txt", end_line=2)
if err:
    nox.fail(err)
tail, err = fs.read_lines(path="test/b.txt", start_line=2)
if err:
    nox.fail(err)
summary = {
    "entry_count": len(entries),
    "match_count": len(matches),
    "fs_remaining": quota.remaining(name="fs.search"),
    "ceil_demo": math.ceil(1.2),
}
print("summary", json.encode(summary))
print("head", head[0]["line"], head[0]["text"], head[1]["line"], head[1]["text"])
for item in tail:
    print("tail", item["line"], item["text"])
for path, lines in matches.items():
    print("match", path, lines)
print("contains", matcher.matches(pattern="TODO", text="TODO filesystem alpha"))
print("prefix", matcher.matches(pattern=matcher.begin_with("hello"), text="hello world"))
print("replace", matcher.replace(pattern=matcher.regex("TODO|filesystem"), text="TODO filesystem alpha", repl="DONE"))
```

## 2. Edit + Encoding Round Trip

```python
err = nox.update_status(state="working", summary="running write-side smoke test")
if err:
    nox.fail(err)

lines, err = fs.read_lines(path="test/a.txt", end_line=20)
if err:
    nox.fail(err)
has_begin = False
has_end = False
for item in lines:
    if item["text"] == "BEGIN":
        has_begin = True
    if item["text"] == "END":
        has_end = True

if not has_begin:
    changed, err = code.insert_before(path="test/a.txt", pattern="alpha", text="BEGIN\n")
    if err:
        nox.fail(err)
if not has_end:
    changed, err = code.insert_after(path="test/a.txt", pattern=matcher.exact("beta"), text="\nEND")
    if err:
        nox.fail(err)

changed, err = code.replace_all(path="test/a.txt", old="TODO", new="DONE")
if err:
    nox.fail(err)
changed, last_match_line, last_match_path, err = code.apply_patch(content=r"""*** Begin Patch
*** Update File: test/c.txt
@@
-123
+123 patched
*** End Patch""")
if err:
    nox.fail(err)
changed, err = code.transcode(path="test/b.txt", encoding="utf-16le-bom")
if err:
    nox.fail(err)
a_lines, err = fs.read_lines(path="test/a.txt", end_line=20)
if err:
    nox.fail(err)
c_lines, err = fs.read_lines(path="test/c.txt", end_line=20)
if err:
    nox.fail(err)
print("a.txt lines", len(a_lines))
print("c.txt lines", len(c_lines))
```

## 3. Terminal Start + Await + Cancel

```python
err = nox.update_status(state="working", summary="starting terminal smoke test")
if err:
    nox.fail(err)

pid, err = term.run(
    content="Set-Content -Path test/term-started.txt -Value 'started'; Start-Sleep -Seconds 20; Set-Content -Path test/term-finished.txt -Value 'finished'",
    terminal_type="powershell.exe",
)
if err:
    nox.fail(err)

print("pid", pid)
```

On a later turn:

```python
err = nox.update_status(state="working", summary="reading terminal output")
if err:
    nox.fail(err)

text, running, err = term.wait(pid=PID_HERE, duration="2s")
if err:
    nox.fail(err)
print("running", running)
print(text)
```

Cancel later if needed:

```python
err = nox.update_status(state="working", summary="cancelling terminal")
if err:
    nox.fail(err)

err = term.cancel(pid=PID_HERE)
if err:
    nox.fail(err)
```
