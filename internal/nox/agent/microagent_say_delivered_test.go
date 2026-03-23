package agent

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestAgent_SayDelivered_EmittedWhenPendingUserMessageEntersLLMRequest(t *testing.T) {
	requester := newRecordingLLMRequester(4)
	provider := &recordingOverviewProvider{
		overview: &task.Overview{
			Graph:         task.NewGraph(),
			AgentStatuses: map[task.TaskID]llmreply.Status{},
		},
	}
	_ = provider.overview.Graph.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "t"})

	a := NewAgentWithTools(1, 1, provider, requester)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.Run(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{
		Type:    event.TypeSayRequested,
		Payload: event.MustMarshalPayload(event.SayRequestedPayload{Message: "hello pending"}),
	}

	select {
	case call := <-requester.ch:
		if len(call.req.Messages) == 0 {
			t.Fatalf("expected llm request messages, got %+v", call.req)
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("expected llm request")
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if provider.hasDelivered("hello pending") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected delivered message to be published when request was built, got %#v", provider.delivered)
}

type recordingOverviewProvider struct {
	overview  *task.Overview
	delivered []string
}

func (p *recordingOverviewProvider) Overview() *task.Overview {
	if p.overview == nil {
		p.overview = &task.Overview{Graph: task.NewGraph(), AgentStatuses: map[task.TaskID]llmreply.Status{}}
	}
	return p.overview
}

func (p *recordingOverviewProvider) UpdateAgentStatus(tid task.TaskID, status llmreply.Status, _ bool) error {
	overview := p.Overview()
	if overview.AgentStatuses == nil {
		overview.AgentStatuses = map[task.TaskID]llmreply.Status{}
	}
	overview.AgentStatuses[tid] = status
	return nil
}

func (p *recordingOverviewProvider) EmitSayDelivered(_ task.TaskID, message string) error {
	p.delivered = append(p.delivered, message)
	return nil
}

func (p *recordingOverviewProvider) EmitContinueDelivered(_ task.TaskID) error {
	p.delivered = append(p.delivered, "__continue__")
	return nil
}

func (p *recordingOverviewProvider) deliveredCount(message string) int {
	count := 0
	for _, item := range p.delivered {
		if item == message {
			count++
		}
	}
	return count
}

func (p *recordingOverviewProvider) continueDeliveredCount() int {
	return p.deliveredCount("__continue__")
}

func (p *recordingOverviewProvider) hasDelivered(message string) bool {
	for _, item := range p.delivered {
		if item == message {
			return true
		}
	}
	return false
}
