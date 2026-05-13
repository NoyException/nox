package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/session"
)

const promptTokenEstimateMessageOverhead = 12

type promptUsageSample struct {
	EffectiveFingerprint string
	MessageFingerprints  []string
	PromptTokens         int
	MessageCount         int
}

type observedPromptRequest struct {
	SessionID          session.ID
	MaterializationKey string
	Messages           []llm.Message
}

func (r *Runtime) estimateEffectivePromptTokensWithLedger(sid session.ID, materializationKey string, messages []llm.Message) int {
	if len(messages) == 0 {
		return 0
	}
	messageFingerprints := promptMessageFingerprints(messages)
	bestPrefixLen := 0
	bestPrefixTokens := 0
	for _, sample := range r.promptUsageSamplesForSessionKey(sid, materializationKey) {
		if sample.PromptTokens <= 0 || len(sample.MessageFingerprints) == 0 || len(sample.MessageFingerprints) > len(messageFingerprints) {
			continue
		}
		if !promptFingerprintPrefixMatches(sample.MessageFingerprints, messageFingerprints) {
			continue
		}
		if len(sample.MessageFingerprints) > bestPrefixLen {
			bestPrefixLen = len(sample.MessageFingerprints)
			bestPrefixTokens = sample.PromptTokens
		}
	}
	total := bestPrefixTokens
	for _, msg := range messages[bestPrefixLen:] {
		total += msg.ApproxPromptTokenCost()
		total += promptTokenEstimateMessageOverhead
	}
	if bestPrefixLen == 0 {
		return total
	}
	return total
}

func approximatePromptTokens(messages []session.LLMMessage) int {
	total := 0
	for _, msg := range messages {
		total += msg.ApproxPromptTokenCost()
		total += promptTokenEstimateMessageOverhead
	}
	return total
}

func (r *Runtime) recordPromptUsageSample(sid session.ID, materializationKey string, messages []llm.Message, promptTokens int) {
	if r == nil || sid == 0 || promptTokens <= 0 || strings.TrimSpace(materializationKey) == "" || len(messages) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.promptUsageLedger == nil {
		r.promptUsageLedger = map[session.ID]map[string][]promptUsageSample{}
	}
	recordObservedPromptUsage(r.promptUsageLedger, observedPromptRequest{
		SessionID:          sid,
		MaterializationKey: materializationKey,
		Messages:           messages,
	}, promptTokens)
}

func (r *Runtime) promptUsageSamplesForSessionKey(sid session.ID, materializationKey string) []promptUsageSample {
	if r == nil || sid == 0 || strings.TrimSpace(materializationKey) == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	bySession := r.promptUsageLedger[sid]
	if len(bySession) == 0 {
		return nil
	}
	return clonePromptUsageSamples(bySession[strings.TrimSpace(materializationKey)])
}

func recordObservedPromptUsage(ledger map[session.ID]map[string][]promptUsageSample, request observedPromptRequest, promptTokens int) {
	if ledger == nil || request.SessionID == 0 || promptTokens <= 0 || strings.TrimSpace(request.MaterializationKey) == "" || len(request.Messages) == 0 {
		return
	}
	messageFingerprints := promptMessageFingerprints(request.Messages)
	sample := promptUsageSample{
		EffectiveFingerprint: promptFingerprintFromMessageFingerprints(messageFingerprints),
		MessageFingerprints:  messageFingerprints,
		PromptTokens:         promptTokens,
		MessageCount:         len(messageFingerprints),
	}
	bySession := ledger[request.SessionID]
	if bySession == nil {
		bySession = map[string][]promptUsageSample{}
		ledger[request.SessionID] = bySession
	}
	key := strings.TrimSpace(request.MaterializationKey)
	existing := bySession[key]
	for i := range existing {
		if existing[i].EffectiveFingerprint != sample.EffectiveFingerprint {
			continue
		}
		existing[i] = sample
		bySession[key] = existing
		return
	}
	bySession[key] = append(existing, sample)
}

