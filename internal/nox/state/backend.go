package state

import (
	"fmt"
	"sync"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
	"github.com/nox/internal/nox/store"
)

type Backend struct {
	mu    sync.Mutex
	seq   event.Seq
	log   *event.Writer
	store *store.MemStore
	pers  *persist.SessionStore
}

func New(log *event.Writer, mem *store.MemStore, pers *persist.SessionStore) *Backend {
	return &Backend{log: log, store: mem, pers: pers}
}

func (b *Backend) SetStore(mem *store.MemStore) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.store = mem
}

func (b *Backend) SetSeq(seq event.Seq) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq = seq
}

func (b *Backend) Seq() event.Seq {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

func (b *Backend) Emit(typ, actor string, sid *session.ID, agentID *agent.AgentID, payload any) (event.Event, error) {
	b.mu.Lock()
	b.seq++
	seq := b.seq
	log := b.log
	mem := b.store
	b.mu.Unlock()

	var tid *uint64
	if sid != nil {
		v := uint64(*sid)
		tid = &v
	}
	var aid *uint64
	if agentID != nil {
		v := uint64(*agentID)
		aid = &v
	}

	evt := event.Event{
		Seq:       seq,
		ID:        fmt.Sprintf("%d", seq),
		TS:        time.Now(),
		Type:      typ,
		Actor:     actor,
		SessionID: tid,
		AgentID:   aid,
		Payload:   event.MustMarshalPayload(payload),
	}
	writeGlobal := tid == nil
	if b.pers == nil || !b.pers.SplitMainLogBySession() {
		writeGlobal = true
	}
	if writeGlobal {
		if err := log.Append(evt); err != nil {
			return event.Event{}, err
		}
		if err := log.Flush(); err != nil {
			return event.Event{}, err
		}
	}
	if b.pers != nil {
		if err := b.pers.AppendEvent(evt); err != nil {
			return event.Event{}, err
		}
	}
	if err := mem.Apply(evt); err != nil {
		return event.Event{}, err
	}
	return evt, nil
}

func (b *Backend) Flush() error {
	b.mu.Lock()
	log := b.log
	b.mu.Unlock()
	return log.Flush()
}

func (b *Backend) Close() error {
	b.mu.Lock()
	log := b.log
	b.mu.Unlock()
	return log.Close()
}
