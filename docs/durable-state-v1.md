# Durable State V1

This document defines the durable semantic state carried by a MicroAgent across turns.

The goal is to separate:

- ephemeral scratch reasoning for the current turn
- durable semantic commitments that should survive history compression

## Core Principle

Transient reply text is ephemeral scratchpad only.

Long-lived semantic state is maintained through explicit `durable` actions and materialized into one authoritative `Current Durable State`.

## Current Durable State

Recommended shape:

```text
Current Durable State
- objective
- assumptions[]
- decisions[]
- open_threads[]
```

### Objective

Single current durable objective string.

### Assumptions

Each assumption has:

- `id`
- `status`: `active | validated | invalidated`
- `text`
- `note` (optional)

System-generated ids look like `ASM-12`.

### Decisions

Each decision has:

- `id`
- `status`: `accepted | rejected`
- `text`
- `basis` for accepted decisions
- `reason` for rejected decisions

System-generated ids look like `DEC-12`.

Retracted decisions are removed from current durable state. Their retraction remains visible in history as a durable delta.

### Open Threads

Each thread has:

- `id`
- `text`

System-generated ids look like `THR-12`.

Resolved or dropped threads are removed from current durable state. Their resolution/drop remains visible in history as a durable delta.

## Durable Action Family

The action kind is `durable`.

Each action performs exactly one typed durable update.

Recommended shape:

```text
```durable
method: accept_decision
text: keep current state after recent history
basis: reduces stale-history confusion
```
```

Supported methods:

- `set_objective`
- `add_assumption`
- `validate_assumption`
- `invalidate_assumption`
- `accept_decision`
- `reject_decision`
- `retract_decision`
- `add_thread`
- `resolve_thread`
- `drop_thread`

### Create Methods

These methods create a new durable entry:

- `add_assumption`
- `accept_decision`
- `reject_decision`
- `add_thread`

The LLM must not invent ids for these methods.

The runtime assigns canonical ids and returns them in the action result payload.

### Reference Methods

These methods operate on an existing entry and must reference a system-issued id from `Current Durable State`:

- `validate_assumption`
- `invalidate_assumption`
- `retract_decision`
- `resolve_thread`
- `drop_thread`

## Method Schemas

### set_objective

```text
```durable
method: set_objective
objective: stabilize SAY delivery timing in the TUI
```
```

### add_assumption

```text
```durable
method: add_assumption
text: status_updated is emitted before agent_spoke for the same reply
```
```

### validate_assumption

```text
```durable
method: validate_assumption
assumption_id: ASM-12
```
```

### invalidate_assumption

```text
```durable
method: invalidate_assumption
assumption_id: ASM-12
reason: runtime ordering differs in replay
```
```

### accept_decision

```text
```durable
method: accept_decision
text: keep SAY pending logic in projection instead of runtime
basis: avoids changing runtime delivery semantics
```
```

### reject_decision

```text
```durable
method: reject_decision
text: keep old snapshots in history
reason: obsolete running state pollutes prompt
```
```

### retract_decision

```text
```durable
method: retract_decision
decision_id: DEC-7
reason: user changed requirement
```
```

### add_thread

```text
```durable
method: add_thread
text: run focused regression tests after the patch is stable
```
```

### resolve_thread

```text
```durable
method: resolve_thread
thread_id: THR-3
resolution: focused regression tests passed
```
```

### drop_thread

```text
```durable
method: drop_thread
thread_id: THR-3
reason: superseded by the narrower patch path
```
```

## Durable Delta

A durable delta is the structured history record of one accepted durable action.

Recommended shape:

```text
Durable delta
- turn
- seq
- summary
- update
```

Rules:

- history stores durable deltas, not full durable snapshots
- current prompt renders only the latest materialized durable state
- old history must not duplicate current durable state

## Prompt Policy

Prompt assembly should render:

1. `Current Durable State` in current active state
2. recent durable deltas in recent turn history
3. compressed old bundles as:
   - durable deltas
   - minimal system facts

Prompt assembly should not render:

- old full durable snapshots
- old `working_memory` as semantic checkpoint

## Compression Policy

When a bundle becomes old enough to compress:

- delete user raw text
- delete assistant raw reply / transcript
- delete raw action result bodies
- keep:
  - durable deltas
  - system facts

This keeps compressed history auditable without duplicating the latest durable state.
