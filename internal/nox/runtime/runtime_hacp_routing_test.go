package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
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

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	parentTID, err := rt.CreateWorkerSession(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childTID, err := rt.CreateChildSession(ctx, parentTID, "child", nil, false)
	if err != nil {
		t.Fatal(err)
	}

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
	rt.RegisterAgentMailbox(parentAID, parentMB)
	rt.RegisterAgentMailbox(childAID, childMB)

	if err := rt.HandleAction(ctx, parentAID, parentTID, action.Action{Kind: action.KindSay, Say: &action.SayPayload{TargetSessionID: uint64(childTID), Message: "hello"}}); err != nil {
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
			if content.PartsSummary(p.Parts) == "hello" {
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
			if content.PartsSummary(p.Parts) == "hello" {
				t.Fatalf("parent should not receive routed SAY, got message %q", content.PartsSummary(p.Parts))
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

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	parentTID, err := rt.CreateWorkerSession(ctx, "parent", nil)
	if err != nil {
		t.Fatal(err)
	}
	childTID, err := rt.CreateChildSession(ctx, parentTID, "child", nil, false)
	if err != nil {
		t.Fatal(err)
	}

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
	rt.RegisterAgentMailbox(parentAID, parentMB)
	rt.RegisterAgentMailbox(childAID, childMB)

	if err := rt.HandleAction(ctx, parentAID, parentTID, action.Action{Kind: action.KindSay, Say: &action.SayPayload{TargetSessionID: uint64(childTID), Message: "proceed"}}); err != nil {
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
			if content.PartsSummary(p.Parts) != "proceed" {
				t.Fatalf("unexpected say message %q", content.PartsSummary(p.Parts))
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
