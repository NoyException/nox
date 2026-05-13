package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

// RequestLLM executes a single LLM request initiated by an agent.
// It is intentionally outside the Action system.
func (r *Runtime) RequestLLM(ctx context.Context, sid session.ID, req session.LLMRequest) error {
	aid, ok := r.agentIDForSession(sid)
	if !ok {
		return fmt.Errorf("runtime: no live agent bound to session %d", sid)
	}
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		requestID = fmt.Sprintf("%d:%d:%d", sid, aid, time.Now().UnixNano())
		req.RequestID = requestID
	}
	ctxReq, cancel := context.WithCancel(ctx)
	r.registerLLMRequest(sid, requestID, cancel)
	go r.requestLLMAsync(ctxReq, aid, sid, req)
	return nil
}

func (r *Runtime) requestLLMAsync(ctx context.Context, aid agent.AgentID, sid session.ID, req session.LLMRequest) {
	var (
		assembled        []session.LLMMessage
		canonicalMsgs    []session.LLMMessage
		materialized     llm.MaterializationResult
		msgs             []llm.Message
		msgRaws          []json.RawMessage
		canonicalMsgRaws []json.RawMessage
	)

	providerName, providerType, model := r.llmConfigForSession(sid)
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		requestID = fmt.Sprintf("%d:%d:%d", sid, aid, time.Now().UnixNano())
	}
	defer r.unregisterLLMRequest(sid, requestID)

	client, ok := r.llms.Get(providerName)
	if !ok {
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: providerName, Model: model, Reason: "unknown provider: " + providerName}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}
	providerType = client.ProviderType()
	providerCfg, ok := r.llms.Info(providerName)
	if !ok {
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: providerName, Model: model, Reason: "missing provider config: " + providerName}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}
	replyProtocol, mapErr := providerCfg.Protocol.ReplyProtocol()
	if mapErr != nil {
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: providerName, Model: model, Reason: mapErr.Error()}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}

	// Replay mode.
	if r.replayNoLLM {
		if rec, ok := r.llmReplay[requestID]; ok {
			text := strings.TrimSpace(strings.ReplaceAll(rec.Text, "\r\n", "\n"))
			parsedReply := llmreply.ParseLLMReply(replyProtocol, text)
			_ = r.emitAndDeliver(ctx, aid, event.TypeLLMResultReady, "runtime", sid, event.LLMResultReadyPayload{
				RequestID: requestID,
				Provider:  providerName,
				Model:     model,
				Text:      acceptedReplyText(replyProtocol, text, parsedReply),
				Reply:     parsedReply,
			})
			return
		}
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: providerName, Model: model, Reason: "replay: missing llm_responded"}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}

	if req.Prompt == nil {
		zap.L().Warn("LLM action has no prompt request; skip request", zap.Uint64("agent_id", uint64(aid)))
		return
	}
	assembled, assembleErr := llmprompt.Assemble(r.Overview(), sid, *req.Prompt, replyProtocol)
	if assembleErr != nil {
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: providerName, Model: model, Reason: assembleErr.Error()}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}
	if len(assembled) == 0 {
		zap.L().Warn("LLM action has no messages; skip request", zap.Uint64("agent_id", uint64(aid)))
		return
	}
	msgs = make([]llm.Message, 0, len(assembled))
	for _, m := range assembled {
		if !m.HasUsableContent() {
			continue
		}
		canonicalMsgs = append(canonicalMsgs, session.LLMMessage{
			Role:  strings.TrimSpace(m.Role),
			Parts: content.CloneParts(m.Parts),
		})
	}
	if len(canonicalMsgs) == 0 {
		return
	}
	materialized, assembleErr = r.MaterializePromptForSession(sid, canonicalMsgs)
	if assembleErr != nil {
		payload := event.LLMFailedPayload{RequestID: requestID, Provider: providerName, Model: model, Reason: assembleErr.Error()}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}
	msgs = append(msgs, materialized.EffectiveMessages...)
	if len(msgs) == 0 {
		return
	}
	msgRaws = make([]json.RawMessage, 0, len(msgs))
	for _, m := range msgs {
		b, _ := json.Marshal(m)
		msgRaws = append(msgRaws, b)
	}
	canonicalMsgRaws = make([]json.RawMessage, 0, len(canonicalMsgs))
	for _, m := range canonicalMsgs {
		b, _ := json.Marshal(m)
		canonicalMsgRaws = append(canonicalMsgRaws, b)
	}

	// Merge metadata from action + prompt system.
	metadata := map[string]any{"session_id": uint64(sid), "agent_id": uint64(aid)}

	requestTimeout, hasRequestTimeout := llmRequestTimeout(providerType, 0)
	firstDeltaTimeout, hasFirstDeltaTimeout := llmFirstDeltaTimeout(providerType, 0)
	deltaIdleTimeout, hasDeltaIdleTimeout := llmDeltaIdleTimeout(providerType, 0)
	contextTimeout, hasContextTimeout := llmContextTimeout(providerType, 0)
	ctxLLM, cancel := llmRequestContext(ctx, contextTimeout, hasContextTimeout)
	defer cancel()
	useStream := r.llmStream

	_, _ = r.emit(ctx, event.TypeLLMRequested, "runtime", &sid, &aid, event.LLMRequestedPayload{
		RequestID:          requestID,
		Provider:           providerName,
		Model:              model,
		Stream:             useStream,
		Messages:           msgRaws,
		CanonicalMessages:  canonicalMsgRaws,
		MaterializationKey: materialized.Key.CacheKey(),
		Transforms:         cloneMaterializationTransforms(materialized.Transforms),
		Metadata:           metadata,
	})

	llmReq := llm.Request{
		ID:          requestID,
		Provider:    providerType,
		Model:       model,
		Stream:      useStream,
		Messages:    msgs,
		Temperature: 0,
		Metadata:    metadata,
	}
	if !useStream && hasRequestTimeout {
		llmReq.Timeout = requestTimeout
	}

	const maxAttempts = 3
	var (
		res llm.Response
		err error
	)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if useStream {
			res, err = r.collectLLMStream(ctxLLM, aid, sid, client, llmReq, requestTimeout, hasRequestTimeout, firstDeltaTimeout, hasFirstDeltaTimeout, deltaIdleTimeout, hasDeltaIdleTimeout)
		} else {
			res, err = client.Complete(ctxLLM, llmReq)
		}
		if err == nil {
			break
		}
		if !isRetryableLLMError(err) || attempt == maxAttempts {
			break
		}
		if infoErr := r.EmitSessionInfo(sid, fmt.Sprintf("LLM error on attempt %d/%d: %v; retrying...", attempt, maxAttempts, err)); infoErr != nil {
			zap.L().Warn("failed to emit llm retry session info", zap.Error(infoErr), zap.Uint64("agent_id", uint64(aid)), zap.Uint64("session_id", uint64(sid)), zap.String("request_id", requestID))
		}
	}
	if err != nil {
		retryable := isRetryableLLMError(err)
		payload := event.LLMFailedPayload{
			RequestID: requestID,
			Provider:  providerName,
			Model:     model,
			Reason:    err.Error(),
			Retryable: retryable,
		}
		r.emitTerminalLLMFailure(ctx, aid, sid, payload)
		return
	}
	_, _ = r.emit(ctx, event.TypeLLMResponded, "runtime", &sid, &aid, event.LLMRespondedPayload{RequestID: requestID, Provider: providerName, Model: res.Model, Text: res.Text, FinishReason: res.FinishReason, PromptTokens: res.Usage.PromptTokens, OutputTokens: res.Usage.OutputTokens, TotalTokens: res.Usage.TotalTokens, Raw: res.Raw})
	r.recordPromptUsageSample(sid, materialized.Key.CacheKey(), msgs, res.Usage.PromptTokens)
	normalizedText := strings.TrimSpace(strings.ReplaceAll(res.Text, "\r\n", "\n"))
	parsedReply := llmreply.ParseLLMReply(replyProtocol, normalizedText)
	_ = r.emitAndDeliver(ctx, aid, event.TypeLLMResultReady, "runtime", sid, event.LLMResultReadyPayload{
		RequestID: requestID,
		Provider:  providerName,
		Model:     res.Model,
		Text:      acceptedReplyText(replyProtocol, normalizedText, parsedReply),
		Reply:     parsedReply,
	})
}

