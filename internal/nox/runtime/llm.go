package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/task"
)

// RequestLLM executes a single LLM request initiated by an agent.
// It is intentionally outside the Action system.
func (r *Runtime) RequestLLM(ctx context.Context, aid agent.AgentID, tid task.TaskID, req agent.LLMRequest) error {
	go r.requestLLMAsync(ctx, aid, tid, req)
	return nil
}

func (r *Runtime) requestLLMAsync(ctx context.Context, aid agent.AgentID, tid task.TaskID, req agent.LLMRequest) {
	// Messages are assembled by the agent loop directly from overviewProvider + LocalContext.
	var (
		msgs    []llm.Message
		msgRaws []json.RawMessage
	)

	if len(req.Messages) == 0 {
		// Agent loop owns wake timing; if messages are empty we simply drop this attempt.
		zap.L().Warn("LLM action has no messages; skip request", zap.Uint64("agent_id", uint64(aid)))
		return
	}

	msgs = make([]llm.Message, 0, len(req.Messages))
	for _, m := range req.Messages {
		if strings.TrimSpace(m.Role) == "" {
			continue
		}
		msgs = append(msgs, llm.Message{Role: m.Role, Content: m.Content})
	}
	if len(msgs) == 0 {
		// Agent loop owns wake timing; if messages are still empty we simply drop this attempt.
		return
	}

	prov := r.llmDefaultProv
	model := r.llmDefaultModel
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		requestID = fmt.Sprintf("%d:%d:%d", tid, aid, time.Now().UnixNano())
	}

	// Convert to audit-friendly raws.
	msgRaws = make([]json.RawMessage, 0, len(msgs))
	for _, m := range msgs {
		b, _ := json.Marshal(map[string]any{"role": m.Role, "content": m.Content})
		msgRaws = append(msgRaws, b)
	}

	// Replay mode.
	if r.replayNoLLM {
		if rec, ok := r.llmReplay[requestID]; ok {
			r.bus.Deliver(aid, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: requestID, Text: rec.Text})})
			return
		}
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: "replay: missing llm_responded"}
		_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(payload)})
		return
	}

	client, ok := r.llms.Get(prov)
	if !ok {
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: "unknown provider"}
		_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(payload)})
		return
	}

	// Merge metadata from action + prompt system.
	metadata := map[string]any{"task_id": uint64(tid), "agent_id": uint64(aid)}

	requestTimeout, _ := llmRequestTimeout(prov, 0)
	contextTimeout, hasContextTimeout := llmContextTimeout(prov, 0)
	ctxLLM, cancel := llmRequestContext(ctx, contextTimeout, hasContextTimeout)
	defer cancel()

	_, _ = r.emit(ctx, event.TypeLLMRequested, "runtime", &tid, &aid, event.LLMRequestedPayload{
		RequestID: requestID,
		Provider:  string(prov),
		Model:     model,
		Stream:    false,
		Messages:  msgRaws,
		Metadata:  metadata,
	})

	llmReq := llm.Request{
		ID:          requestID,
		Provider:    prov,
		Model:       model,
		Stream:      false,
		Messages:    msgs,
		Temperature: 0,
		Metadata:    metadata,
		Timeout:     requestTimeout,
	}

	res, err := client.Complete(ctxLLM, llmReq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			from := ""
			if t, ok := r.store.Graph.Get(tid); ok && t != nil {
				from = string(t.Status)
			}
			if from != string(task.StatusAborted) {
				_, _ = r.emit(ctx, event.TypeTaskStatusChanged, "runtime", &tid, &aid, event.TaskStatusChangedPayload{
					From: from,
					To:   string(task.StatusAborted),
				})
			}
		}
		payload := event.LLMFailedPayload{
			RequestID: requestID,
			Provider:  string(prov),
			Model:     model,
			Reason:    err.Error(),
			Retryable: errors.Is(err, context.DeadlineExceeded),
		}
		_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeLLMFailed, Payload: event.MustMarshalPayload(payload)})
		return
	}
	_, _ = r.emit(ctx, event.TypeLLMResponded, "runtime", &tid, &aid, event.LLMRespondedPayload{RequestID: requestID, Provider: string(prov), Model: res.Model, Text: res.Text, FinishReason: res.FinishReason, PromptTokens: res.Usage.PromptTokens, OutputTokens: res.Usage.OutputTokens, TotalTokens: res.Usage.TotalTokens, Raw: res.Raw})
	r.bus.Deliver(aid, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: requestID, Text: res.Text})})
}

func llmRequestTimeout(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderHuman {
		return 0, false
	}
	return 2 * time.Minute, true
}

func LLMRequestTimeout(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	return llmRequestTimeout(prov, timeoutMS)
}

func llmContextTimeout(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderHuman {
		return 0, false
	}
	return 10 * time.Minute, true
}

func LLMContextTimeout(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	return llmContextTimeout(prov, timeoutMS)
}

func llmRequestContext(ctx context.Context, timeout time.Duration, hasTimeout bool) (context.Context, context.CancelFunc) {
	if hasTimeout {
		return context.WithTimeout(ctx, timeout)
	}
	return context.WithCancel(ctx)
}

func LLMRequestContext(ctx context.Context, timeout time.Duration, hasTimeout bool) (context.Context, context.CancelFunc) {
	return llmRequestContext(ctx, timeout, hasTimeout)
}
