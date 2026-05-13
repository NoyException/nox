package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/session"
)

type materializedPromptCacheEntry struct {
	Effective  llm.Message
	Transforms []llm.MaterializationTransform
}

func (r *Runtime) MaterializePromptForSession(sid session.ID, messages []session.LLMMessage) (llm.MaterializationResult, error) {
	key, _, err := r.materializationKeyForSession(sid)
	if err != nil {
		return llm.MaterializationResult{}, err
	}
	result := llm.MaterializationResult{
		Key:               key,
		CanonicalMessages: cloneLLMMessages(messages),
		EffectiveMessages: make([]llm.Message, 0, len(messages)),
		Transforms:        make([]llm.MaterializationTransform, 0),
	}
	for messageIndex, msg := range messages {
		if !msg.HasUsableContent() {
			continue
		}
		cacheKey := key.CacheKey() + "|" + messageFingerprint(msg)
		cached, ok := r.materializedMessageCacheGet(sid, cacheKey)
		if !ok {
			effective, transforms, materializeErr := llm.MaterializeMessage(key, r.media, llm.Message(msg))
			if materializeErr != nil {
				return llm.MaterializationResult{}, materializeErr
			}
			cached = materializedPromptCacheEntry{
				Effective:  cloneOneLLMMessage(effective),
				Transforms: cloneMaterializationTransforms(transforms),
			}
			r.materializedMessageCachePut(sid, cacheKey, cached)
		}
		if cached.Effective.HasUsableContent() {
			result.EffectiveMessages = append(result.EffectiveMessages, cloneOneLLMMessage(cached.Effective))
		}
		if len(cached.Transforms) == 0 {
			continue
		}
		for _, item := range cached.Transforms {
			item.MessageIndex = messageIndex
			result.Transforms = append(result.Transforms, item)
		}
	}
	return result, nil
}

func (r *Runtime) EstimateMaterializedPromptTokens(sid session.ID, messages []session.LLMMessage) int {
	result, err := r.MaterializePromptForSession(sid, messages)
	if err != nil {
		return approximatePromptTokens(messages)
	}
	return r.estimateEffectivePromptTokensWithLedger(sid, result.Key.CacheKey(), result.EffectiveMessages)
}

func (r *Runtime) materializationKeyForSession(sid session.ID) (llm.MaterializationKey, llm.Client, error) {
	providerName, providerType, model := r.llmConfigForSession(sid)
	client, ok := r.llms.Get(providerName)
	if !ok {
		return llm.MaterializationKey{}, nil, errUnknownProvider(providerName)
	}
	providerCfg, ok := r.llms.Info(providerName)
	if !ok {
		return llm.MaterializationKey{}, nil, errMissingProviderConfig(providerName)
	}
	protocol := string(providerCfg.Protocol.Normalize())
	req := llm.Request{
		Provider: providerType,
		Model:    model,
		Protocol: protocol,
		Stream:   r.llmStream,
	}
	caps := llm.MediaCapabilities{}
	if provider, ok := client.(llm.MediaCapabilityProvider); ok {
		caps = provider.MediaCapabilities(req)
	}
	return llm.NewMaterializationKey(providerName, model, protocol, r.llmStream, caps), client, nil
}

func errUnknownProvider(providerName string) error {
	return &materializationError{reason: "unknown provider: " + strings.TrimSpace(providerName)}
}

func errMissingProviderConfig(providerName string) error {
	return &materializationError{reason: "missing provider config: " + strings.TrimSpace(providerName)}
}

type materializationError struct {
	reason string
}

func (e *materializationError) Error() string {
	if e == nil {
		return "materialization error"
	}
	return strings.TrimSpace(e.reason)
}

func (r *Runtime) materializedMessageCacheGet(sid session.ID, cacheKey string) (materializedPromptCacheEntry, bool) {
	if r == nil || sid == 0 || strings.TrimSpace(cacheKey) == "" {
		return materializedPromptCacheEntry{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	bySession := r.materializedPromptCache[sid]
	if len(bySession) == 0 {
		return materializedPromptCacheEntry{}, false
	}
	entry, ok := bySession[cacheKey]
	if !ok {
		return materializedPromptCacheEntry{}, false
	}
	entry.Effective = cloneOneLLMMessage(entry.Effective)
	entry.Transforms = cloneMaterializationTransforms(entry.Transforms)
	return entry, true
}

func (r *Runtime) materializedMessageCachePut(sid session.ID, cacheKey string, entry materializedPromptCacheEntry) {
	if r == nil || sid == 0 || strings.TrimSpace(cacheKey) == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.materializedPromptCache == nil {
		r.materializedPromptCache = map[session.ID]map[string]materializedPromptCacheEntry{}
	}
	bySession := r.materializedPromptCache[sid]
	if bySession == nil {
		bySession = map[string]materializedPromptCacheEntry{}
		r.materializedPromptCache[sid] = bySession
	}
	bySession[cacheKey] = materializedPromptCacheEntry{
		Effective:  cloneOneLLMMessage(entry.Effective),
		Transforms: cloneMaterializationTransforms(entry.Transforms),
	}
}

func messageFingerprint(msg session.LLMMessage) string {
	data, err := json.Marshal(msg)
	if err != nil {
		return strings.TrimSpace(msg.Role) + "|" + strings.TrimSpace(msg.Summary())
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func cloneLLMMessages(messages []session.LLMMessage) []llm.Message {
	if len(messages) == 0 {
		return nil
	}
	out := make([]llm.Message, 0, len(messages))
	for _, msg := range messages {
		if !msg.HasUsableContent() {
			continue
		}
		out = append(out, cloneOneLLMMessage(llm.Message(msg)))
	}
	return out
}

func cloneOneLLMMessage(msg llm.Message) llm.Message {
	return llm.Message{
		Role:  strings.TrimSpace(msg.Role),
		Parts: content.CloneParts(msg.Parts),
	}
}

func cloneMaterializationTransforms(items []llm.MaterializationTransform) []llm.MaterializationTransform {
	if len(items) == 0 {
		return nil
	}
	out := make([]llm.MaterializationTransform, len(items))
	copy(out, items)
	for i := range out {
		out[i].ToParts = content.CloneParts(items[i].ToParts)
	}
	return out
}
