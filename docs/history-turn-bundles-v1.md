# History Turn Bundles V1

This document defines the next history model for MicroAgent prompts.

The goal is to make recent history causal and replayable without letting old raw assistant replies pollute output format or letting old snapshots linger in the prompt.

## Design Goals

1. Use `turn bundle` as the canonical unit of recent history.
2. Keep recent history causally ordered: user -> assistant -> resulting action facts.
3. Keep raw assistant format examples limited and intentional.
4. Keep snapshots out of normal history; snapshots are current-state only.
5. Make future compression deterministic enough to be implemented as state reduction, not free-form summarization.

## Core Principle

Recent history should not be stored or rendered as separate buckets like:

- recent user/assistant messages
- recent action history
- current snapshots

Instead, recent history should be stored and rendered as ordered `turn bundles`.

A turn bundle answers one question:

What happened around one accepted assistant decision turn, and what durable facts came out of it?

## Turn Bundle Definition

A `turn bundle` is the minimal causal unit for prompt history.

It contains:

1. incoming user messages assigned to that turn
2. the accepted assistant reply for that turn
3. action events that happened after that reply and belong to that turn
4. optional bundle metadata for later compression

Recommended conceptual shape:

```text
TurnBundle
- turn
- user_messages[]
- assistant_reply
- action_events[]
- compressed_summary
- finalized
```

## What Counts As A Turn

The bundle key is the assistant reasoning turn, not wall clock time.

Rules:

- user messages received before a request is sent belong to the next upcoming turn
- user messages received while one LLM request is already in flight also belong to the next turn after that reply
- the accepted assistant reply produced by request `turn = N` anchors bundle `N`
- action results/errors caused by that accepted reply also belong to bundle `N`

This keeps the bundle aligned with request send order and accepted reply order.

## Assistant History Policy

Only a very small hot window should remain raw.

Recommended rule:

- keep exactly the most recent accepted assistant reply as a real `assistant` message
- older assistant replies should not remain as raw `assistant` history in the prompt
- older bundles should be rendered through `developer` transcript / compressed history form

Reason:

- the latest accepted assistant reply is the single best format example
- older raw assistant replies tend to cause format imitation drift and multi-reply pollution

## Action Event Policy

Action events are part of the bundle, but snapshots are not normal action history.

There are three action fact categories:

1. `completed result`
2. `error`
3. `unfinished snapshot`

Only `completed result` and `error` belong in bundle history.

`unfinished snapshot` must not be stored as a normal history event inside the bundle.

Reason:

- a snapshot is not a durable historical fact
- it is only the latest known state of still-running attached work
- if snapshots enter history, old prompt windows will contain obsolete in-progress state that is no longer authoritative

So the rule is:

- bundles persist results and errors
- current state renders snapshots on demand

## Snapshot Storage Design

Snapshots should still be stored in local state, but outside turn bundle history.

Recommended split:

1. `TurnBundles`
   - durable history
   - stores user messages, accepted assistant reply, action results, action errors

2. `ActionSnapshots`
   - current-state only
   - stores only still-running attached work
   - mutable
   - may disappear, complete, error, or be detached

3. live attached snapshots
   - current-state pin policy only
   - controls whether a running snapshot is still shown in current prompt state

Important consequence:

- a running snapshot may have started in turn `N`
- but if it is still running in turn `N+3`, it must not be copied into bundles `N+1`, `N+2`, `N+3`
- it is rendered only from current state at prompt assembly time

## When A Snapshot Becomes History

A snapshot from any async or grace-async attached action becomes bundle history only when it reaches a terminal outcome:

- `completed` -> append `completed result` to the bundle that owns the action
- `errored` / `timed_out` / `cancelled` -> append `error` to the bundle that owns the action

After that:

- remove it from current snapshots
- keep the terminal event in bundle history

This keeps terminal output visible as history after completion without preserving old running states.

## Stale Semantics

