package bootstrap

import (
	"github.com/nox/internal/nox/action/dispatch"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/media"
	"github.com/nox/internal/nox/runtime"
)

type RuntimeBuilder struct {
	Config  noxconfig.Runtime
	Deps    runtime.Deps
	cleanup func()
	built   bool
}

func PrepareRuntimeConfig(cfg noxconfig.Runtime) (noxconfig.Runtime, error) {
	return cfg.Normalize()
}

func AssembleRuntimeDeps(cfg noxconfig.Runtime) (runtime.Deps, func(), error) {
	tools := dispatch.NewDefaultToolBundle(cfg.Global)
	cleanup := tools.Cleanup
	mediaStore := media.NewStore(cfg.Agent.WorkspaceRoot)
	llmRegistry, err := NewDefaultLLMRegistry(cfg.Global, mediaStore)
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return runtime.Deps{}, nil, err
	}
	deps := runtime.Deps{
		ToolRegistry: tools.Registry,
		ToolCleanup:  tools.Cleanup,
		MediaStore:   mediaStore,
		LLMRegistry:  llmRegistry,
		SyncProviders: func() (*llm.Registry, error) {
			return NewDefaultLLMRegistry(cfg.Global, mediaStore)
		},
	}
	return deps, cleanup, nil
}

func NewRuntimeBuilder(cfg noxconfig.Runtime) (*RuntimeBuilder, error) {
	normalized, err := PrepareRuntimeConfig(cfg)
	if err != nil {
		return nil, err
	}
	deps, cleanup, err := AssembleRuntimeDeps(normalized)
	if err != nil {
		return nil, err
	}
	return &RuntimeBuilder{
		Config:  normalized,
		Deps:    deps,
		cleanup: cleanup,
	}, nil
}

func (b *RuntimeBuilder) Build() (*runtime.Runtime, error) {
	if b == nil {
		return nil, runtimeBuildError("bootstrap: runtime builder is nil")
	}
	if b.built {
		return nil, runtimeBuildError("bootstrap: runtime builder already used")
	}
	rt, err := runtime.NewWithConfig(b.Config, b.Deps)
	if err != nil {
		if b.cleanup != nil {
			b.cleanup()
			b.cleanup = nil
		}
		return nil, err
	}
	rt.SetActionEngine(dispatch.NewDefault(rt, b.Config.Global))
	b.built = true
	b.cleanup = nil
	return rt, nil
}

func (b *RuntimeBuilder) Close() {
	if b == nil || b.cleanup == nil {
		return
	}
	b.cleanup()
	b.cleanup = nil
}

type runtimeBuildError string

func (e runtimeBuildError) Error() string { return string(e) }