func (r *Runtime) emitTerminalLLMFailure(ctx context.Context, aid agent.AgentID, sid session.ID, payload event.LLMFailedPayload) {
	if r == nil {
		return
	}
	r.abortSessionForLLMFailure(ctx, aid, sid)
	_ = r.emitAndDeliver(ctx, aid, event.TypeLLMFailed, "runtime", sid, payload)
}

func (r *Runtime) abortSessionForLLMFailure(ctx context.Context, aid agent.AgentID, sid session.ID) {
	if r == nil || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	from := ""
	if t, ok := r.store.Graph.Get(sid); ok && t != nil {
		from = string(t.Status)
	}
	if from == string(session.StatusAborted) ||
		from == string(session.StatusStopping) ||
		from == string(session.StatusInterrupting) {
		return
	}
	_, _ = r.emit(ctx, event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{
		From: from,
		To:   string(session.StatusAborted),
	})
}

func acceptedReplyText(protocol llmreply.Protocol, text string, parsed *llmreply.LLMReply) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if normalized == "" {
		return ""
	}
	if parsed == nil || len(parsed.ParseErrors) > 0 {
		return normalized
	}
	accepted, err := llmreply.AcceptedReplyText(protocol, normalized)
	if err != nil {
		return normalized
	}
	return accepted
}

