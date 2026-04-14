package tool

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
)

type blockingAvailabilityTool struct {
	name   string
	block  <-chan struct{}
	calls  *atomic.Int32
	status []Availability
}

func (t blockingAvailabilityTool) Spec() Spec {
	return Spec{Name: t.name}
}

func (t blockingAvailabilityTool) Start(_ context.Context, req StartRequest) (State, error) {
	return State{ActionID: req.ActionID, Name: req.Name, Status: StatusCompleted}, nil
}

func (t blockingAvailabilityTool) Cancel(_ context.Context, state State, _ ControlRequest) (State, error) {
	return state, nil
}

func (t blockingAvailabilityTool) Update(_ context.Context, state State, _ ControlRequest) (State, error) {
	return state, nil
}

func (t blockingAvailabilityTool) Status(_ context.Context, state State, _ ControlRequest) (State, error) {
	return state, nil
}

func (t blockingAvailabilityTool) Render(state State) (action.Rendered, error) {
	return action.Rendered{ActionID: state.ActionID, RenderKey: state.Name, Summary: state.Summary}, nil
}

func (t blockingAvailabilityTool) Availability(_ context.Context) []Availability {
	if t.calls != nil {
		t.calls.Add(1)
	}
	if t.block != nil {
		<-t.block
	}
	return append([]Availability(nil), t.status...)
}

func TestAvailabilitySnapshotSchedulesColdStartRefreshWithoutBlocking(t *testing.T) {
	registry := NewRegistry()
	var calls atomic.Int32
	block := make(chan struct{})
	if err := registry.Register(blockingAvailabilityTool{
		name:   "web",
		block:  block,
		calls:  &calls,
		status: []Availability{{Name: "web.search", Tool: "web", Operation: "search", Available: false, Summary: "down"}},
	}); err != nil {
		t.Fatal(err)
	}

	done := make(chan []Availability, 1)
	go func() {
		done <- registry.AvailabilitySnapshot()
	}()

	select {
	case got := <-done:
		if len(got) == 0 {
			t.Fatal("expected immediate cached snapshot")
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("AvailabilitySnapshot blocked on cold-start refresh")
	}

	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if calls.Load() > 0 {
			close(block)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(block)
	t.Fatal("expected background refresh to start after cold snapshot read")
}

func TestMarkToolCallResultFailureSchedulesBackgroundRefresh(t *testing.T) {
	registry := NewRegistry()
	var calls atomic.Int32
	block := make(chan struct{})
	if err := registry.Register(blockingAvailabilityTool{
		name:   "web",
		block:  block,
		calls:  &calls,
		status: []Availability{{Name: "web.search", Tool: "web", Operation: "search", Available: false, Summary: "down"}},
	}); err != nil {
		t.Fatal(err)
	}

	registry.MarkToolCallResult(AvailabilityHint{Tool: "web", Operation: "search"}, false)
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if calls.Load() > 0 {
			close(block)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(block)
	t.Fatal("expected failed tool call to schedule background refresh")
}

func TestAvailabilitySnapshotSchedulesRefreshWhenSuccessIsStale(t *testing.T) {
	registry := NewRegistry()
	registry.SetAvailabilityRefreshPolicy(10*time.Millisecond, time.Hour)
	var calls atomic.Int32
	if err := registry.Register(blockingAvailabilityTool{
		name:   "web",
		calls:  &calls,
		status: []Availability{{Name: "web.search", Tool: "web", Operation: "search", Available: true, Summary: "ok"}},
	}); err != nil {
		t.Fatal(err)
	}

	_ = registry.RefreshAvailabilitySnapshot(context.Background())
	before := calls.Load()
	time.Sleep(20 * time.Millisecond)
	_ = registry.AvailabilitySnapshot()

	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if calls.Load() > before {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expected stale success snapshot to schedule background refresh")
}

func TestAvailabilitySnapshotRefreshesStaleFailureAndUpdatesRecovery(t *testing.T) {
	registry := NewRegistry()
	registry.SetAvailabilityRefreshPolicy(time.Hour, 10*time.Millisecond)
	var calls atomic.Int32
	status := []Availability{{Name: "web.fetch", Tool: "web", Operation: "fetch", Available: false, Summary: "down"}}
	if err := registry.Register(blockingAvailabilityTool{
		name:   "web",
		calls:  &calls,
		status: status,
	}); err != nil {
		t.Fatal(err)
	}

	got := registry.RefreshAvailabilitySnapshot(context.Background())
	if len(got) == 0 || got[0].Available {
		t.Fatalf("initial refresh = %#v, want cached failure", got)
	}

	time.Sleep(20 * time.Millisecond)
	registry.mu.Lock()
	registry.tools["web"] = blockingAvailabilityTool{
		name:   "web",
		calls:  &calls,
		status: []Availability{{Name: "web.fetch", Tool: "web", Operation: "fetch", Available: true, Summary: "ok"}},
	}
	registry.mu.Unlock()

	before := calls.Load()
	snapshot := registry.AvailabilitySnapshot()
	if len(snapshot) == 0 || snapshot[0].Available {
		t.Fatalf("stale snapshot = %#v, want old cached failure before background refresh lands", snapshot)
	}

	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if calls.Load() > before {
			updated := registry.AvailabilitySnapshot()
			for _, item := range updated {
				if item.Name == "web.fetch" && item.Available {
					return
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected stale failure to refresh into success, calls_before=%d calls_after=%d snapshot=%#v", before, calls.Load(), registry.AvailabilitySnapshot())
}

func TestAvailabilityHintFromRequest_UsesOperationFieldBeforeMethod(t *testing.T) {
	hint := AvailabilityHintFromRequest(Request{
		Name: "web",
		Input: map[string]any{
			"operation": "fetch",
			"method":    "search",
		},
	})
	if hint.Tool != "web" || hint.Operation != "fetch" {
		t.Fatalf("hint = %#v, want tool web operation fetch", hint)
	}
}
