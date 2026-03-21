# Manual Starlark Smoke Tests

All examples below use the current reply protocol. Do not wrap them in XML or markdown fences.

## Reply Header

```text
<reply>
<state>working</state>
<target>running smoke test</target>
<script_ab12 lang="starlark">
</script_ab12>
</reply>
```

Append raw Starlark inside `<script_xxxx lang="starlark">...</script_xxxx>`.

## 0. Bootstrap Workspace

```text
<reply>
<state>working</state>
<target>bootstrapping smoke test workspace</target>
<script_ab12 lang="starlark">
results, err = code.apply_patch(content=r"""*** Begin Patch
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
    fail(err)
</script_ab12>
</reply>
```

All manual smoke tests should stay within `test/*`.

## 1. Read Side

Goal:

- verify `fs.search(...)` can find matching files
- verify `fs.read_lines(...)` can read a narrow window

```text
<reply>
<state>working</state>
<target>running read-side smoke test</target>
<script_ab12 lang="starlark">
matches, err = fs.search(path="test", content="TODO", recurse=True, max_matched_files=20)
if err:
    fail(err)
print("matched-files", len(matches))
for path, lines in matches.items():
    print("match", path, len(lines))
    window, err = fs.read_lines(path=path, start_line=1, end_line=6)
    if err:
        fail(err)
    print("window", path, len(window))
</script_ab12>
</reply>
```

Expected:

- `test/a.txt`, `test/b.txt`, and `test/sub/nested.go` should be matched
- each matched file should produce a non-empty `window`

## 2. Write Side Success

Goal:

- verify `code.apply_patch(...)` applies a real update
- verify the changed file can be read back immediately

```text
<reply>
<state>working</state>
<target>running write-side success smoke test</target>
<script_ab12 lang="starlark">
results, err = code.apply_patch(content=r"""*** Begin Patch
*** Update File: test/a.txt
@@
-TODO filesystem alpha
+DONE filesystem alpha
*** End Patch""")
applied_any = False
for path, path_exists, applied, last_match_line, patch_err in results:
    if applied:
        applied_any = True
    elif patch_err:
        print("patch failed", path, patch_err)
if err and not applied_any:
    fail(err)

lines, err = fs.read_lines(path="test/a.txt", start_line=1, end_line=5)
if err:
    fail(err)
for item in lines:
    print(item["line"], item["text"])
</script_ab12>
</reply>
```

Expected:

- at least one result tuple should have `applied == True`
- `test/a.txt` should now contain `DONE filesystem alpha`

## 3. Write Side Partial Failure

Goal:

- verify one patch block can succeed while another fails
- verify patch misses are surfaced through per-file `results`
- verify the script does not immediately fail just because final `err` is non-empty

```text
<reply>
<state>working</state>
<target>running write-side partial-failure smoke test</target>
<script_ab12 lang="starlark">
results, err = code.apply_patch(content=r"""*** Begin Patch
*** Update File: test/c.txt
@@
-filesystem 789
+filesystem DONE 789
*** Update File: test/b.txt
@@
-THIS LINE DOES NOT EXIST
+replacement
*** End Patch""")
print("final-err-non-empty", err != "")
for path, path_exists, applied, last_match_line, patch_err in results:
    print("result", path, path_exists, applied, last_match_line, patch_err != "")
    if patch_err:
        current, read_err = fs.read_lines(path=path, start_line=1, end_line=5)
        if read_err:
            fail(read_err)
        print("current-lines", path, len(current))
</script_ab12>
</reply>
```

Expected:

- the result for `test/c.txt` should have `applied == True`
- final `err` should be non-empty
- the result for `test/b.txt` should have `applied == False`
- `patch_err` should be non-empty
- `last_match_line` may be `None` when no useful context matched
