package agent

import "time"

// ClampWake follows AGENTS.md guidance: min 250ms, max 30s for ordinary delayed wakes.
// An explicit zero duration is allowed to mean "run immediately".
func ClampWake(d time.Duration) time.Duration {
	if d == 0 {
		return 0
	}
	if d < 0 {
		return 250 * time.Millisecond
	}
	if d < 250*time.Millisecond {
		return 250 * time.Millisecond
	}
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}