func buildPromptUsageLedgerFromEvents(events []event.Event) map[session.ID]map[string][]promptUsageSample {
	ledger := map[session.ID]map[string][]promptUsageSample{}
	if len(events) == 0 {
		return ledger
	}
	pending := map[string]observedPromptRequest{}
	for _, evt := range events {
		switch evt.Type {
		case event.TypeLLMRequested:
			var payload event.LLMRequestedPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				continue
			}
			requestID := strings.TrimSpace(payload.RequestID)
			sid := runtimeEventSessionID(evt)
			if requestID == "" || sid == 0 {
				continue
			}
			pending[requestID] = observedPromptRequest{
				SessionID:          sid,
				MaterializationKey: strings.TrimSpace(payload.MaterializationKey),
				Messages:           decodeRecordedLLMMessages(payload.Messages),
			}
		case event.TypeLLMResponded:
			var payload event.LLMRespondedPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				continue
			}
			requestID := strings.TrimSpace(payload.RequestID)
			if requestID == "" {
				continue
			}
			recordObservedPromptUsage(ledger, pending[requestID], payload.PromptTokens)
			delete(pending, requestID)
		case event.TypeLLMFailed:
			var payload event.LLMFailedPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				continue
			}
			delete(pending, strings.TrimSpace(payload.RequestID))
		case event.TypeSessionDeleted:
			var payload event.SessionDeletedPayload
			if err := json.Unmarshal(evt.Payload, &payload); err != nil {
				continue
			}
			for _, sid := range runtimeSessionDeleteIDsFromPayload(evt.SessionID, payload) {
				delete(ledger, sid)
			}
		}
	}
	return ledger
}

func clonePromptUsageLedger(in map[session.ID]map[string][]promptUsageSample) map[session.ID]map[string][]promptUsageSample {
	if len(in) == 0 {
		return map[session.ID]map[string][]promptUsageSample{}
	}
	out := make(map[session.ID]map[string][]promptUsageSample, len(in))
	for sid, byKey := range in {
		cloned := make(map[string][]promptUsageSample, len(byKey))
		for key, samples := range byKey {
			cloned[strings.TrimSpace(key)] = clonePromptUsageSamples(samples)
		}
		out[sid] = cloned
	}
	return out
}

func clonePromptUsageSamples(in []promptUsageSample) []promptUsageSample {
	if len(in) == 0 {
		return nil
	}
	out := make([]promptUsageSample, len(in))
	copy(out, in)
	for i := range out {
		out[i].MessageFingerprints = append([]string(nil), in[i].MessageFingerprints...)
	}
	return out
}

func decodeRecordedLLMMessages(raws []json.RawMessage) []llm.Message {
	if len(raws) == 0 {
		return nil
	}
	out := make([]llm.Message, 0, len(raws))
	for _, raw := range raws {
		var msg llm.Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if !msg.HasUsableContent() {
			continue
		}
		out = append(out, cloneOneLLMMessage(msg))
	}
	return out
}

func promptMessageFingerprints(messages []llm.Message) []string {
	if len(messages) == 0 {
		return nil
	}
	out := make([]string, 0, len(messages))
	for _, msg := range messages {
		if !msg.HasUsableContent() {
			continue
		}
		out = append(out, llmMessageFingerprint(msg))
	}
	return out
}

func llmMessageFingerprint(msg llm.Message) string {
	data, err := json.Marshal(msg)
	if err != nil {
		return strings.TrimSpace(msg.Role) + "|" + strings.TrimSpace(msg.Summary())
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func promptFingerprintFromMessageFingerprints(items []string) string {
	if len(items) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(items, "\n")))
	return hex.EncodeToString(sum[:])
}

func promptFingerprintPrefixMatches(prefix []string, candidate []string) bool {
	if len(prefix) == 0 || len(prefix) > len(candidate) {
		return false
	}
	for i := range prefix {
		if prefix[i] != candidate[i] {
			return false
		}
	}
	return true
}
