package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nox/internal/nox/llmreply"
	"go.uber.org/zap"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/task"
)

// runLLMForAgentAction executes a single LLM request initiated by an agent.
//
// Ownership model (post-refactor):
//   - Agent decides *when* to call LLM and emits action.LLMRequestAction.
//   - Runtime renders messages (PromptSystem), executes the call, audits via events,
//     and delivers event.TypeLLMResultReady back to the agent.
func (r *Runtime) runLLMForAgentAction(ctx context.Context, aid agent.AgentID, tid task.TaskID, act llmreply.Action) error {
	if act.Kind != llmreply.KindLLM || act.LLM == nil {
		return fmt.Errorf("action is not an llm request")
	}
	a := act.LLM

	// Messages are assembled by the agent loop directly from overviewProvider + LocalContext.
	var (
		msgs    []llm.Message
		msgRaws []json.RawMessage
		meta    map[string]any
		ok      bool
	)

	if len(a.Messages) == 0 {
		// Agent loop owns wake timing; if messages are empty we simply drop this attempt.
		zap.L().Warn("LLM action has no messages; skip request", zap.Uint64("agent_id", uint64(aid)))
		return nil
	}

	msgs = make([]llm.Message, 0, len(a.Messages))
	for _, m := range a.Messages {
		if strings.TrimSpace(m.Role) == "" {
			continue
		}
		msgs = append(msgs, llm.Message{Role: m.Role, Content: m.Content})
	}
	meta = map[string]any{"task_id": uint64(tid), "agent_id": uint64(aid)}
	ok = len(msgs) != 0

	if !ok || len(msgs) == 0 {
		// Agent loop owns wake timing; if messages are still empty we simply drop this attempt.
		return nil
	}

	prov := r.llmDefaultProv
	if strings.TrimSpace(a.Provider) != "" {
		prov = llm.Provider(strings.TrimSpace(a.Provider))
	}
	model := r.llmDefaultModel
	if strings.TrimSpace(a.Model) != "" {
		model = strings.TrimSpace(a.Model)
	}

	requestID := strings.TrimSpace(a.RequestID)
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
			return nil
		}
		_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: "replay: missing llm_responded"})
		return nil
	}

	client, ok := r.llms.Get(prov)
	if !ok {
		_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: "unknown provider"})
		return nil
	}

	// Merge metadata from action + prompt system.
	metadata := map[string]any{}
	for k, v := range meta {
		metadata[k] = v
	}
	for k, v := range a.Metadata {
		metadata[k] = v
	}

	timeout, hasTimeout := llmRequestTimeout(prov, a.TimeoutMS)
	ctxLLM, cancel := llmRequestContext(ctx, timeout, hasTimeout)
	defer cancel()

	_, _ = r.emit(ctx, event.TypeLLMRequested, "runtime", &tid, &aid, event.LLMRequestedPayload{
		RequestID:   requestID,
		Provider:    string(prov),
		Model:       model,
		Stream:      a.Stream,
		Messages:    msgRaws,
		Temperature: a.Temperature,
		TopP:        a.TopP,
		MaxTokens:   a.MaxTokens,
		Metadata:    metadata,
	})

	llmReq := llm.Request{ID: requestID, Provider: prov, Model: model, Stream: a.Stream, Messages: msgs, Temperature: a.Temperature, TopP: a.TopP, MaxTokens: a.MaxTokens, Metadata: metadata, Timeout: timeout}

	if !a.Stream {
		res, err := client.Complete(ctxLLM, llmReq)
		if err != nil {
			_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: err.Error()})
			return nil
		}
		_, _ = r.emit(ctx, event.TypeLLMResponded, "runtime", &tid, &aid, event.LLMRespondedPayload{RequestID: requestID, Provider: string(prov), Model: res.Model, Text: res.Text, FinishReason: res.FinishReason, PromptTokens: res.Usage.PromptTokens, OutputTokens: res.Usage.OutputTokens, TotalTokens: res.Usage.TotalTokens, Raw: res.Raw})
		r.bus.Deliver(aid, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: requestID, Text: res.Text})})
		return nil
	}

	st, err := client.Stream(ctxLLM, llmReq)
	if err != nil {
		_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: err.Error()})
		return nil
	}
	defer func() { _ = st.Close() }()

	var sb strings.Builder
	idx := 0
	for {
		d, err := st.Recv(ctxLLM)
		if err != nil {
			if err == io.EOF {
				break
			}
			_, _ = r.emit(ctx, event.TypeLLMFailed, "runtime", &tid, &aid, event.LLMFailedPayload{RequestID: requestID, Provider: string(prov), Model: model, Reason: err.Error()})
			return nil
		}
		if d.Text == "" {
			continue
		}
		sb.WriteString(d.Text)
		_, _ = r.emit(ctx, event.TypeLLMDelta, "runtime", &tid, &aid, event.LLMDeltaPayload{RequestID: requestID, Index: idx, Delta: d.Text})
		idx++
	}

	text := sb.String()
	_, _ = r.emit(ctx, event.TypeLLMResponded, "runtime", &tid, &aid, event.LLMRespondedPayload{RequestID: requestID, Provider: string(prov), Model: model, Text: text})
	r.bus.Deliver(aid, event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{RequestID: requestID, Text: text})})
	return nil
}

func llmRequestTimeout(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderHuman {
		return 0, false
	}
	return 30 * time.Second, true
}

func llmRequestContext(ctx context.Context, timeout time.Duration, hasTimeout bool) (context.Context, context.CancelFunc) {
	if hasTimeout {
		return context.WithTimeout(ctx, timeout)
	}
	return context.WithCancel(ctx)
}
