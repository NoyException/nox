package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/action/actionlog"
	"github.com/nox/internal/nox/task"
)

func FormatActionEntryOneLine(e actionlog.Entry) string {
	ts := e.TS
	if ts.IsZero() {
		ts = time.Now()
	}
	tid := "-"
	if e.TaskID != 0 {
		tid = fmt.Sprintf("%d", e.TaskID)
	}
	aid := "-"
	if e.AgentID != 0 {
		aid = fmt.Sprintf("%d", e.AgentID)
	}
	msg := strings.TrimSpace(e.Text)
	if msg != "" {
		msg = " | " + msg
	}
	return fmt.Sprintf("%s  %-8s t=%s a=%s%s", ts.Format("15:04:05"), string(e.Kind), tid, aid, msg)
}

type ActionBuffer struct {
	mu    sync.RWMutex
	items []actionlog.Entry
	max   int
}

func NewActionBuffer(max int) *ActionBuffer {
	if max <= 0 {
		max = 200
	}
	return &ActionBuffer{max: max}
}

func (b *ActionBuffer) Append(entry actionlog.Entry) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = appendRing(b.items, entry, b.max)
}

func (b *ActionBuffer) Snapshot() []actionlog.Entry {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]actionlog.Entry, len(b.items))
	copy(out, b.items)
	return out
}

func matchesActionTask(e actionlog.Entry, selected task.TaskID) bool {
	return selected == 0 || e.TaskID == selected
}
