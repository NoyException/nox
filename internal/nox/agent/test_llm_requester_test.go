package agent

import (
	"context"
	"sync"

	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type llmRequestCall struct {
	sid session.ID
	req session.LLMRequest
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

func (r *recordingLLMRequester) RequestLLM(_ context.Context, sid session.ID, req session.LLMRequest) error {
	call := llmRequestCall{sid: sid, req: req}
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

func assemblePromptMessages(overview *session.Overview, sid session.ID, req session.LLMRequest) []session.LLMMessage {
	if req.Prompt == nil {
		return nil
	}
	msgs, err := llmprompt.Assemble(overview, sid, *req.Prompt, llmreply.ProtocolXMLReply)
	if err != nil {
		panic(err)
	}
	return msgs
}
