# Manual Starlark Smoke Tests

All examples below use the current reply protocol. Do not wrap them in XML or markdown fences.

## Reply Header

```text
state: working
summary: running smoke test
[starlark_begin]
```

Append raw Starlark after `[starlark_begin]`.

## 0. Bootstrap Workspace

```text
state: working
summary: bootstrapping smoke test workspace
[starlark_begin]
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
```

All manual smoke tests should stay within `test/*`.
