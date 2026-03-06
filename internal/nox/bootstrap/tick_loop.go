package bootstrap

import (
	"context"
	"time"

	"github.com/nox/internal/nox/runtime"
)

type TickLoop struct {
	Stop func()
	Done <-chan struct{}
}

// StartTickLoop starts a background loop that calls rt.Tick at a fixed interval.
//
// It stops when ctx is done or Stop is called.
func StartTickLoop(ctx context.Context, rt *runtime.Runtime, interval time.Duration) TickLoop {
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	stopCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCtx.Done():
				return
			case <-ticker.C:
				_ = rt.Tick(stopCtx)
			}
		}
	}()
	return TickLoop{Stop: stop, Done: done}
}
