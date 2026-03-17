# Prompt Structure V1

This document defines the next prompt layout for MicroAgent LLM requests.

The goal is to reduce format drift, reduce history pollution, and make action facts stay attached to the turn that produced them.

## Design Goals

1. Keep hard protocol rules isolated in `system`.
2. Keep stable task context separate from volatile local state.
3. Present history as a turn-ordered causal chain instead of one merged `LocalContext`.
4. Keep the most recent accepted assistant reply as the single canonical format example.
5. Keep currently active action references visible near the end of the prompt, but avoid duplicating full old history.

## Top-Level Message Order

Each LLM request should use this message order:

1. `system`
2. `developer` decision policy and available actions
3. `developer` stable context
4. turn history messages, ordered from older turns to newer turns
5. `developer` current active state
6. `developer` return format

## 1. System

The `system` message should contain only:

- runtime identity
- hard protocol constraints
- single-reply-envelope requirement
- history compression policy
- environment facts such as OS and default shell

It must not contain task-local volatile history or prompt-layout narration.

## 2. Developer Policy And Available Actions

Place the reusable action-writing policy immediately after `system`.

Recommended contents:

- decision policy
- action block rules
- tracked action semantics
- available action descriptions and minimal examples

This section should stay as stable as possible across turns so upstream prompt caching has a better chance to hit.

## 3. Developer Stable Context

The stable context message should contain structural information that is still useful even if it is not the freshest fact in the prompt.

Recommended contents:

- task tree
- focus task marker
- task summaries
- stable execution policy reminders

It should not dump action results, detached snapshots, or parse errors.

## 4. Turn History

Turn history must be rendered as separate message blocks instead of one merged local-context blob.

Turns are ordered from old to new.

Within each turn, message order must be:

1. user messages for that turn, if any
2. turn transcript
3. action events for that turn, ordered by when they happened

### 4.1 Turn Transcript

For the most recent accepted assistant turn:

- use a real `assistant` message
- content is the exact accepted reply envelope
- ignored tail must not be included

For all older assistant turns:

- use a `developer` message
- render only compressed transcript
- keep only `status.speech`
- do not keep old `<working_memory>`, `<status>`, `<next_wake>`, or `<cancel>` blocks
- prefer a compact single-line form such as `Assistant transcript: ...`

This makes the latest reply the only direct format example.

### 4.2 Action Events

Immediately after each turn transcript, render action events for that same turn.

This keeps tool/runtime facts attached to the turn that produced them, instead of leaving them inside one large current-state dump.

Action events are mixed together in one time-ordered list. Do not split them into subsection titles such as `Tracked Action Calls`, `Instant Action Results`, or `Instant Action Errors`.

Each event line must explicitly identify its kind:

- unfinished snapshot
- completed result
- error

For snapshots:

- do not store them as normal history entries
- render them only from the current running snapshot set when assembling the current-state block
- they represent still-in-progress work only

For results and errors:

- they are ordered by when that result or error arrived
- they should use the same display style as snapshots when display text exists
- completed terminal output should remain visible as a rendered block; do not collapse it into summary-only form

History answers: what happened in that turn, in the order it happened?

## 5. Developer Current Active State

After all turn history, add one short `developer` message for the authoritative current state.

Its purpose is not to replay history. Its purpose is to answer: what is still active now?

This block should be short in structure, but it may include full action snapshot display blocks when they are still active now.

Recommended contents:

- current focus task id and summary
- current child status, if relevant
- current active action snapshots
- current parse errors from the last output, if any

### 5.1 Current Active Snapshots

Do not render only bare `Action ID`s.

`A12` alone is not enough because the model cannot infer:

- what kind of action it is
- whether it is running, completed, or failed
- why it is still relevant now

Each current action reference should therefore include at least:

- action id
- kind or short action type
- current status

For active snapshots, render them in two layers:

1. first line: compact current identity only
2. following indented block: current display/output

The first line should stop after the compact current identity. Do not pack long summaries onto that same line.

Recommended first-line format:

```text
- A18: terminal; status=`running`
```

Then, if the snapshot has display text, render the display as an indented block immediately below it.

This block answers: what is still active now, and what does it currently show?

Only attached actions should display `A{id}`. If an action event or result is not attached, render it without an action id prefix.

`<cancel>` only targets a currently running attached snapshot from this current-state block. It requests cancellation of that tracked action and does not delete the corresponding history entry.

This block is the final authoritative state summary. If older turn history conflicts with it, prefer this block.

## 6. Developer Return Format

Keep the return-format message last.

It should remain short, rigid, and focused on output syntax:

- exactly one reply envelope
- exact block order
- action block syntax
- no extra prose outside protocol blocks

Do not mix large amounts of history explanation into this message.

## Why This Replaces Old LocalContext Rendering

The old merged `LocalContext` layout had two problems:

1. It mixed data from different turns into one block.
2. Even with labels like `[just updated]`, earlier prompt position still made fresh facts easier to misread as old background.

The new layout fixes this by:

- attaching action facts to the turn that produced them
- keeping the latest assistant reply as the only raw assistant example
- moving active snapshot renders into the final authoritative current state
- keeping history entries event-ordered instead of category-grouped

## Implementation Notes

The implementation should eventually support explicit turn association for:

- accepted assistant replies
- user says that belong to the next reasoning turn
- action updates grouped by last updated turn

If historical data does not yet carry turn ids, the migration path should be:

1. start recording turn ids on new entries
2. use best-effort fallback for older entries
3. prefer correctness for newly recorded turns over perfect reconstruction of old ones