func (r *Runtime) registerLLMRequest(sid session.ID, requestID string, cancel context.CancelFunc) {
	if r == nil || sid == 0 || strings.TrimSpace(requestID) == "" || cancel == nil {
		return
	}
	r.llmReqMu.Lock()
	defer r.llmReqMu.Unlock()
	if r.llmReqs == nil {
		r.llmReqs = map[session.ID]map[string]context.CancelFunc{}
	}
	reqs := r.llmReqs[sid]
	if reqs == nil {
		reqs = map[string]context.CancelFunc{}
		r.llmReqs[sid] = reqs
	}
	reqs[requestID] = cancel
}

func (r *Runtime) unregisterLLMRequest(sid session.ID, requestID string) {
	if r == nil || sid == 0 || strings.TrimSpace(requestID) == "" {
		return
	}
	r.llmReqMu.Lock()
	defer r.llmReqMu.Unlock()
	reqs := r.llmReqs[sid]
	if reqs == nil {
		return
	}
	delete(reqs, requestID)
	if len(reqs) == 0 {
		delete(r.llmReqs, sid)
	}
}

func (r *Runtime) cancelSessionLLMRequests(sid session.ID) {
	if r == nil || sid == 0 {
		return
	}
	r.llmReqMu.Lock()
	reqs := r.llmReqs[sid]
	delete(r.llmReqs, sid)
	r.llmReqMu.Unlock()
	for _, cancel := range reqs {
		if cancel != nil {
			cancel()
		}
	}
}

func isRetryableLLMError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	if strings.Contains(msg, "429") ||
		strings.Contains(msg, "too many requests") ||
		strings.Contains(msg, "503") ||
		strings.Contains(msg, "service unavailable") ||
		strings.Contains(msg, "502") ||
		strings.Contains(msg, "bad gateway") ||
		strings.Contains(msg, "504") ||
		strings.Contains(msg, "gateway timeout") {
		return true
	}
	return strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "connection aborted") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "unexpected end of json input") ||
		strings.Contains(msg, "unexpected eof") ||
		strings.Contains(msg, "timeout awaiting response headers") ||
		strings.Contains(msg, "server closed the connection") ||
		strings.Contains(msg, "tls handshake timeout") ||
		strings.Contains(msg, "no such host")
}

