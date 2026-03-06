// Package agent implements the micro-agent loop used by the runtime.
//
// Blocking contract:
//   - Agents have three independent blocking sources:
//     1. status blocking: triggered by LLM status `idle` or `request_parent_decision`
//     2. approval blocking: triggered when planned actions require direct user approval
//     3. in-flight LLM blocking: triggered when an LLM request has been issued and no response has arrived yet
//   - Effective blocking is `statusBlocked || approvalBlocked || llmInFlight`.
//   - `SAY` only clears status blocking.
//   - `APPROVE` / `REJECT` (delivered as approval or permission result events) only clear approval blocking.
//   - `LLMResultReady` only clears in-flight LLM blocking.
//   - The expensive LLM loop may resume only after all active blocking sources are cleared.
//
// Wake / preempt contract:
//   - `next_wake` is owned by the agent loop, not the scheduler.
//   - When the agent becomes blocked, the wake timer is paused and its remaining delay is preserved.
//   - While blocked, wall-clock time does not consume that preserved delay.
//   - Any preempt request must clamp wake delay to min(current remaining delay, 250ms).
//   - If the agent is blocked, the clamp updates the paused remaining delay only; the timer restarts after all blocking clears.
//   - If the agent is not blocked, the active timer is clamped immediately.
package agent
