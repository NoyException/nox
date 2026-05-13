package bootstrap

import (
	"context"
	"fmt"
	"strings"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llm/deepseek"
	"github.com/nox/internal/nox/llm/human"
	llmmock "github.com/nox/internal/nox/llm/mock"
	"github.com/nox/internal/nox/llm/openai"
	"github.com/nox/internal/nox/media"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/session"
)

type GraphSessionSpec struct {
	ID         session.ID
	Role       session.Role
	Summary    string
	Deps       []session.ID
	Priority   session.Priority
	Acceptance string
	Notes      []string
	Scope      session.Scope
	Parent     *session.ID
	Splittable *bool
}

type BootstrapSpec struct {
	// RootSummary is used when the graph is empty.
	RootSummary string

	// GraphSessions, if non-empty, are created instead of the default root session.
	GraphSessions []GraphSessionSpec
}

// BootstrapRuntime imports any preconfigured graph sessions.
//
// It intentionally does not create a default root session when the graph is
// empty; the TUI now exposes an explicit "+ new session" entry for that flow.
func BootstrapRuntime(ctx context.Context, rt *runtime.Runtime, spec BootstrapSpec) error {
	if rt == nil {
		return fmt.Errorf("bootstrap: runtime is nil")
	}

	if len(spec.GraphSessions) > 0 {
		for _, t := range spec.GraphSessions {
			createdID, err := rt.CreateSessionWithIDDetailedAs(ctx, t.ID, t.Summary, t.Deps, t.Parent, t.Splittable, t.Role)
			if err != nil {
				return err
			}

			if t.Priority != "" || t.Acceptance != "" || len(t.Notes) > 0 || len(t.Scope.Paths) > 0 || t.Scope.Perms != "" || t.Scope.Network != "" || t.Splittable != nil {
				p := session.Patch{}
				if t.Priority != "" {
					pr := t.Priority
					p.Priority = &pr
				}
				if t.Acceptance != "" {
					a := t.Acceptance
					p.Acceptance = &a
				}
				if t.Scope.Perms != "" || t.Scope.Network != "" || len(t.Scope.Paths) > 0 {
					sc := t.Scope
					p.Scope = &sc
				}
				if t.Splittable != nil {
					p.Splittable = t.Splittable
				}
				if len(t.Notes) > 0 {
					p.AppendNotes = append(p.AppendNotes, t.Notes...)
				}
				if err := rt.PatchSessionWithoutUserInput(ctx, createdID, p); err != nil {
					return err
				}
			}
		}
		return nil
	}

	return nil
}

func NewRuntime(cfg noxconfig.Runtime) (*runtime.Runtime, error) {
	builder, err := NewRuntimeBuilder(cfg)
	if err != nil {
		return nil, err
	}
	return builder.Build()
}

func NewDefaultLLMRegistry(globalCfg noxconfig.Global, mediaStore *media.Store) (*llm.Registry, error) {
	reg := llm.NewRegistry()
	if err := reg.Register("mock", llmmock.New([]string{
		"<reply>\n" +
			"<state>\n" +
			"request_decision\n" +
			"</state>\n" +
			"<target>\n" +
			"mock response waiting for supervisor guidance\n" +
			"</target>\n" +
			"<speak>\n" +
			"mock provider needs supervisor guidance before choosing the next branch, so it requests a parent decision first\n" +
			"</speak>\n" +
			"</reply>",
		"<reply>\n" +
			"<state>\n" +
			"working\n" +
			"</state>\n" +
			"<target>\n" +
			"mock response 2\n" +
			"</target>\n" +
			"<speak>\n" +
			"mock provider completed the previous turn and is immediately starting the next actionable tool step\n" +
			"</speak>\n" +
			"<script lang=\"starlark\">\n" +
			"pid, err = term.run(\"powershell.exe\", content=\"dir\")\n" +
			"if err:\n" +
			"    fail(err)\n" +
			"print(\"mock pid\", pid)\n" +
			"</script>\n" +
			"</reply>",
		"<reply>\n" +
			"<state>\n" +
			"working\n" +
			"</state>\n" +
			"<target>\n" +
			"mock response 2\n" +
			"</target>\n" +
			"<speak>\n" +
			"mock provider keeps progressing with the terminal session and immediately continues with the next available step\n" +
			"</speak>\n" +
			"<script lang=\"starlark\">\n" +
			"err = term.write(pid=1234, content=\"dir\")\n" +
			"if err:\n" +
			"    fail(err)\n" +
			"</script>\n" +
			"</reply>",
	})); err != nil {
		return nil, fmt.Errorf("bootstrap: register mock llm provider: %w", err)
	}
	if err := reg.Register("human", human.New()); err != nil {
		return nil, fmt.Errorf("bootstrap: register human llm provider: %w", err)
	}

	defaults := globalCfg.Normalize()
	if client := openai.New(defaults.Providers.OpenAI.APIKey); client != nil {
		client.SetAssetStore(mediaStore)
		if defaults.Providers.OpenAI.BaseURL != "" {
			client.BaseURL = defaults.Providers.OpenAI.BaseURL
		}
		if err := reg.Register(string(llm.ProviderTypeOpenAI), client); err != nil {
			return nil, fmt.Errorf("bootstrap: register openai llm provider: %w", err)
		}
	}
	if client := deepseek.New(defaults.Providers.DeepSeek.APIKey); client != nil {
		client.SetAssetStore(mediaStore)
		if defaults.Providers.DeepSeek.BaseURL != "" {
			client.SetBaseURL(defaults.Providers.DeepSeek.BaseURL)
		}
		if err := reg.Register(string(llm.ProviderTypeDeepSeek), client); err != nil {
			return nil, fmt.Errorf("bootstrap: register deepseek llm provider: %w", err)
		}
	}

	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		return nil, fmt.Errorf("bootstrap: load user providers: %w", err)
	}
	for _, providerCfg := range providers {
		var client llm.Client
		switch strings.ToLower(strings.TrimSpace(providerCfg.Type)) {
		case string(llm.ProviderTypeOpenAI):
			openAIClient := openai.New(providerCfg.APIKey)
			openAIClient.SetAssetStore(mediaStore)
			if providerCfg.Protocol != "" {
				openAIClient.Protocol = string(providerCfg.Protocol)
			}
			if providerCfg.BaseURL != "" {
				openAIClient.BaseURL = providerCfg.BaseURL
			}
			client = openAIClient
		case string(llm.ProviderTypeDeepSeek):
			deepSeekClient := deepseek.New(providerCfg.APIKey)
			deepSeekClient.SetAssetStore(mediaStore)
			if providerCfg.BaseURL != "" {
				deepSeekClient.SetBaseURL(providerCfg.BaseURL)
			}
			client = deepSeekClient
		case string(llm.ProviderTypeHuman):
			client = human.New()
		case string(llm.ProviderTypeMock):
			client = llmmock.New(nil)
		default:
			return nil, fmt.Errorf("bootstrap: unsupported llm provider type %q for %q", providerCfg.Type, providerCfg.Name)
		}
		if err := reg.RegisterConfig(providerCfg, client); err != nil {
			return nil, fmt.Errorf("bootstrap: register llm provider %q: %w", providerCfg.Name, err)
		}
	}
	return reg, nil
}
