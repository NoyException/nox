package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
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
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	if _, err := builder.Build(); err == nil {
		t.Fatal("expected second build to fail")
	}
}

func TestNewDefaultLLMRegistry_RegistersBuiltInHuman(t *testing.T) {
	reg, err := NewDefaultLLMRegistry(noxconfig.DefaultGlobal(), nil)
	if err != nil {
		t.Fatalf("NewDefaultLLMRegistry: %v", err)
	}
	client, ok := reg.Get(string(llm.ProviderTypeHuman))
	if !ok {
		t.Fatal("expected human provider")
	}
	if got := client.ProviderType(); got != llm.ProviderTypeHuman {
		t.Fatalf("provider=%q want %q", got, llm.ProviderTypeHuman)
	}
}

func TestNewDefaultLLMRegistry_ReturnsDuplicateProviderError(t *testing.T) {
	home := t.TempDir()
	oldHome := os.Getenv("HOME")
	oldUserProfile := os.Getenv("USERPROFILE")
	if err := os.Setenv("HOME", home); err != nil {
		t.Fatalf("Setenv HOME: %v", err)
	}
	if err := os.Setenv("USERPROFILE", home); err != nil {
		t.Fatalf("Setenv USERPROFILE: %v", err)
	}
	defer func() {
		_ = os.Setenv("HOME", oldHome)
		_ = os.Setenv("USERPROFILE", oldUserProfile)
	}()

	providersPath := filepath.Join(home, ".nox", "providers.toml")
	if err := os.MkdirAll(filepath.Dir(providersPath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	content := strings.Join([]string{
		"[[providers]]",
		"name = \"mock\"",
		"type = \"mock\"",
		"model = \"mock-model\"",
		"base_url = \"\"",
		"api_key = \"\"",
		"",
	}, "\n")
	if err := os.WriteFile(providersPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	_, err := NewDefaultLLMRegistry(noxconfig.DefaultGlobal(), nil)
	if err == nil {
		t.Fatal("expected duplicate provider registration to fail")
	}
	if !strings.Contains(err.Error(), "register llm provider \"mock\"") {
		t.Fatalf("err = %q", err)
	}
}
