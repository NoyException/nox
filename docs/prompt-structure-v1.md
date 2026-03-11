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
2. `developer` stable context
3. turn history messages, ordered from older turns to newer turns
4. `developer` current active state
5. `developer` return format

## 1. System

The `system` message should contain only:

- runtime identity
- hard protocol constraints
- single-reply-envelope requirement
- history compression policy
- environment facts such as OS and default shell

It must not contain task-local volatile history or prompt-layout narration.

## 2. Developer Stable Context

The stable context message should contain structural information that is still useful even if it is not the freshest fact in the prompt.

Recommended contents:

- task tree
- focus task marker
- task summaries
- stable execution policy reminders

It should not dump action results, detached snapshots, or parse errors.

## 3. Turn History

Turn history must be rendered as separate message blocks instead of one merged local-context blob.

Turns are ordered from old to new.

Within each turn, message order must be:

1. user messages for that turn, if any
2. turn transcript
3. detached action calls for that turn
4. instant action results or errors for that turn

### 3.1 Turn Transcript

For the most recent accepted assistant turn:

- use a real `assistant` message
- content is the exact accepted reply envelope
- ignored tail must not be included

For all older assistant turns:

- use a `developer` message
- render only compressed transcript
- keep only `status.speech`
- do not keep old `<working_memory>`, `<status>`, `<next_wake>`, or `<close>` blocks
- prefer a compact single-line form such as `Assistant transcript: ...`

This makes the latest reply the only direct format example.

### 3.2 Detached Action Calls

Immediately after each turn transcript, render detached action calls for that same turn.

This keeps detached-action facts attached to the turn that produced them, instead of leaving them inside one large current-state dump.

For detached actions, the history block should record only the turn-local call/update event, not the full current render.

That means:

- show that the detached action was started, refreshed, or otherwise updated in that turn
- keep only a short summary; if the tool summary is multi-line, keep only its first line
- do not include the full detached display/output block here

History answers: what happened in that turn?

### 3.3 Instant Action Results And Errors

After detached action calls, render instant action results and errors for that same turn.

This section should only contain instant action results or errors.

Do not wrap detached action calls, instant action results, and instant action errors inside an extra parent heading such as `Action Updates`. The subsection titles are enough.

## 4. Developer Current Active State

After all turn history, add one short `developer` message for the authoritative current state.

Its purpose is not to replay history. Its purpose is to answer: what is still active now?

This block should be short in structure, but it may include full detached display blocks when they are still active now.

Recommended contents:

- current focus task id and summary
- current child status, if relevant
- current active detached action references
- current parse errors from the last output, if any

### 4.1 Current Active Action References

Do not render only bare `Action ID`s.

`A12` alone is not enough because the model cannot infer:

- what kind of action it is
- whether it is running, completed, or failed
- why it is still relevant now

Each current action reference should therefore include at least:

- action id
- kind or short action type
- current status

For detached actions, render them in two layers:

1. first line: compact current identity only
2. following indented block: current display/output

The first line should stop after the compact current identity. Do not pack long summaries onto that same line.

Recommended first-line format:

```text
- A18: terminal; status=`running`
```

Then, if the detached action is still active and has display text, render the display as an indented block immediately below it.

This block answers: what is still active now, and what does it currently show?

This block is the final authoritative state summary. If older turn history conflicts with it, prefer this block.

## 5. Developer Return Format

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
- moving detached action current renders into the final authoritative current state
- keeping detached action history entries short and event-oriented

## Implementation Notes

The implementation should eventually support explicit turn association for:

- accepted assistant replies
- user says that belong to the next reasoning turn
- action updates grouped by last updated turn

If historical data does not yet carry turn ids, the migration path should be:

1. start recording turn ids on new entries
2. use best-effort fallback for older entries
3. prefer correctness for newly recorded turns over perfect reconstruction of old ones
