package bootstrap

import (
	"context"
	"fmt"

	"github.com/nox/internal/nox/action/dispatch"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/task"
)

type GraphTaskSpec struct {
	ID         task.TaskID
	Summary    string
	Deps       []task.TaskID
	Priority   task.Priority
	Acceptance string
	Notes      []string
	Scope      task.Scope
	Parent     *task.TaskID
	Splittable *bool
}

type BootstrapSpec struct {
	// RootSummary is used when the graph is empty.
	RootSummary string

	// GraphTasks, if non-empty, are created instead of the default root task.
	GraphTasks []GraphTaskSpec
}

// BootstrapRuntime ensures the runtime starts with at least one task.
//
// If GraphTasks is non-empty, it creates those tasks first (with stable IDs) and
// applies optional patches (priority/acceptance/scope/notes). Otherwise, it
// creates a single default root task.
func BootstrapRuntime(ctx context.Context, rt *runtime.Runtime, spec BootstrapSpec) error {
	if rt == nil {
		return fmt.Errorf("bootstrap: runtime is nil")
	}

	if len(spec.GraphTasks) > 0 {
		for _, t := range spec.GraphTasks {
			createdID, err := rt.CreateTaskWithIDDetailed(ctx, t.ID, t.Summary, t.Deps, t.Parent, t.Splittable)
			if err != nil {
				return err
			}

			if t.Priority != "" || t.Acceptance != "" || len(t.Notes) > 0 || len(t.Scope.Paths) > 0 || t.Scope.Perms != "" || t.Scope.Network != "" || t.Splittable != nil {
				p := task.Patch{}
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
				if err := rt.PatchTask(ctx, createdID, p); err != nil {
					return err
				}
			}
		}
		return nil
	}

	_, _, err := rt.EnsureRootTask(ctx, spec.RootSummary)
	return err
}

type RuntimeConfig struct {
	LogPath string

	ProjectRoot string

	TerminalCommandWhitelist *tool.TerminalCommandWhitelist

	LLMProvider string
	LLMModel    string
	LLMStream   bool

	HistoryCompressionTriggerTokenBudget int
	HistoryCompressionTargetTokenBudget  int

	OpenAIAPIKey  string
	OpenAIBaseURL string

	DeepSeekAPIKey  string
	DeepSeekBaseURL string
}

func NewRuntime(cfg RuntimeConfig) (*runtime.Runtime, error) {
	dispatchCfg := dispatch.DefaultConfig{
		RequiresNetwork:          dispatch.ToolRequiresNetwork,
		TerminalCommandWhitelist: cfg.TerminalCommandWhitelist,
	}
	tools := dispatch.NewDefaultToolBundle(dispatchCfg)
	rt, err := runtime.NewWithConfig(runtime.Config{
		LogPath:                              cfg.LogPath,
		ProjectRoot:                          cfg.ProjectRoot,
		ToolRegistry:                         tools.Registry,
		ToolCleanup:                          tools.Cleanup,
		LLMProvider:                          cfg.LLMProvider,
		LLMModel:                             cfg.LLMModel,
		LLMStream:                            cfg.LLMStream,
		HistoryCompressionTriggerTokenBudget: cfg.HistoryCompressionTriggerTokenBudget,
		HistoryCompressionTargetTokenBudget:  cfg.HistoryCompressionTargetTokenBudget,
		OpenAIAPIKey:                         cfg.OpenAIAPIKey,
		OpenAIBaseURL:                        cfg.OpenAIBaseURL,
		DeepSeekAPIKey:                       cfg.DeepSeekAPIKey,
		DeepSeekBaseURL:                      cfg.DeepSeekBaseURL,
	})
	if err != nil {
		if tools.Cleanup != nil {
			tools.Cleanup()
		}
		return nil, err
	}
	rt.SetActionEngine(dispatch.NewDefault(rt, dispatchCfg))
	return rt, nil
}
