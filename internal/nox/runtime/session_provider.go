package runtime

import (
	"strings"

	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/task"
)

func (r *Runtime) llmConfigForTask(tid task.TaskID) (string, llm.ProviderType, string) {
	providerName := r.llmDefaultProvName
	providerType := r.llmDefaultProvType
	model := r.llmDefaultModel
	if r == nil {
		return providerName, providerType, model
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg, ok := r.sessionProviders[tid]; ok {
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
		if t, ok := r.store.Graph.Get(tid); ok && t != nil {
			if name := strings.TrimSpace(t.Provider); name != "" {
				providerName = name
			}
			if taskModel := strings.TrimSpace(t.Model); taskModel != "" {
				model = taskModel
			}
		}
	}
	return providerName, providerType, model
}
