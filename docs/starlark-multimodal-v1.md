# Starlark Multimodal V1

This document defines the first Starlark-facing multimodal workflow for nox.

## Goal

Allow a script to:

- import a workspace image or PDF into the asset store
- register that asset under a session-local name
- refer to that stored asset by name inside the same session
- inject the asset into `# Script Output`
- let the next LLM turn consume that non-text artifact through the existing `content.Part` pipeline

This design does not replace user-originated attachments. User attachments still enter the runtime as user message parts through `SaySessionParts(...)`.

## Core Model

Multimodal script output is not text-only.

`# Script Output` may now contain:

- ordinary text log lines
- image parts
- file parts

In prompt assembly, those parts stay in the same developer message. This allows a script step to emit:

- text before the asset
- the asset itself
- text after the asset

## API

### `asset.import_image(path: str, name: str) -> (meta: dict, err: str)`

Imports a workspace-local image into `.nox/assets` and registers it under the current session.

The returned dict currently contains:

- `name`
- `kind`
- `mime_type`
- `original_name`
- `size_bytes`
- `width`
- `height`
- `page_count`

`asset.import_image(...)` fixes the asset's type at import time. Downstream attach calls should not need to guess whether the asset is an image.

### `asset.import_pdf(path: str, name: str) -> (meta: dict, err: str)`

Imports a workspace-local PDF into `.nox/assets` and registers it under the current session.

The same metadata shape is returned. For PDFs, `page_count` is populated when available.

`asset.import_pdf(...)` also fixes the type at import time.

### `asset.list() -> list[dict]`

Lists the current session's named assets.

### `asset.remove(name: str) -> err: str`

Removes one named asset from the current session namespace.

If no session still references the same underlying blob, the stored asset files are deleted too.

### `log.attach(name: str, detail: str = "auto") -> err: str`

Looks up an existing asset from the current session namespace and appends the corresponding non-text `content.Part` into the current script output.

Current behavior:

- imported images become `image` parts
- imported PDFs become `file` parts

For images, `detail` is forwarded to the image part and is intended for model-side detail selection such as `auto`, `low`, or `high`.

For PDFs in V1, `detail` is accepted but no page-range selection is implemented yet. Page-windowing can be added later without changing the import model.

## Why `log.attach`

`log.attach(...)` is intentionally modeled as a script-output operation, not as a UI display helper.

Its job is:

- take an already imported asset
- append the corresponding non-text part into this script step's output
- make that artifact visible to the next prompt turn

It is not a generic "show this in the UI" instruction.

## Example

```python
image, err = asset.import_image(path="screens/button-crop.png", name="button_crop")
if err:
    fail(err)

log.short("inspecting the button crop")
err = log.attach(name="button_crop", detail="high")
if err:
    fail(err)

log.short("artifact attached for the next turn")
```

Possible resulting prompt shape:

- `TextPart("# Script Output ...")`
- `ImagePart(...)`
- `TextPart("artifact attached for the next turn")`

## Non-Goals In V1

This version does not yet implement:

- user-facing `/attach` or paste-image input in the TUI
- page-range attachment for PDFs
- audio import or audio attach
- image resizing/downsampling policy inside the script layer

Session scoping rules in V1:

- assets belong to one session namespace
- `log.attach(...)`, `asset.list()`, and `asset.remove(...)` only see the current session's assets
- deleting a session physically removes its asset manifest and garbage-collects any no-longer-referenced blobs

These rules intentionally keep asset visibility aligned with session boundaries.
