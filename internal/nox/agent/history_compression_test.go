package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestCompressTurnBundleHistory_CompressesOldestFinalizedBundles(t *testing.T) {
	large := strings.Repeat("very long history payload ", 80)
	lc := LocalContext{
		TurnBundles: []TurnBundle{
			{
				Turn:         1,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("first user " + large)}}},
				Reply:        parsedReply(reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
				ActionEvents: []ActionEventEntry{
					{ActionID: 1, Kind: string(action.KindFilesystem), EventKind: ActionEventKindResult, Summary: "filesystem.pin a.go lines 1-2"},
				},
			},
			{
				Turn:         2,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("second user")}}},
				Reply:        parsedReply(reply("<working_memory>\ntwo\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
			{
				Turn:         3,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("third user")}}},
				Reply:        parsedReply(reply("<working_memory>\nthree\n</working_memory>\n<status>\n<state>working</state>\n<summary>three</summary>\n</status>\n<speech>three speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
			{
				Turn:         4,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("fourth user")}}},
				Reply:        parsedReply(reply("<working_memory>\nfour\n</working_memory>\n<status>\n<state>idle</state>\n<summary>four</summary>\n</status>\n<speech>four speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
		},
	}

	compressTurnBundleHistoryWithThresholds(&lc, 200, 120, nil)

	if !lc.TurnBundles[0].Compressed {
		t.Fatalf("expected oldest bundle to be compressed, got %#v", lc.TurnBundles[0])
	}
	if lc.TurnBundles[0].Reply != nil || len(lc.TurnBundles[0].ActionEvents) != 0 {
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
				Turn:       1,
				Compressed: true,
				PatchDeltas: []PatchDeltaEntry{{
					Turn:    1,
					Seq:     1,
					Path:    "app/handler/auth.go",
					Added:   2,
					Removed: 1,
				}},
				DurableDeltas: []DurableDeltaEntry{{
					Turn: 1,
					Seq:  1,
					Update: action.DurablePayload{
						Method:     action.DurableMethodAcceptDecision,
						DecisionID: "DEC-1",
						Text:       "keep old patch context",
						Basis:      "preserve durable context through compression",
					},
				}},
			},
			{
				Turn:         3,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("recent user")}}},
				Reply:        parsedReply(reply("<working_memory>\nrecent\n</working_memory>\n<status>\n<state>working</state>\n<summary>recent</summary>\n</status>\n<speech>recent speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
			{
				Turn:         4,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("current user")}}},
				Reply:        parsedReply(reply("<working_memory>\ncurrent\n</working_memory>\n<status>\n<state>idle</state>\n<summary>current</summary>\n</status>\n<speech>current speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
		},
	}

	msgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}, 1, lc, llmreply.ProtocolXMLReply, nil)
	if len(msgs) == 0 {
		t.Fatal("expected history messages")
	}
	if msgs[0].Role != "developer" || !strings.Contains(msgs[0].PlainText(), "## Compressed History 1") || !strings.Contains(msgs[0].PlainText(), "## Patch Update") || !strings.Contains(msgs[0].PlainText(), "## Durable Update") {
		t.Fatalf("expected compressed developer message first, got %#v", msgs)
	}
	if !strings.Contains(msgs[0].PlainText(), "decision accepted") || !strings.Contains(msgs[0].PlainText(), "decision DEC-1: (accepted) keep old patch context") {
		t.Fatalf("expected compressed durable history to render from deltas, got %#v", msgs[0])
	}
	if strings.Contains(msgs[0].PlainText(), "System facts:") || strings.Contains(msgs[0].PlainText(), "old result") {
		t.Fatalf("compressed history should now show only update blocks, got %#v", msgs[0])
	}
	foundEmptyResults := false
	foundRecentAssistant := false
	foundCurrentAssistant := false
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.PlainText(), "# Script Output") && strings.Contains(msg.PlainText(), "(empty)") {
			foundEmptyResults = true
		}
		if msg.Role == "developer" && strings.Contains(msg.PlainText(), "# Speech Delivered") {
			t.Fatalf("delivered speech should no longer appear in history, got %#v", msgs)
		}
		if msg.Role != "assistant" || !strings.Contains(msg.PlainText(), "<state>") {
			continue
		}
		if strings.Contains(msg.PlainText(), "recent speech") {
			foundRecentAssistant = true
		}
		if strings.Contains(msg.PlainText(), "current speech") {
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
				Turn:         1,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("first user")}}},
				Reply:        parsedReply(reply("<working_memory>\none\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
			{
				Turn:         2,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("second user")}}},
				Reply:        parsedReply(reply("<working_memory>\ntwo\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
		},
	}

	compressTurnBundleHistoryWithThresholds(&lc, 300, 180, nil, content.NewTextMessage("developer", largeFixed))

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
				Turn:         1,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("first user " + large)}}},
				Reply:        parsedReply(reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
				PatchDeltas: []PatchDeltaEntry{{
					Turn:    1,
					Seq:     1,
					Path:    "app/handler/auth.go",
					Added:   2,
					Removed: 1,
				}},
			},
			{
				Turn:         2,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("second user " + large)}}},
				Reply:        parsedReply(reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
			{
				Turn:         3,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("third user " + large)}}},
				Reply:        parsedReply(reply("<working_memory>\n" + large + "\n</working_memory>\n<status>\n<state>working</state>\n<summary>three</summary>\n</status>\n<speech>three speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
			{
				Turn:         4,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("fourth user")}}},
				Reply:        parsedReply(reply("<working_memory>\nfour\n</working_memory>\n<status>\n<state>idle</state>\n<summary>four</summary>\n</status>\n<speech>four speech</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
			},
		},
	}

	req := a.buildLLMRequest(context.Background())
	msgs := assemblePromptMessages(a.overview(), a.sessionID, req)
	foundCompressed := false
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.PlainText(), "## Compressed History 1") {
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
