package agent

import "time"

// ClampWake follows AGENTS.md guidance: min 250ms, max 30s.
// d<=0 is clamped to 250ms rather than firing immediately.
func ClampWake(d time.Duration) time.Duration {
	if d <= 0 {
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
