package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestCompressTurnBundleHistory_CompressesOldestFinalizedBundles(t *testing.T) {
	large := strings.Repeat("very long history payload ", 80)
	lc := LocalContext{
		TurnBundles: []TurnBundle{
			{
				Turn:            1,
				UserMessages:    []TurnUserMessage{{Text: "first user " + large}},
				AssistantReply:  reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "one speech",
				ActionEvents: []ActionEventEntry{
					{ActionID: 1, Kind: string(action.KindFilesystem), EventKind: ActionEventKindResult, Summary: "filesystem.pin a.go lines 1-2"},
				},
			},
			{
				Turn:            2,
				UserMessages:    []TurnUserMessage{{Text: "second user"}},
				AssistantReply:  reply("<working_memory>\ntwo\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "two speech",
			},
			{
				Turn:            3,
				UserMessages:    []TurnUserMessage{{Text: "third user"}},
				AssistantReply:  reply("<working_memory>\nthree\n</working_memory>\n<status>\n<state>working</state>\n<summary>three</summary>\n</status>\n<speech>three speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "three speech",
			},
			{
				Turn:            4,
				UserMessages:    []TurnUserMessage{{Text: "fourth user"}},
				AssistantReply:  reply("<working_memory>\nfour\n</working_memory>\n<status>\n<state>idle</state>\n<summary>four</summary>\n</status>\n<speech>four speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "four speech",
			},
		},
	}

	compressTurnBundleHistoryWithThresholds(&lc, 200, 120)

	if !lc.TurnBundles[0].Compressed {
		t.Fatalf("expected oldest bundle to be compressed, got %#v", lc.TurnBundles[0])
	}
	if strings.TrimSpace(lc.TurnBundles[0].AssistantReply) != "" || len(lc.TurnBundles[0].ActionEvents) != 0 {
		t.Fatalf("compressed bundle should drop raw payloads, got %#v", lc.TurnBundles[0])
	}
	if lc.TurnBundles[3].Compressed {
		t.Fatalf("latest assistant bundle should stay raw, got %#v", lc.TurnBundles[3])
	}
}

func TestBuildConversationHistoryMessages_UsesCompressedOlderBundlesAndKeepsAllRawAssistantRepliesVisible(t *testing.T) {
	lc := LocalContext{
		CurrentTurn: 4,
		TurnBundles: []TurnBundle{
			{
				Turn:          1,
				Compressed:    true,
				PatchUpdate:   "## Patch Update\n- app/handler/auth.go: +2 -1",
				DurableUpdate: "## Durable Update\nAccepted Decisions:\n- DEC-1: keep old patch context",
			},
			{
				Turn:            3,
				UserMessages:    []TurnUserMessage{{Text: "recent user"}},
				AssistantReply:  reply("<working_memory>\nrecent\n</working_memory>\n<status>\n<state>working</state>\n<summary>recent</summary>\n</status>\n<speech>recent speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "recent speech",
			},
			{
				Turn:            4,
				UserMessages:    []TurnUserMessage{{Text: "current user"}},
				AssistantReply:  reply("<working_memory>\ncurrent\n</working_memory>\n<status>\n<state>idle</state>\n<summary>current</summary>\n</status>\n<speech>current speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "current speech",
			},
		},
	}

	msgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}, 1, lc, nil)
	if len(msgs) == 0 {
		t.Fatal("expected history messages")
	}
	if msgs[0].Role != "developer" || !strings.Contains(msgs[0].Content, "## Compressed History 1") || !strings.Contains(msgs[0].Content, "## Patch Update") || !strings.Contains(msgs[0].Content, "## Durable Update") {
		t.Fatalf("expected compressed developer message first, got %#v", msgs)
	}
	if strings.Contains(msgs[0].Content, "System facts:") || strings.Contains(msgs[0].Content, "old result") {
		t.Fatalf("compressed history should now show only update blocks, got %#v", msgs[0])
	}
	foundEmptyResults := false
	foundRecentAssistant := false
	foundCurrentAssistant := false
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.Content, "# Script Output") && strings.Contains(msg.Content, "(empty)") {
			foundEmptyResults = true
		}
		if msg.Role == "developer" && strings.Contains(msg.Content, "# Speech Delivered") {
			t.Fatalf("delivered speech should no longer appear in history, got %#v", msgs)
		}
		if msg.Role != "assistant" || !strings.Contains(msg.Content, "<state>") {
			continue
		}
		if strings.Contains(msg.Content, "recent speech") {
			foundRecentAssistant = true
		}
		if strings.Contains(msg.Content, "current speech") {
			foundCurrentAssistant = true
		}
	}
	if !foundEmptyResults || !foundRecentAssistant || !foundCurrentAssistant {
		t.Fatalf("expected all uncompressed assistant replies to stay raw, got %#v", msgs)
	}
}

func TestRenderCompressedTurnBundle_OmitsCompressedTurnWithoutUpdates(t *testing.T) {
	rendered := renderCompressedTurnBundle(TurnBundle{Turn: 3, Compressed: true})
	if strings.TrimSpace(rendered) != "" {
		t.Fatalf("expected compressed bundle without updates to disappear from prompt, got %q", rendered)
	}
}

func TestCompressTurnBundleHistory_AccountsForFixedPromptMessages(t *testing.T) {
	largeFixed := strings.Repeat("fixed prompt section ", 120)
	lc := LocalContext{
		TurnBundles: []TurnBundle{
			{
				Turn:            1,
				UserMessages:    []TurnUserMessage{{Text: "first user"}},
				AssistantReply:  reply("<working_memory>\none\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "one speech",
			},
			{
				Turn:            2,
				UserMessages:    []TurnUserMessage{{Text: "second user"}},
				AssistantReply:  reply("<working_memory>\ntwo\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "two speech",
			},
		},
	}

	compressTurnBundleHistoryWithThresholds(&lc, 300, 180, session.LLMMessage{Role: "developer", Content: largeFixed})

	if !lc.TurnBundles[0].Compressed {
		t.Fatalf("expected fixed prompt budget pressure to compress oldest bundle, got %#v", lc.TurnBundles[0])
	}
	if lc.TurnBundles[1].Compressed {
		t.Fatalf("latest assistant bundle should stay raw, got %#v", lc.TurnBundles[1])
	}
}

func TestBuildLLMRequest_CompressesOldBundlesBeforePromptAssembly(t *testing.T) {
	large := strings.Repeat("very long history payload ", 500)
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})
	a := NewAgent(
		1,
		1,
		newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g, AgentStatuses: map[session.ID]llmreply.AgentStatus{}}}),
		AgentOptions{Compression: CompressionConfig{HistoryTriggerTokenBudget: 2000, HistoryTargetTokenBudget: 800}},
	)
	a.local = LocalContext{
		CurrentTurn: 4,
		TurnBundles: []TurnBundle{
			{
				Turn:            1,
				UserMessages:    []TurnUserMessage{{Text: "first user " + large}},
				AssistantReply:  reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "one speech",
				PatchUpdate:     "## Patch Update\n- app/handler/auth.go: +2 -1",
			},
			{
				Turn:            2,
				UserMessages:    []TurnUserMessage{{Text: "second user " + large}},
				AssistantReply:  reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "two speech",
			},
			{
				Turn:            3,
				UserMessages:    []TurnUserMessage{{Text: "third user " + large}},
				AssistantReply:  reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>three</summary>\n</status>\n<speech>three speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "three speech",
			},
			{
				Turn:            4,
				UserMessages:    []TurnUserMessage{{Text: "fourth user"}},
				AssistantReply:  reply("<working_memory>\nfour\n</working_memory>\n<status>\n<state>idle</state>\n<summary>four</summary>\n</status>\n<speech>four speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "four speech",
			},
		},
	}

	req := a.buildLLMRequest(context.Background())
	msgs := assemblePromptMessages(a.overview(), a.sessionID, req)
	foundCompressed := false
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.Content, "## Compressed History 1") {
			foundCompressed = true
		}
	}
	if !foundCompressed {
		t.Fatalf("expected prompt to include compressed history, got %#v", msgs)
	}
	if !a.local.TurnBundles[0].Compressed {
		t.Fatalf("expected buildLLMRequest to persist compressed bundle, got %#v", a.local.TurnBundles[0])
	}
}
