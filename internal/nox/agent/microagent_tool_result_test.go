package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestAgent_ToolResult_StoresFilesystemSummaryIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionResult, Payload: event.MustMarshalPayload(event.ActionResultPayload{
		Kind:    "tool",
		Name:    "filesystem",
		Summary: "filesystem.list . -> 3 entries: go.mod, internal/, cmd/",
		Output: map[string]any{
			"method":  "list",
			"path":    ".",
			"entries": []string{"go.mod", "internal/", "cmd/"},
		},
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ActionResults) > 0 {
			summary := a.local.ActionResults[len(a.local.ActionResults)-1]
			if strings.Contains(summary, "r1 filesystem.list .") && strings.Contains(summary, "go.mod") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected filesystem tool result summary in local context, got %#v", a.local.ActionResults)
}

func TestAgent_ToolResult_FailedResultStoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionFailed, Payload: event.MustMarshalPayload(event.ActionFailedPayload{
		Kind:   "tool",
		Name:   "terminal_input",
		Reason: "terminal session pid=999 not found",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ActionErrors) > 0 {
			summary := a.local.ActionErrors[len(a.local.ActionErrors)-1]
			if strings.Contains(summary, "e1 terminal_input failed") && strings.Contains(summary, "pid=999 not found") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected failed action_result summary in local context errors, got %#v", a.local.ActionErrors)
}

func TestAgent_ToolFailed_StoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeActionFailed, Payload: event.MustMarshalPayload(event.ActionFailedPayload{
		Kind:   "tool",
		Name:   "terminal_input",
		Reason: "terminal_input.pid must be a positive integer",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ActionErrors) > 0 {
			summary := a.local.ActionErrors[len(a.local.ActionErrors)-1]
			if strings.Contains(summary, "e1 terminal_input failed") && strings.Contains(summary, "positive integer") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected tool_failed summary in local context errors, got %#v", a.local.ActionErrors)
}

func TestAgent_LLMResultReady_PrunesObsoleteNumberedLogs(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.ActionDeltas = []string{"d1 old delta", "d2 keep delta"}
	a.local.ActionResults = []string{"r1 old result", "r2 keep result"}
	a.local.ActionErrors = []string{"r3 old error", "r4 keep error"}
	a.local.ReasoningMem = llmreply.ReasoningMem{}
	a.lastLLMRequestUnix = 1710000100
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan action.Action, 8)
	go a.Run(ctx, func(act action.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "" +
			"<status>\nstate: idle\nsummary: 已完成关键整理。\nreasoning: 已完成关键整理并确认仅需保留最新日志供后续参考，因此清理旧日志并进入空闲等待下一步输入。\n</status>\n" +
			"<next_wake>1s</next_wake>\n" +
			"<log_cleanup>d1, r1, r3</log_cleanup>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ActionDeltas) == 1 && len(a.local.ActionResults) == 1 && len(a.local.ActionErrors) == 1 && len(a.local.ReasoningMem.Entries) == 1 {
			entry := a.local.ReasoningMem.Entries[0]
			if a.local.ActionDeltas[0] == "d2 keep delta" && a.local.ActionResults[0] == "r2 keep result" && a.local.ActionErrors[0] == "r4 keep error" && entry.UnixTime == 1710000100 && entry.LLMReply != nil && entry.LLMReply.Status.Reasoning != "" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected obsolete numbered logs to be pruned; got deltas=%#v results=%#v errors=%#v mem=%#v", a.local.ActionDeltas, a.local.ActionResults, a.local.ActionErrors, a.local.ReasoningMem)
}
