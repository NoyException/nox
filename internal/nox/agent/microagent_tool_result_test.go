package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestAgent_ToolResult_StoresFilesystemSummaryIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeToolResult, Payload: event.MustMarshalPayload(event.ToolResultPayload{
		Tool:    "filesystem",
		OK:      true,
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
		if len(a.local.ToolResults) > 0 {
			summary := a.local.ToolResults[len(a.local.ToolResults)-1]
			if strings.Contains(summary, "r1 filesystem.list .") && strings.Contains(summary, "go.mod") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected filesystem tool result summary in local context, got %#v", a.local.ToolResults)
}

func TestAgent_ToolResult_FailedResultStoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeToolResult, Payload: event.MustMarshalPayload(event.ToolResultPayload{
		Tool:    "terminal_input",
		OK:      false,
		Summary: "terminal session pid=999 not found",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ToolResults) > 0 {
			summary := a.local.ToolResults[len(a.local.ToolResults)-1]
			if strings.Contains(summary, "r1 terminal_input failed") && strings.Contains(summary, "pid=999 not found") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected failed tool_result summary in local context, got %#v", a.local.ToolResults)
}

func TestAgent_ToolFailed_StoredIntoLocalContext(t *testing.T) {
	a := NewAgent(1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(event.ToolFailedPayload{
		Tool:   "terminal_input",
		Reason: "terminal_input.pid must be a positive integer",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ToolResults) > 0 {
			summary := a.local.ToolResults[len(a.local.ToolResults)-1]
			if strings.Contains(summary, "r1 terminal_input failed") && strings.Contains(summary, "positive integer") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected tool_failed summary in local context, got %#v", a.local.ToolResults)
}

func TestAgent_LLMResultReady_PrunesObsoleteNumberedLogs(t *testing.T) {
	a := NewAgent(1, 1)
	a.local.ToolDeltas = []string{"d1 old delta", "d2 keep delta"}
	a.local.ToolResults = []string{"r1 old result", "r2 keep result"}
	a.local.ReasoningMem = llmreply.ReasoningMem{}
	a.lastLLMRequestUnix = 1710000100
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan llmreply.Action, 8)
	go a.Run(ctx, func(act llmreply.Action) {
		got <- act
	})

	a.Mailbox() <- event.Event{Type: event.TypeLLMResultReady, Payload: event.MustMarshalPayload(event.LLMResultReadyPayload{
		Text: "" +
			"<status>\nstate: idle\nsummary: 已完成关键整理。\nreasoning: 已完成关键整理并确认仅需保留最新日志供后续参考，因此清理旧日志并进入空闲等待下一步输入。\n</status>\n" +
			"<next_wake>1s</next_wake>\n" +
			"<log_cleanup>d1, r1, m1</log_cleanup>\n",
	})}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-got:
		default:
		}
		if len(a.local.ToolDeltas) == 1 && len(a.local.ToolResults) == 1 && len(a.local.ReasoningMem.Entries) == 1 {
			entry := a.local.ReasoningMem.Entries[0]
			if a.local.ToolDeltas[0] == "d2 keep delta" && a.local.ToolResults[0] == "r2 keep result" && entry.UnixTime == 1710000100 && entry.LLMReply != nil && entry.LLMReply.Status.Reasoning != "" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected obsolete numbered logs to be pruned; got deltas=%#v results=%#v mem=%#v", a.local.ToolDeltas, a.local.ToolResults, a.local.ReasoningMem)
}
