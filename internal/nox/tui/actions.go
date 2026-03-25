package tui

import (
	"sync"

	log "github.com/nox/internal/nox/action/log"
)

type ActionBuffer struct {
	mu    sync.RWMutex
	items []log.Entry
	max   int
}

func NewActionBuffer(max int) *ActionBuffer {
	if max <= 0 {
		max = 200
	}
	return &ActionBuffer{max: max}
}

func (b *ActionBuffer) Append(entry log.Entry) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = appendRing(b.items, entry, b.max)
}

func (b *ActionBuffer) Snapshot() []log.Entry {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]log.Entry, len(b.items))
	copy(out, b.items)
	return out
}