func (r *Runtime) collectLLMStream(ctx context.Context, aid agent.AgentID, sid session.ID, client llm.Client, req llm.Request, requestTimeout time.Duration, hasRequestTimeout bool, firstDeltaTimeout time.Duration, hasFirstDeltaTimeout bool, deltaIdleTimeout time.Duration, hasDeltaIdleTimeout bool) (llm.Response, error) {
	stream, err := client.Stream(ctx, req)
	if err != nil {
		if errors.Is(err, llm.ErrUnsupported) {
			if hasRequestTimeout {
				req.Timeout = requestTimeout
			}
			return client.Complete(ctx, req)
		}
		return llm.Response{}, err
	}
	defer stream.Close()

	var (
		text  strings.Builder
		index int
	)
	for {
		timeout := firstDeltaTimeout
		hasTimeout := hasFirstDeltaTimeout
		if index > 0 {
			timeout = deltaIdleTimeout
			hasTimeout = hasDeltaIdleTimeout
		}
		delta, err := recvLLMStreamDelta(ctx, stream, timeout, hasTimeout)
		switch {
		case err == nil:
			if delta.Text == "" {
				continue
			}
			text.WriteString(delta.Text)
			_, _ = r.emit(ctx, event.TypeLLMDelta, "runtime", &sid, &aid, event.LLMDeltaPayload{
				RequestID: req.ID,
				Index:     index,
				Delta:     delta.Text,
			})
			index++
		case errors.Is(err, io.EOF):
			if final, ok := finalLLMStreamResponse(stream, req, text.String()); ok {
				return final, nil
			}
			return defaultLLMStreamResponse(req, text.String()), nil
		default:
			return llm.Response{}, err
		}
	}
}

func finalLLMStreamResponse(stream llm.Stream, req llm.Request, fallbackText string) (llm.Response, bool) {
	finalProvider, ok := stream.(llm.StreamFinalResponse)
	if !ok {
		return llm.Response{}, false
	}
	res, ok := finalProvider.FinalResponse()
	if !ok {
		return llm.Response{}, false
	}
	if strings.TrimSpace(res.ID) == "" {
		res.ID = req.ID
	}
	if res.Provider == "" {
		res.Provider = req.Provider
	}
	if strings.TrimSpace(res.Model) == "" {
		res.Model = strings.TrimSpace(req.Model)
		if res.Model == "" {
			res.Model = string(req.Provider)
		}
	}
	if res.Text == "" {
		res.Text = fallbackText
	}
	return res, true
}

func defaultLLMStreamResponse(req llm.Request, text string) llm.Response {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = string(req.Provider)
	}
	return llm.Response{
		ID:       req.ID,
		Provider: req.Provider,
		Model:    model,
		Text:     text,
	}
}

func recvLLMStreamDelta(ctx context.Context, stream llm.Stream, idleTimeout time.Duration, hasIdleTimeout bool) (llm.Delta, error) {
	if !hasIdleTimeout || idleTimeout <= 0 {
		return stream.Recv(ctx)
	}

	type recvResult struct {
		delta llm.Delta
		err   error
	}
	resultCh := make(chan recvResult, 1)
	go func() {
		delta, err := stream.Recv(ctx)
		resultCh <- recvResult{delta: delta, err: err}
	}()

	timer := time.NewTimer(idleTimeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		_ = stream.Close()
		return llm.Delta{}, ctx.Err()
	case <-timer.C:
		_ = stream.Close()
		return llm.Delta{}, context.DeadlineExceeded
	case result := <-resultCh:
		return result.delta, result.err
	}
}

func llmRequestTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderTypeHuman {
		return 0, false
	}
	return 4 * time.Minute, true
}

func LLMRequestTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return llmRequestTimeout(prov, timeoutMS)
}

func llmFirstDeltaTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderTypeHuman {
		return 0, false
	}
	return 45 * time.Second, true
}

func LLMFirstDeltaTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return llmFirstDeltaTimeout(prov, timeoutMS)
}

func llmDeltaIdleTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderTypeHuman {
		return 0, false
	}
	return 20 * time.Second, true
}

func LLMDeltaIdleTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return llmDeltaIdleTimeout(prov, timeoutMS)
}

func llmContextTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	if timeoutMS > 0 {
		return time.Duration(timeoutMS) * time.Millisecond, true
	}
	if prov == llm.ProviderTypeHuman {
		return 0, false
	}
	return 10 * time.Minute, true
}

func LLMContextTimeout(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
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
