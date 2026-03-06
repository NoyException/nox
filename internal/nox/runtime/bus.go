package runtime

import (
	"sync"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
)

type EventBus struct {
	mu          sync.RWMutex
	subscribers map[agent.AgentID]chan<- event.Event
}

func NewEventBus() *EventBus {
	return &EventBus{subscribers: map[agent.AgentID]chan<- event.Event{}}
}

func (b *EventBus) Register(a agent.AgentID, mb chan<- event.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subscribers[a] = mb
}

func (b *EventBus) Unregister(a agent.AgentID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.subscribers, a)
}

func (b *EventBus) Deliver(a agent.AgentID, evt event.Event) {
	b.mu.RLock()
	mb := b.subscribers[a]
	b.mu.RUnlock()
	if mb == nil {
		return
	}
	select {
	case mb <- evt:
	default:
		// best-effort for skeleton; production would have backpressure handling.
	}
}
