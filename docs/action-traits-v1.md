# Action Traits V1

This document defines the next action trait model for nox.

The goal is to stop overloading `instant` and `detached` with too many meanings.

Before this change, one label was carrying multiple concerns at once:

- how the action executes
- whether the action keeps a current-state attachment in the prompt
- whether the agent may explicitly detach that reference from current state later

Those concerns must be modeled independently.

## Design Goals

1. Keep execution semantics independent from prompt retention semantics.
2. Make current-state attachment an explicit action trait instead of an implied side effect of async execution.
3. Make detachability from current state an explicit action trait instead of assuming that every attached action may always be removed.
4. Leave room for future grace-before-async behavior without rewriting prompt assembly again.

## Three Orthogonal Axes

Each action kind should carry three independent traits:

1. execution mode
2. visibility
3. close policy

## 1. Execution Mode

Execution mode answers: how does this action run?

Recommended values:

- `inline`
  - execute inside the current action step
  - result is handled as part of the current turn

- `grace_async`
  - start with a short inline grace window
  - if it finishes inside the grace window, treat it like an inline completion
  - if it does not finish in time, promote it into async tracked execution

- `async`
  - start tracked execution immediately
  - later status/render/update happen outside the original action step

Execution mode is an execution-layer concern. It must not imply anything about prompt retention by itself.

When `execution mode = grace_async`, the action spec should also define an execution grace duration.

## 2. Visibility

Visibility answers: should this action keep a current-state attachment in the prompt?

Recommended values:

- `ephemeral`
  - the action may appear in turn-local history
  - it should not be kept as a current attached reference

- `attached`
  - the action may keep a current attached reference under current active state while runtime still tracks it

Visibility is a prompt/state-assembly concern. It must not imply how the action executes.

## 3. Close Policy

Close policy answers: may the agent explicitly cancel the attached running snapshot from Current Active State through `<cancel>`?

Recommended values:

- `not_closable`
  - ignore `<cancel>` for this action id
  - keep the snapshot pinned in current state until runtime drops it for its own reasons

- `manual`
  - agent may explicitly cancel it through `<cancel>`
  - cancelling requests teardown of the running tracked action; it does not delete history

- `auto`
  - runtime/agent may drop it automatically when it becomes obsolete
  - `<cancel>` may also be accepted if that fits the action family

Close policy is a retention-lifecycle concern. It must not imply execution mode or visibility.

## Default Mental Model

The three axes should be read together:

- execution mode: how it runs
- visibility: whether it stays attached in current state
- close policy: whether that attachment may be detached explicitly

This replaces the older, overloaded mental shortcut:

- detached = async + current attachment + detachability

That shortcut is incorrect because those are three separate decisions.

## Initial Defaults

The current migration should use these defaults:

- `session`
  - execution mode: `inline`
  - visibility: `ephemeral`
  - close policy: `manual`

- `say`
  - execution mode: `inline`
  - visibility: `ephemeral`
  - close policy: `manual`

- `stop`
  - execution mode: `inline`
  - visibility: `ephemeral`
  - close policy: `manual`

- `interrupt`
  - execution mode: `inline`
  - visibility: `ephemeral`
  - close policy: `manual`

- `apply_patch`
  - execution mode: `inline`
  - visibility: `ephemeral`
  - close policy: `manual`

- `filesystem`
  - execution mode: `grace_async`
  - execution grace: `500ms`
  - visibility: `attached`
  - close policy: `manual`

- `terminal`
  - execution mode: `grace_async`
  - execution grace: `5s`
  - visibility: `attached`
  - close policy: `manual`

These defaults keep current behavior stable while splitting the semantics cleanly.

## Future Grace-Async Rollout

`grace_async` is a first-class execution mode, but it does not need to be fully enabled for every action during the first migration.

The intended later use is:

- terminal
  - begin with an inline grace window
  - if still running after the grace window, promote to async tracked execution

Important: the grace window should not block the agent mailbox loop itself. It belongs in the dispatcher/runner layer, not as a long synchronous stall inside the actor loop.

## Prompt Assembly Rules

Prompt assembly should consume visibility and close policy, not execution mode.

That means:

- history rendering answers what happened in that turn
- current active state answers what remains attached now
- `<cancel>` should only target attached running snapshots whose action family supports cancellation
- cancelling must never delete the corresponding history event

Execution mode may affect event timing, but it should not decide by itself whether the action is rendered in current state.

For attached tracked work, current-state rendering should use snapshot semantics:

- snapshots represent still-running work only
- once the action reaches a terminal status, remove it from current snapshots
- terminal results or errors should move into normal result/error history instead

## Migration Notes

Phase 1 migration should:

1. add the three traits to action specs
2. carry them through action progress payloads and local snapshots
3. make `<cancel>` honor tracked-action cancellation semantics
4. make dispatcher route by execution mode instead of legacy lifecycle labels

Phase 1 does not require implementing full `grace_async` behavior yet.

## Naming Note

Some current structs and UI labels still use legacy names such as `DetachedActionSnapshot`.

That is acceptable during migration as long as behavior is driven by the new traits instead of by the old overloaded term.
