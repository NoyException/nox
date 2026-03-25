package agent

import (
	"context"
	"sync"

	"github.com/nox/internal/nox/session"
)

type llmRequestCall struct {
	aid AgentID
	sid session.ID
	req LLMRequest
}

type recordingLLMRequester struct {
	mu    sync.Mutex
	calls []llmRequestCall
	ch    chan llmRequestCall
}

func newRecordingLLMRequester(buffer int) *recordingLLMRequester {
	if buffer <= 0 {
		buffer = 1
	}
	return &recordingLLMRequester{ch: make(chan llmRequestCall, buffer)}
}

func (r *recordingLLMRequester) RequestLLM(_ context.Context, aid AgentID, sid session.ID, req LLMRequest) error {
	call := llmRequestCall{aid: aid, sid: sid, req: req}
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
	select {
	case r.ch <- call:
	default:
	}
	return nil
}

func (r *recordingLLMRequester) Calls() []llmRequestCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]llmRequestCall, len(r.calls))
	copy(out, r.calls)
	return out
}
