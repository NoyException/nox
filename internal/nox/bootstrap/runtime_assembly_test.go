package bootstrap

import (
	"testing"

	noxconfig "github.com/nox/internal/nox/config"
)

func TestPrepareRuntimeConfigNormalizesDefaults(t *testing.T) {
	root := t.TempDir()
	cfg, err := PrepareRuntimeConfig(noxconfig.Runtime{
		Global: noxconfig.Global{},
		Agent:  noxconfig.Agent{WorkspaceRoot: root},
	})
	if err != nil {
		t.Fatalf("PrepareRuntimeConfig: %v", err)
	}
	if cfg.Global.LLM.Provider != noxconfig.DefaultLLMProvider {
		t.Fatalf("provider = %q, want %q", cfg.Global.LLM.Provider, noxconfig.DefaultLLMProvider)
	}
	if cfg.Global.LLM.Model != noxconfig.DefaultLLMModel {
		t.Fatalf("model = %q, want %q", cfg.Global.LLM.Model, noxconfig.DefaultLLMModel)
	}
	if cfg.Agent.WorkspaceRoot == "" {
		t.Fatal("workspace root should be normalized")
	}
}

func TestAssembleRuntimeDepsProvidesDefaultCollaborators(t *testing.T) {
	cfg, err := PrepareRuntimeConfig(noxconfig.Runtime{
		Global: noxconfig.DefaultGlobal(),
		Agent:  noxconfig.Agent{WorkspaceRoot: t.TempDir()},
	})
	if err != nil {
		t.Fatalf("PrepareRuntimeConfig: %v", err)
	}
	deps, cleanup, err := AssembleRuntimeDeps(cfg)
	if err != nil {
		t.Fatalf("AssembleRuntimeDeps: %v", err)
	}
	if deps.ToolRegistry == nil {
		t.Fatal("expected tool registry")
	}
	if deps.LLMRegistry == nil {
		t.Fatal("expected llm registry")
	}
	if cleanup != nil {
		cleanup()
	}
}

func TestRuntimeBuilderBuildsOnce(t *testing.T) {
	builder, err := NewRuntimeBuilder(noxconfig.Runtime{
		Global: noxconfig.DefaultGlobal(),
		Agent:  noxconfig.Agent{WorkspaceRoot: t.TempDir()},
	})
	if err != nil {
		t.Fatalf("NewRuntimeBuilder: %v", err)
	}
	rt, err := builder.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer func() { _ = rt.Close() }()

	if _, err := builder.Build(); err == nil {
		t.Fatal("expected second build to fail")
	}
}