`stale` belongs to durable history entries, not to snapshots.

Recommended rule:

- `ActionEventEntry` carries an event-level `stale` field
- stale means: this historical result still exists as history, but it is no longer safe to treat its details as current

Examples:

- a newer `filesystem.read_range` on the same file supersedes an older one
- reusing the same terminal `pid` supersedes the older terminal result for that session

Prompt rule:

- if an event is `stale`, render its details as `(stale)`
- do not render the old body

This preserves the historical fact while allowing later compaction / cleanup.

## Bundle To Prompt Assembly

Prompt assembly should consume two data sources:

1. `TurnBundles`
2. `ActionSnapshots`

They must not be flattened into one merged local-history blob.

### Message Order

Recommended prompt order:

1. `system`
2. `developer` decision policy and available actions
3. `developer` stable context
4. compressed older bundles
5. recent raw bundles, ordered old -> new
6. `developer` current active state
7. `developer` return format

The policy/actions message is intentionally front-loaded because it changes less often than history or current state and therefore benefits prompt caching more.

### Rendering Recent Raw Bundles

For each recent bundle:

1. emit bundle user messages as `user`
2. emit bundle assistant reply
   - latest bundle: real `assistant`
   - older recent bundles: `developer` transcript form
3. emit bundle action events as a `developer` message immediately after that transcript

This keeps recent dialogue and recent action history mixed by turn, not split by category.

### Rendering Current Active State

Current active state must be built only from live state:

- focus task
- child status
- parse errors
- `ActionSnapshots`

Do not read old bundles to reconstruct current snapshots.

Do not show old snapshots from bundles.

Only render snapshots that satisfy all of:

- still running
- visibility = attached
- not cancelled by `<cancel>`

### Rendering Rule For Old Snapshots

There is no such thing as an old snapshot in prompt history.

If a snapshot is no longer current, it must take exactly one of these paths:

1. completed/error -> converted into a bundle event
2. detached while still running -> removed from prompt entirely, but may continue existing in runtime state
3. dropped by runtime -> removed from prompt entirely

Therefore:

- bundles never render `unfinished snapshot`
- current state never renders completed snapshot

## History Compression Model

Compression should operate on whole bundles, not individual messages.

The compression unit is:

- one or more oldest fully finalized bundles

A bundle is `finalized` when:

- its accepted assistant reply exists
- all user messages assigned to that turn are fixed
- the bundle is no longer the hot latest raw assistant example

Compression should preserve:

- durable deltas
- minimal system facts

Compression should drop:

- old raw `<working_memory>` bodies
- old user raw text
- old assistant raw reply / transcript
- obsolete snapshot displays
- stale read_range / terminal details
- redundant intermediate tool chatter

## Compressed Bundle Output

Compressed history should no longer keep prose summaries as its source of truth.

Instead, an old compressed bundle should keep only:

```text
Compressed turn bundle
- durable_deltas[]
- system_facts[]
```

Rendering may still use developer-style text, but the stored form should be structured.

Recommended render shape:

```text
## Compressed History (turn X)

Durable deltas:
- ...

System facts:
- ...
```

The full durable state must not be duplicated here. The latest materialized durable state belongs only in current active state.

### Schema Semantics

Each section has a narrow purpose. Compression must not invent new facts outside these buckets.

#### Objective

`Objective` is the durable intent that the compressed turns were collectively pursuing.

Rules:

- keep it short
- preserve the user's actual goal, not the assistant's local sub-plan wording
- if the objective changed inside the compressed window, keep only the latest still-valid objective

#### Assumptions

`Assumptions` records uncertain premises that may still matter later.

Each item must have:

- `assumption`
- `status`

Allowed `status` values:

- `active`: still being relied on
- `validated`: later evidence inside the compressed window confirmed it
- `invalidated`: later evidence inside the compressed window disproved it

Rules:

- only keep assumptions that materially affect later reasoning
- do not restate confirmed facts as assumptions
- if an assumption was invalidated and fully replaced, it may be omitted entirely unless the failure still matters

#### Decisions Accepted

`Decisions Accepted` records choices that were actually taken and should be treated as part of the execution path.

Each item must have:

- `decision`
- `basis`

Rules:

- include only choices that changed execution behavior
- `basis` should point to the reason or evidence, not narrate the whole discussion
- examples: "use TUI projection layer instead of runtime", "hard-cut old action protocol compatibility"

#### Decisions Rejected

`Decisions Rejected` records paths that were considered and explicitly not taken.

Each item must have:

- `decision`
- `reason`

Rules:

- only include rejected options that may otherwise be retried or reintroduced by mistake
- `reason` should explain why the option was rejected, not simply say "not chosen"
- examples: "do not render old snapshots from history", "do not keep multiple assistant raw replies"

#### Durable Outcomes

`Durable outcomes` is still the main place for system-compressed execution facts.

Rules:

- include task graph changes, accepted patches, stable tool findings, and durable failures that still constrain work
- do not include stale read bodies, obsolete terminal logs, or ephemeral in-progress state
- this section should be primarily system-produced, even if an LLM later helps rephrase it

#### Still-Relevant Facts Carried Forward

This section is for facts that are not exactly "outcomes" but still matter for future reasoning.

Examples:

- a file path currently being edited
- a protocol rule the agent must continue following
- a blocking API contract discovered earlier

Rules:

- only include facts that are still actionable now
- if a fact has become stale, move it to `Dropped as obsolete` instead

#### Dropped As Obsolete

`Dropped as obsolete` must explain both what was discarded and why.

Each item must have:

- `detail`
- `reason`

Allowed `reason` values:

- `superseded`
- `stale`
- `redundant`
- `completed`
- `low_signal`

Rules:

- this section exists to make loss explicit
- do not silently discard meaningful history
- if the reason is `superseded`, the replacement should already appear elsewhere in the compressed output or newer raw history

#### Open Threads

`Open threads` records unresolved items that should still influence future turns.

Examples:

- a pending design choice
- a validation step not yet run
- a bug hypothesis still under investigation

Rules:

- only include items that remain unresolved after the compressed window
- if something was resolved, it belongs in `Durable outcomes` or `Decisions Accepted/Rejected`, not here

## System vs LLM Compression Boundary

Compression should be split by trust boundary.

### System Compression

The system should compress anything that is already structured and mechanically reducible.

This includes:

- action results and errors
- stale / superseded markers
- read_range line retention and stale filtering
- terminal same-pid supersede rules
- task graph mutations
- current-vs-obsolete action facts

System compression should remain the source of truth for execution facts.

### LLM Compression

If LLM compression is introduced later, it should operate only over semantic durable-state inputs, not raw execution facts.

The preferred input is:

- durable deltas
- current durable state

The LLM must not be asked to summarize raw tool output, patch bodies, task graph diffs, or current snapshot state.

## Hot Window Policy

Recommended default:

- keep the latest accepted assistant reply raw
- keep a small number of recent bundles uncompressed
- compress only the oldest finalized prefix

Compression trigger should be based on prompt budget, not bundle count alone.

Example strategy:

- reserve budget for system + stable context + current active state + return format
- reserve budget for the latest raw assistant bundle
- when the remaining recent bundles exceed the soft limit, compress the oldest finalized bundles first

## Migration Notes

The migration should happen in this order:

1. introduce explicit `TurnBundle` storage beside current local context
2. move recent history rendering to consume bundles instead of merged action/message lists
3. keep snapshots out of bundle history from day one
4. add bundle-level compression after raw bundle storage is stable

Until compression exists, it is acceptable to:

- keep all bundles uncompressed
- still render only the latest assistant raw
- render older bundles in developer transcript form

That keeps the eventual compression seam clean.
