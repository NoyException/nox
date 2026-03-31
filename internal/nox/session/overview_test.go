package session

import (
	"testing"

	"github.com/nox/internal/nox/llmreply"
)

func TestOverviewDisplayStatus_OnlyOverridesRunningSessions(t *testing.T) {
	g := NewGraph()
	_ = g.Add(&Session{ID: 1, Status: StatusPending, Summary: "pending"})
	_ = g.Add(&Session{ID: 2, Status: StatusFinished, Summary: "finished"})
	_ = g.Add(&Session{ID: 3, Status: StatusAborted, Summary: "aborted"})

	o := Overview{
		Graph: g,
		AgentStatuses: map[ID]llmreply.AgentStatus{
			1: {State: llmreply.StateIdle},
			2: {State: llmreply.StateRequestDecision},
			3: {State: llmreply.StateIdle},
		},
	}

	if got := o.DisplayStatus(1); got != "pending" {
		t.Fatalf("pending session display = %q, want pending", got)
	}
	if got := o.DisplayStatus(2); got != "finished" {
		t.Fatalf("finished session display = %q, want finished", got)
	}
	if got := o.DisplayStatus(3); got != "aborted" {
		t.Fatalf("aborted session display = %q, want aborted", got)
	}
}

func TestOverviewDisplayStatus_OverridesRunningWithAgentState(t *testing.T) {
	g := NewGraph()
	_ = g.Add(&Session{ID: 1, Status: StatusRunning, Summary: "idle child"})
	_ = g.Add(&Session{ID: 2, Status: StatusRunning, Summary: "decision child"})
	_ = g.Add(&Session{ID: 3, Status: StatusRunning, Summary: "working child"})

	o := Overview{
		Graph: g,
		AgentStatuses: map[ID]llmreply.AgentStatus{
			1: {State: llmreply.StateIdle},
			2: {State: llmreply.StateRequestDecision},
			3: {State: llmreply.StateWorking},
		},
	}

	if got := o.DisplayStatus(1); got != "idle" {
		t.Fatalf("idle override = %q, want idle", got)
	}
	if got := o.DisplayStatus(2); got != "request_decision" {
		t.Fatalf("request decision override = %q, want request_decision", got)
	}
	if got := o.DisplayStatus(3); got != "working" {
		t.Fatalf("working state should display working, got %q", got)
	}
}
