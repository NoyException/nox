package bootstrap

import (
	"context"
	"fmt"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llm/deepseek"
	"github.com/nox/internal/nox/llm/human"
	llmmock "github.com/nox/internal/nox/llm/mock"
	"github.com/nox/internal/nox/llm/openai"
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

func NewRuntime(cfg noxconfig.Runtime) (*runtime.Runtime, error) {
	builder, err := NewRuntimeBuilder(cfg)
	if err != nil {
		return nil, err
	}
	return builder.Build()
}

func NewDefaultLLMRegistry(globalCfg noxconfig.Global) *llm.Registry {
	reg := llm.NewRegistry()
	_ = reg.Register(llmmock.New([]string{
		"<reply>\n" +
			"<state>request_decision</state>\n" +
			"<target>mock response waiting for supervisor guidance</target>\n" +
			"<speak_ab12>\n" +
			"mock provider needs supervisor guidance before choosing the next branch, so it requests a parent decision first\n" +
			"</speak_ab12>\n" +
			"</reply>",
		"<reply>\n" +
			"<state>working</state>\n" +
			"<target>mock response 2</target>\n" +
			"<speak_ab12>\n" +
			"mock provider completed the previous turn and is immediately starting the next actionable tool step\n" +
			"</speak_ab12>\n" +
			"<script_cd34 lang=\"starlark\">\n" +
			"pid, err = term.run(\"powershell.exe\", content=\"dir\")\n" +
			"if err:\n" +
			"    fail(err)\n" +
			"print(\"mock pid\", pid)\n" +
			"</script_cd34>\n" +
			"</reply>",
		"<reply>\n" +
			"<state>working</state>\n" +
			"<target>mock response 2</target>\n" +
			"<speak_ab12>\n" +
			"mock provider keeps progressing with the terminal session and immediately continues with the next available step\n" +
			"</speak_ab12>\n" +
			"<script_cd34 lang=\"starlark\">\n" +
			"err = term.write(pid=1234, content=\"dir\")\n" +
			"if err:\n" +
			"    fail(err)\n" +
			"</script_cd34>\n" +
			"</reply>",
	}))
	_ = reg.Register(human.New())

	oa := openai.New(globalCfg.Providers.OpenAI.APIKey)
	if globalCfg.Providers.OpenAI.BaseURL != "" {
		oa.BaseURL = globalCfg.Providers.OpenAI.BaseURL
	}
	_ = reg.Register(oa)

	ds := deepseek.New(globalCfg.Providers.DeepSeek.APIKey)
	if globalCfg.Providers.DeepSeek.BaseURL != "" {
		ds.SetBaseURL(globalCfg.Providers.DeepSeek.BaseURL)
	}
	_ = reg.Register(ds)
	return reg
}
