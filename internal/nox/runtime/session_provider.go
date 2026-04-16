package runtime

import (
	"context"
	"fmt"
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

func (r *Runtime) SetSessionProvider(ctx context.Context, sid session.ID, providerName string, model string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	providerName = strings.TrimSpace(providerName)
	if providerName == "" {
		return fmt.Errorf("provider name is empty")
	}
	if _, ok := r.store.Graph.Get(sid); !ok {
		return fmt.Errorf("session %d not found", sid)
	}
	providerCfg, ok := r.llms.Info(providerName)
	if !ok {
		return fmt.Errorf("unknown provider: %s", providerName)
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = strings.TrimSpace(providerCfg.Model)
	}
	r.mu.Lock()
	r.sessionProviders[sid] = sessionLLMConfig{
		ProviderName: providerName,
		ProviderType: llm.ProviderType(strings.TrimSpace(providerCfg.Type)),
		Model:        model,
	}
	r.mu.Unlock()
	return r.PatchSessionWithoutUserInput(ctx, sid, session.Patch{Provider: &providerName, Model: &model})
}
