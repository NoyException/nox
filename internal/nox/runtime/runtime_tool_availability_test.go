package runtime

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
	llmmock "github.com/nox/internal/nox/llm/mock"
)

type runtimeAvailabilityTool struct {
	name         string
	availability []tool.Availability
	calls        atomic.Int32
	delay        time.Duration
}

func (t *runtimeAvailabilityTool) Spec() tool.Spec {
	return tool.Spec{Name: t.name}
}

func (t *runtimeAvailabilityTool) Start(_ context.Context, req tool.StartRequest) (tool.State, error) {
	return tool.State{ActionID: req.ActionID, Name: req.Name, Status: tool.StatusCompleted}, nil
}

func (t *runtimeAvailabilityTool) Cancel(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (t *runtimeAvailabilityTool) Update(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (t *runtimeAvailabilityTool) Status(_ context.Context, state tool.State, _ tool.ControlRequest) (tool.State, error) {
	return state, nil
}

func (t *runtimeAvailabilityTool) Render(state tool.State) (action.Rendered, error) {
	return action.Rendered{ActionID: state.ActionID, RenderKey: state.Name, Summary: state.Summary}, nil
}

func (t *runtimeAvailabilityTool) Availability(_ context.Context) []tool.Availability {
	if t.delay > 0 {
		time.Sleep(t.delay)
	}
	t.calls.Add(1)
	return append([]tool.Availability(nil), t.availability...)
}

func TestNewWithConfig_RefreshesToolAvailabilityOnStartup(t *testing.T) {
	root := t.TempDir()
	cfg, err := noxconfig.DefaultRuntimeWithLogPath(filepath.Join(root, "events.jsonl")).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.WorkspaceRoot = root

	reg := tool.NewRegistry()
	fake := &runtimeAvailabilityTool{
		name: "probe",
		availability: []tool.Availability{
			{Name: "probe", Tool: "probe", Available: false, Summary: "probe unavailable"},
		},
	}
	if err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}

	llms := llm.NewRegistry()
	if err := llms.Register("mock", llmmock.New(nil)); err != nil {
		t.Fatal(err)
	}

	rt, err := NewWithConfig(cfg, Deps{
		ToolRegistry: reg,
		LLMRegistry:  llms,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if fake.calls.Load() > 0 {
			for _, item := range rt.ToolRegistry().AvailabilitySnapshot() {
				if item.Name != "probe" {
					continue
				}
				if item.Available {
					t.Fatalf("expected startup refresh to cache unavailable status, got %#v", item)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected runtime startup to schedule background availability refresh")
}

func TestNewWithConfig_StartupAvailabilityRefreshAllowsSubsecondNetworkProbe(t *testing.T) {
	root := t.TempDir()
	cfg, err := noxconfig.DefaultRuntimeWithLogPath(filepath.Join(root, "events.jsonl")).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.WorkspaceRoot = root

	reg := tool.NewRegistry()
	fake := &runtimeAvailabilityTool{
		name:  "probe",
		delay: 350 * time.Millisecond,
		availability: []tool.Availability{
			{Name: "probe", Tool: "probe", Available: true, Summary: "probe ok"},
		},
	}
	if err := reg.Register(fake); err != nil {
		t.Fatal(err)
	}

	llms := llm.NewRegistry()
	if err := llms.Register("mock", llmmock.New(nil)); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	rt, err := NewWithConfig(cfg, Deps{
		ToolRegistry: reg,
		LLMRegistry:  llms,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	if elapsed := time.Since(start); elapsed >= fake.delay {
		t.Fatalf("startup elapsed=%v, want slow availability refresh to run asynchronously", elapsed)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if fake.calls.Load() > 0 {
			for _, item := range rt.ToolRegistry().AvailabilitySnapshot() {
				if item.Name == "probe" && item.Available {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected startup refresh to cache successful slow availability probe asynchronously")
}
