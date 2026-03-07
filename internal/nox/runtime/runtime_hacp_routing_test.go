package runtime

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_HACP_SAY_routes_to_single_child_agent_mailbox(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	parentTID, err := rt.CreateTask(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childTID, err := rt.CreateTask(ctx, "child", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Link parent -> child (tree) directly in the in-memory graph.
	pid := parentTID
	rt.store.Graph.Tasks[parentTID].Children = []task.TaskID{childTID}
	rt.store.Graph.Tasks[childTID].Parent = &pid

	parentAID, err := rt.SpawnAgent(ctx, parentTID)
	if err != nil {
		t.Fatal(err)
	}
	childAID, err := rt.SpawnAgent(ctx, childTID)
	if err != nil {
		t.Fatal(err)
	}

	// Replace mailboxes with test channels to observe delivery.
	parentMB := make(chan event.Event, 4)
	childMB := make(chan event.Event, 4)
	rt.bus.Register(parentAID, parentMB)
	rt.bus.Register(childAID, childMB)

	if err := rt.handleAction(ctx, parentAID, parentTID, llmreply.Action{Kind: llmreply.KindSay, Say: &llmreply.SayPayload{TargetTaskID: uint64(childTID), Message: "hello"}}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			t.Fatalf("timeout waiting for child SAY delivery")
		}
		select {
		case e := <-childMB:
			if e.Type != event.TypeSayRequested {
				continue
			}
			var p event.SayRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				continue
			}
			if p.Message == "hello" {
				goto childOK
			}
			// Ignore other say_requested (agent local STATUS chatter).
		case <-time.After(remain):
			t.Fatalf("timeout waiting for child SAY delivery")
		}
	}

childOK:
	select {
	case e := <-parentMB:
		// Parent may have its own chatter, but it must not receive our "hello" SAY.
		if e.Type == event.TypeSayRequested {
			var p event.SayRequestedPayload
			_ = json.Unmarshal(e.Payload, &p)
			if p.Message == "hello" {
				t.Fatalf("parent should not receive routed SAY, got message %q", p.Message)
			}
		}
	default:
	}
}

func TestRuntime_HACP_ASK_routes_to_parent_agent_mailbox(t *testing.T) {
	ctx := context.Background()

	f, err := os.CreateTemp("", "nox-events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(logPath) }()

	rt, err := New(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	parentTID, err := rt.CreateTask(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childTID, err := rt.CreateTask(ctx, "child", nil)
	if err != nil {
		t.Fatal(err)
	}

	pid := parentTID
	rt.store.Graph.Tasks[parentTID].Children = []task.TaskID{childTID}
	rt.store.Graph.Tasks[childTID].Parent = &pid

	parentAID, err := rt.SpawnAgent(ctx, parentTID)
	if err != nil {
		t.Fatal(err)
	}
	childAID, err := rt.SpawnAgent(ctx, childTID)
	if err != nil {
		t.Fatal(err)
	}

	parentMB := make(chan event.Event, 4)
	childMB := make(chan event.Event, 4)
	rt.bus.Register(parentAID, parentMB)
	rt.bus.Register(childAID, childMB)

	if err := rt.handleAction(ctx, parentAID, parentTID, llmreply.Action{Kind: llmreply.KindSay, Say: &llmreply.SayPayload{TargetTaskID: uint64(childTID), Message: "proceed"}}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			t.Fatalf("timeout waiting for %s", event.TypeSayRequested)
		}
		select {
		case e := <-childMB:
			if e.Type != event.TypeSayRequested {
				// Ignore unrelated chatter (eg status_updated).
				continue
			}
			var p event.SayRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode payload: %v", err)
			}
			if p.Message != "proceed" {
				t.Fatalf("unexpected say message %q", p.Message)
			}
			return
		case <-time.After(remain):
			t.Fatalf("timeout waiting for %s", event.TypeSayRequested)
		}
	}

	select {
	case e := <-parentMB:
		if e.Type == event.TypeSayRequested {
			t.Fatalf("parent should not receive say_requested, got %s", e.Type)
		}
	default:
	}
}
