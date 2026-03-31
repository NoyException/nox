# Runtime Refactor Plan

## Background

`internal/nox/runtime/runtime.go` currently mixes:

- runtime construction and shutdown
- session graph mutation
- HACP control operations
- agent lifecycle management
- approval handling
- persistence and replay
- event subscriptions and diagnostics

The issue is no longer just file length. The file now hides several distinct dependency boundaries.

## Goals

- reduce `runtime.go` to a thin runtime-kernel entry file
- keep runtime behavior unchanged during phase one
- avoid new aggregate dependency bags
- prepare later extraction of infrastructure concerns out of `runtime`

## Phase 1: Same-Package File Split

Constraint: no behavior changes, no cross-package moves, no API redesign.

Target files:

- `runtime_new.go`
  - `Config`, `Deps`, `New`, `NewWithConfig`
- `runtime_exit.go`
  - gate helpers, close helpers, safe/force exit flow
- `runtime_overview.go`
  - overview and session ordering helpers
- `runtime_session_graph.go`
  - create/patch/delete and child-session graph mutations
- `runtime_agent_lifecycle.go`
  - spawn/recover/live-agent helpers
- `runtime_control.go`
  - say/continue/stop/interrupt/check/compress control operations

Acceptance:

- behavior stays unchanged
- tests keep passing
- each new file has a coherent responsibility boundary

## Phase 2: Move Infrastructure Out Of `runtime`

1. Move replay/restore helpers into `internal/nox/state`
2. Move session persistence-record assembly into `internal/nox/persist`
3. Move session-order helpers into `internal/nox/session`

## Phase 3: Re-evaluate Approval Boundary

After phase 1 and 2, reassess whether approval logic should stay in `runtime` or move into a dedicated collaborator package. Do this only if the resulting boundary is cleaner than the interface cost.

## Lowest-Risk Execution Order

1. constructor and overview helpers
2. exit helpers
3. session graph mutation helpers
4. agent lifecycle helpers
5. control helpers
6. approval, persistence, replay, and event-subscription split if still needed

## Risks

- hidden coupling through shared `Runtime` fields
- import churn widening dependencies accidentally
- tests relying on package-local helpers with implicit file coupling

## Mitigations

- only move code within the same package in phase 1
- do not rename exported methods in phase 1
- run `gofmt` and runtime-focused tests immediately after the split
