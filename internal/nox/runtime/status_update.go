package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

// deliverChildStatusUpdateToAgent collects the current task's children statuses and
// delivers them into the agent mailbox as a status_updated event.
//
// This is intentionally an in-memory coordination event: it updates agent.LocalContext
// so prompt building can include fresh child status without using SAY.
func (r *Runtime) deliverChildStatusUpdateToAgent(ctx context.Context, aid agent.AgentID, tid task.TaskID) {
	_ = ctx
	if r == nil {
		return
	}

	childStatus := map[string]llmreply.Status{}
	var lines []string
	if t, ok := r.store.Graph.Get(tid); ok {
		for _, cid := range t.Children {
			ct, _ := r.store.Graph.Get(cid)
			st := llmreply.StateWorking
			sum := ""
			if ct != nil {
				sum = strings.TrimSpace(ct.Summary)
				if ct.Status == task.StatusPending {
					st = llmreply.StateIdle
				}
			}
			childStatus[fmt.Sprintf("%d", cid)] = llmreply.Status{State: st, Summary: sum}
			if strings.TrimSpace(sum) != "" {
				lines = append(lines, fmt.Sprintf("child %d: %s (%s)", cid, st, sum))
			} else {
				lines = append(lines, fmt.Sprintf("child %d: %s", cid, st))
			}
		}
	}

	_ = lines
	pl := event.StatusUpdatedPayload{ChildStatus: childStatus}
	r.bus.Deliver(aid, event.Event{Type: event.TypeStatusUpdated, Payload: event.MustMarshalPayload(pl)})
}
