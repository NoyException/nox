package runtime

import (
	"strings"

	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) llmConfigForSession(sid session.ID) (string, llm.ProviderType, string) {
	providerName := r.llmDefaultProvName
	providerType := r.llmDefaultProvType
	model := r.llmDefaultModel
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg, ok := r.sessionProviders[sid]; ok {
		if strings.TrimSpace(cfg.ProviderName) != "" {
			providerName = cfg.ProviderName
		}
		if cfg.ProviderType != "" {
			providerType = cfg.ProviderType
		}
		if strings.TrimSpace(cfg.Model) != "" {
			model = cfg.Model
		}
		return providerName, providerType, model
	}
	if r.store != nil && r.store.Graph != nil {
		if t, ok := r.store.Graph.Get(sid); ok && t != nil {
			if name := strings.TrimSpace(t.Provider); name != "" {
				providerName = name
			}
			if sessionModel := strings.TrimSpace(t.Model); sessionModel != "" {
				model = sessionModel
			}
		}
	}
	return providerName, providerType, model
}

func (r *Runtime) DiagnosticProviderModel(sid session.ID) (string, string) {
	providerName, _, model := r.llmConfigForSession(sid)
	return strings.TrimSpace(providerName), strings.TrimSpace(model)
}
