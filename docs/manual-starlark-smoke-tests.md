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

- verify `fs.grep(...)` can find matching files
- verify `fs.read(...)` can read narrow windows
- verify `fs.match_context(...)` can read per-match windows inside a known file

```text
<reply>
<state>working</state>
<target>running read-side smoke test</target>
<script_ab12 lang="starlark">
matches, err = fs.grep(path="test", content="TODO", recurse=True, max_matched_files=20)
if err:
    fail(err)
print("matched-files", len(matches))
for path, lines in matches.items():
    print("match", path, len(lines))
    chunks, err = fs.read(path=path, ranges=[(1, 6)])
    if err:
        fail(err)
    print("window", path, len(chunks[0]["lines"]))
</script_ab12>
</reply>
```

Expected:

- `test/a.txt`, `test/b.txt`, and `test/sub/nested.go` should be matched
- each matched file should produce a non-empty `window`

Optional single-file context check:

```text
matches, err = fs.match_context(path="test/sub/nested.go", content="TODO", before=1, after=1)
if err:
    fail(err)
print("single-file-match-context", len(matches), matches[0]["line"])
```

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

chunks, err = fs.read(path="test/a.txt", ranges=[(1, 5)])
if err:
    fail(err)
for line_no, text in chunks[0]["lines"]:
    print(line_no, text)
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
- verify partial failures are surfaced through per-file `results` plus a short final summary err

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
print("final-err", err)
for path, path_exists, applied, last_match_line, patch_err in results:
    print("result", path, path_exists, applied, last_match_line, patch_err != "")
    if patch_err:
        current, read_err = fs.read(path=path, ranges=[(1, 5)])
        if read_err:
            fail(read_err)
        print("current-lines", path, len(current[0]["lines"]))
</script_ab12>
</reply>
```

Expected:

- the result for `test/c.txt` should have `applied == True`
- final `err` should be a short summary like `1 of 2 patch blocks failed; inspect per-file patch_err results`
- the result for `test/b.txt` should have `applied == False`
- `patch_err` should be non-empty
- `last_match_line` may be `None` when no useful context matched
