package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

func staticRuntimeForOverview(overview *session.Overview) session.AgentRuntime {
	return newTestAgentRuntimeWithOverview(overview)
}

func buildPromptFixtureRequest(t *testing.T) session.LLMRequest {
	t.Helper()

	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusPending, Summary: "root"})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusRunning, Summary: "child", Parent: ptrSessionID(1)})
	_ = g.Add(&session.Session{ID: 3, Status: session.StatusPending, Summary: "grandchild", Parent: ptrSessionID(2)})

	lc := LocalContext{
		SelfStatus:          llmreply.AgentStatus{State: llmreply.StateWorking, Target: "implemented prompt wording"},
		CurrentTurn:         2,
		SessionTreePrompted: true,
		StatusUpdates:       StatusUpdateState{Sessions: true},
		ActionUpdatedTurns:  map[uint64]uint64{1: 2, 2: 2},
		TurnBundles: []TurnBundle{
			{
				Turn:  1,
				Reply: parsedReply(reply("<working_memory>\nolder turn\n</working_memory>\n<status>\n<state>working</state>\n<summary>older</summary>\n</status>\n<speech>older reply transcript</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"older\")")),
			},
			{
				Turn:  2,
				Reply: parsedReply(reply("<working_memory>\nremember the completed filesystem check and continue from the last planned validation step.\n</working_memory>\n<status>\n<state>working</state>\n<summary>inspect current state first</summary>\n</status>\n<speech>I will inspect the current state first.</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nfs.read_text(path=\"go.mod\")")),
				ActionEvents: []ActionEventEntry{
					{
						ActionID:   2,
						Kind:       string(action.KindSay),
						Name:       "say",
						Visibility: string(action.VisibilityEphemeral),
						EventKind:  ActionEventKindResult,
						Status:     "completed",
						Summary:    "say delivered to session 3",
						Turn:       2,
						Seq:        1,
					},
				},
			},
			{
				Turn:         3,
				UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("please continue")}}},
			},
		},
		NextHistorySeq: 1,
	}

	groups := NewPermissionGroupsDefault()

	a := &Agent{
		sessionID:        2,
		permissionGroups: groups,
		local:            lc,
		runtime: staticRuntimeForOverview(&session.Overview{
			Graph:         g,
			AgentStatuses: map[session.ID]llmreply.AgentStatus{3: {State: llmreply.StateIdle, Target: "waiting"}},
		}),
	}

	return a.buildLLMRequest(t.Context())
}

func buildPromptFixtureMessages(t *testing.T) []session.LLMMessage {
	t.Helper()

	req := buildPromptFixtureRequest(t)
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusPending, Summary: "root"})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusRunning, Summary: "child", Parent: ptrSessionID(1)})
	_ = g.Add(&session.Session{ID: 3, Status: session.StatusPending, Summary: "grandchild", Parent: ptrSessionID(2)})
	return assemblePromptMessages(&session.Overview{
		Graph:         g,
		AgentStatuses: map[session.ID]llmreply.AgentStatus{3: {State: llmreply.StateIdle, Target: "waiting"}},
	}, 2, req)
}

func TestBuildPromptMessages_FixedPromptSections(t *testing.T) {
	msgs := buildPromptFixtureMessages(t)
	if len(msgs) != 9 {
		t.Fatalf("expected 10 messages, got %d: %#v", len(msgs), msgs)
	}
	if msgs[0].Role != "system" {
		t.Fatalf("message 0 role=%q", msgs[0].Role)
	}
	if !strings.Contains(msgs[0].PlainText(), "Environment:") || strings.Contains(msgs[0].PlainText(), "## Session Tree") {
		t.Fatalf("system prompt should only contain identity and environment, got:\n%s", msgs[0].PlainText())
	}
	if strings.Contains(msgs[0].PlainText(), "Prompt structure policy") {
		t.Fatalf("system prompt should not narrate prompt layout, got:\n%s", msgs[0].PlainText())
	}
	if msgs[1].Role != "developer" {
		t.Fatalf("message 1 role=%q", msgs[1].Role)
	}
	if !strings.Contains(msgs[1].PlainText(), "# General") || !strings.Contains(msgs[1].PlainText(), "# Autonomy and Persistence") || !strings.Contains(msgs[1].PlainText(), "# Starlark Runtime") {
		t.Fatalf("first developer message should contain the current developer policy sections and starlark runtime guidance, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "`10_000_000` abstract Starlark steps") || !strings.Contains(msgs[1].PlainText(), "Use `quota.*` to inspect capped methods or shared quota groups while scripting.") || !strings.Contains(msgs[1].PlainText(), "`dangerous`: limit `3`; shared by `web.search`, `web.fetch`, `term.exec`, `term.run`, and `term.write`") || !strings.Contains(msgs[1].PlainText(), "If there is no new user message, continue advancing the task from the current state until you are blocked, finished, or need a decision.") || !strings.Contains(msgs[1].PlainText(), "Use `sorted(iterable, key=<callable>, reverse=False) -> list` instead of `list.sort()`") || !strings.Contains(msgs[1].PlainText(), "Omit `key` entirely when unused; do not pass `None`.") {
		t.Fatalf("policy message should contain starlark step and quota guidance, got:\n%s", msgs[1].PlainText())
	}
	if strings.Contains(msgs[1].PlainText(), "## Session Tree") || strings.Contains(msgs[1].PlainText(), "## Return Format") {
		t.Fatalf("policy message should exclude stable context and return format, got:\n%s", msgs[1].PlainText())
	}
	if msgs[2].Role != "assistant" {
		t.Fatalf("message 2=%#v", msgs[2])
	}
	if !strings.Contains(msgs[1].PlainText(), "### fs") || !strings.Contains(msgs[1].PlainText(), "### web") || !strings.Contains(msgs[1].PlainText(), "web.search(query: str, limit: int = 5, timeout: str = \"20s\") -> (results: list[dict], err: str)") || !strings.Contains(msgs[1].PlainText(), "code.apply_patch(content: str) -> (results: list[(path: str, path_exists: bool, err: str)], err: str)") {
		t.Fatalf("policy message should contain starlark runtime guidance, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "fs.read(path: str, ranges: list[(int, int)]) -> (chunks: list[dict], err: str)") || !strings.Contains(msgs[1].PlainText(), "fs.match_context(path: str, content: str | pattern | list[str | pattern], before: int = 3, after: int = 3, max_matches: int = 20)") || !strings.Contains(msgs[1].PlainText(), "fs.grep(path: str, content: str | pattern | list[str | pattern]") || !strings.Contains(msgs[1].PlainText(), "max_matched_files: int = 100") || !strings.Contains(msgs[1].PlainText(), "matches: dict[str, list[int]]") {
		t.Fatalf("policy message should document the new fs read/search APIs, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "### matcher") || !strings.Contains(msgs[1].PlainText(), "matcher.regex(value: str) -> pattern") || !strings.Contains(msgs[1].PlainText(), "matcher.matches(pattern: str | pattern, text: str) -> bool") || !strings.Contains(msgs[1].PlainText(), "matcher.replace(pattern: str | pattern, text: str, repl: str, count: int = -1) -> str") {
		t.Fatalf("policy message should document matcher helpers, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "### plan") || !strings.Contains(msgs[1].PlainText(), "plan.create(items: list[str]) -> err: str") || !strings.Contains(msgs[1].PlainText(), "plan.update(step: int, status: str) -> err: str") {
		t.Fatalf("policy message should document the plan library, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "### quota") || !strings.Contains(msgs[1].PlainText(), "quota.remaining(name: str) -> int | None") {
		t.Fatalf("policy message should document the quota inspection library, got:\n%s", msgs[1].PlainText())
	}
	if strings.Contains(msgs[1].PlainText(), "`read_only`: limit `16`; shared by `fs.read`, and `fs.match_context`.") {
		t.Fatalf("policy message should no longer describe a read_only quota, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "Do not use keyword-based bulk text replacement to modify structured source code.") || !strings.Contains(msgs[1].PlainText(), "read the full function first, then edit it, and immediately run affected tests or compile/build validation once that target change is complete.") {
		t.Fatalf("policy message should include the stronger editing constraints, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "If you implement a new requirement or fix a bug, add or update the corresponding test coverage to prevent regressions.") {
		t.Fatalf("policy message should require regression-test coverage for new requirements and bug fixes, got:\n%s", msgs[1].PlainText())
	}
	if !strings.Contains(msgs[1].PlainText(), "First run relevant tests if the project includes them; prefer focused tests, then broader ones when appropriate.") {
		t.Fatalf("policy message should require tests before handoff when available, got:\n%s", msgs[1].PlainText())
	}
	if strings.Contains(msgs[1].PlainText(), "search and replacing a string across a codebase") || strings.Contains(msgs[1].PlainText(), "Offer logical next steps (tests, commits, build) briefly") || !strings.Contains(msgs[1].PlainText(), "Offer logical next steps (commits, build) briefly") {
		t.Fatalf("policy message should remove bulk replace guidance and keep tests out of next-step suggestions, got:\n%s", msgs[1].PlainText())
	}
}

func TestBuildPromptMessages_HistoryUsesScriptBlocksAndIdleNotes(t *testing.T) {
	msgs := buildPromptFixtureMessages(t)
	foundAssistantOlder := false
	scriptOutputs := 0
	foundUser := false
	for _, msg := range msgs {
		switch {
		case msg.Role == "assistant" && strings.Contains(msg.PlainText(), "older reply transcript"):
			foundAssistantOlder = true
		case msg.Role == "developer" && strings.HasPrefix(strings.TrimSpace(msg.PlainText()), "# Script Output"):
			scriptOutputs++
		case msg.Role == "developer" && strings.Contains(msg.PlainText(), "# Speech Delivered"):
			t.Fatalf("delivered speech should no longer appear in history, got %#v", msgs)
		case msg.Role == "user" && msg.PlainText() == "please continue":
			foundUser = true
		}
	}
	if !foundAssistantOlder || !foundUser {
		t.Fatalf("missing expected history messages, got %#v", msgs)
	}
	if scriptOutputs != 2 {
		t.Fatalf("expected 2 script output developer messages, got %d: %#v", scriptOutputs, msgs)
	}
	for _, msg := range msgs {
		if msg.Role == "developer" && msg.PlainText() == "User did not send a new message and continued waiting for you to finish the task." {
			t.Fatalf("did not expect idle-note developer messages, got %#v", msgs)
		}
	}
}

func TestBuildConversationHistoryMessages_IncludesDedicatedPatchUpdateSummary(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn:  1,
			Reply: parsedReply("<reply>\n<state>\nworking\n</state>\n<target>\npatching auth\n</target>\n<script>\nprint(\"done\")\n</script>\n</reply>"),
			ActionEvents: []ActionEventEntry{{
				ActionID:  9,
				Kind:      string(action.KindApplyPatch),
				Name:      "apply_patch",
				EventKind: ActionEventKindResult,
				Status:    "completed",
				Summary:   "apply_patch success: app/handler/auth.go",
				Turn:      1,
				Seq:       1,
				Output: map[string]any{
					"results": []any{
						map[string]any{
							"path":        "app/handler/auth.go",
							"path_exists": true,
							"err":         "",
						},
					},
					"diff": "*** Begin Patch\n*** Update File: app/handler/auth.go\n@@\n-old\n+new\n+more\n*** End Patch",
				},
			}},
		}},
	}

	msgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}, 1, lc, llmreply.ProtocolXMLReply, nil)
	foundCombined := false
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.PlainText(), "# Script Output") && strings.Contains(msg.PlainText(), "## Patch Update") {
			foundCombined = true
			if !strings.Contains(msg.PlainText(), "app/handler/auth.go: +2 -1") {
				t.Fatalf("unexpected patch summary:\n%s", msg.PlainText())
			}
		}
	}
	if !foundCombined {
		t.Fatalf("expected combined script output and patch update developer message, got %#v", msgs)
	}
}

func TestBuildConversationHistoryMessages_CurrentTurnParseErrorsReplaceEmptyScriptOutput(t *testing.T) {
	lc := LocalContext{
		CurrentTurn: 2,
		TurnBundles: []TurnBundle{{
			Turn: 1,
			Reply: &llmreply.LLMReply{
				ParseErrors: []string{
					"status: invalid status.state \"broken\"",
					"status: missing `<target>` block",
				},
			},
		},
		},
	}

	msgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}, 1, lc, llmreply.ProtocolXMLReply, nil)
	foundParseErrors := false
	for _, msg := range msgs {
		if msg.Role != "developer" {
			continue
		}
		if strings.Contains(msg.PlainText(), "# Reply Parse Errors") {
			foundParseErrors = true
			if !strings.Contains(msg.PlainText(), "exactly one `<reply>...</reply>` block") {
				t.Fatalf("missing correction guidance in:\n%s", msg.PlainText())
			}
			if !strings.Contains(msg.PlainText(), "putting every protocol tag on its own line at column 0") || !strings.Contains(msg.PlainText(), "`</speak>`") {
				t.Fatalf("missing standalone-tag guidance in:\n%s", msg.PlainText())
			}
			if !strings.Contains(msg.PlainText(), "invalid status.state") {
				t.Fatalf("missing parser error details in:\n%s", msg.PlainText())
			}
		}
		if strings.Contains(msg.PlainText(), "# Script Output") && strings.Contains(msg.PlainText(), "(empty)") {
			t.Fatalf("unexpected empty script output fallback in:\n%s", msg.PlainText())
		}
	}
	if !foundParseErrors {
		t.Fatalf("expected parse error developer message, got %#v", msgs)
	}
}

func TestBuildPromptMessages_StatusUpdateAndCurrentStateStaySeparate(t *testing.T) {
	msgs := buildPromptFixtureMessages(t)
	var statusUpdate, currentState string
	for _, msg := range msgs {
		if msg.Role != "developer" {
			continue
		}
		if strings.Contains(msg.PlainText(), "## Session Tree Update") {
			statusUpdate = msg.PlainText()
		}
		if strings.Contains(msg.PlainText(), "# Current Durable State") {
			currentState = msg.PlainText()
		}
	}
	if statusUpdate == "" || currentState == "" {
		t.Fatalf("missing status update or current state, got %#v", msgs)
	}
	if !strings.Contains(statusUpdate, "# Script Output") {
		t.Fatalf("status updates should render inside script-output history, got:\n%s", statusUpdate)
	}
	if !strings.Contains(statusUpdate, "### Session Tree Status") || !strings.Contains(statusUpdate, "### Current Child Status") {
		t.Fatalf("status update should include session tree and child status, got:\n%s", statusUpdate)
	}
	if strings.Contains(statusUpdate, "# Current Durable State") || strings.Contains(statusUpdate, "# Current Plan") {
		t.Fatalf("status update should stay separate from current active state, got:\n%s", statusUpdate)
	}
	if strings.Contains(statusUpdate, "# Current Unavailable Tools") {
		t.Fatalf("status update should stay separate from current unavailable-tools state, got:\n%s", statusUpdate)
	}
	if strings.Contains(currentState, "## Session Tree Update") || strings.Contains(currentState, "## Durable Update") || strings.Contains(currentState, "## Plan Update") || strings.Contains(currentState, "### Current Child Status") {
		t.Fatalf("current active state should only render durable and plan state, got:\n%s", currentState)
	}
	if strings.Contains(currentState, "- math") || strings.Contains(currentState, "- json") {
		t.Fatalf("math/json are built in and should never be marked unavailable, got:\n%s", currentState)
	}
	if strings.Contains(statusUpdate, "# Speech Delivered") || strings.Contains(statusUpdate, "# Most Recent Delivered Speech") {
		t.Fatalf("speech receipt leaked into status update/history block:\n%s", statusUpdate)
	}
	if !strings.Contains(currentState, "# Most Recent Delivered Speech (1 turn ago)") {
		t.Fatalf("missing recent delivered speech in current state:\n%s", currentState)
	}
	if !strings.Contains(currentState, "I will inspect the current state first.") {
		t.Fatalf("missing delivered speech text in current state:\n%s", currentState)
	}
}

func TestBuildLLMRequest_StatusUpdatesRenderInsideHistoryScriptOutput(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	groups := NewPermissionGroupsDefault()

	a := &Agent{
		sessionID:        1,
		permissionGroups: groups,
		local: LocalContext{
			CurrentTurn:         1,
			SessionTreePrompted: true,
			TurnBundles: []TurnBundle{
				{
					Turn:         1,
					UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("continue")}}},
					Reply:        parsedReply(reply("<working_memory>\nkeep going\n</working_memory>\n<status>\n<state>working</state>\n<summary>continue</summary>\n</status>\n<speech>continuing</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"ok\")")),
					DurableDeltas: []DurableDeltaEntry{{
						Turn: 1,
						Seq:  1,
						Update: action.DurablePayload{
							Method:     action.DurableMethodAcceptDecision,
							DecisionID: "DEC-1",
							Text:       "keep history-local status updates",
							Basis:      "prompt cache locality",
						},
					}},
				},
			},
		},
		runtime: staticRuntimeForOverview(&session.Overview{
			Graph:         g,
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		}),
	}

	req := a.buildLLMRequest(t.Context())
	msgs := assemblePromptMessages(a.overview(), a.sessionID, req)

	foundHistoryStatus := false
	for _, msg := range msgs {
		if msg.Role != "developer" {
			continue
		}
		if strings.Contains(msg.PlainText(), "## Durable Update") {
			foundHistoryStatus = true
			if !strings.Contains(msg.PlainText(), "# Script Output") || !strings.Contains(msg.PlainText(), "## Durable Update") || !strings.Contains(msg.PlainText(), "decision accepted") || !strings.Contains(msg.PlainText(), "decision DEC-1: (accepted) keep history-local status updates") {
				t.Fatalf("expected durable status update inside script-output history, got:\n%s", msg.PlainText())
			}
		}
		if strings.HasPrefix(msg.PlainText(), "# Durable Update") || strings.HasPrefix(msg.PlainText(), "# Plan Update") || strings.HasPrefix(msg.PlainText(), "# Session Tree Update") {
			t.Fatalf("status updates should not render as standalone developer messages anymore, got:\n%s", msg.PlainText())
		}
	}
	if !foundHistoryStatus {
		t.Fatalf("expected status updates to render inside history, got %#v", msgs)
	}
}

func TestBuildLLMRequest_PersistsOlderDurableUpdateHistoryAcrossLaterRequests(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	groups := NewPermissionGroupsDefault()

	a := &Agent{
		sessionID:        1,
		permissionGroups: groups,
		local: LocalContext{
			CurrentTurn:         1,
			SessionTreePrompted: true,
			TurnBundles: []TurnBundle{{
				Turn:  1,
				Reply: parsedReply(reply("<working_memory>\nturn one\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"one\")")),
			}},
		},
		runtime: staticRuntimeForOverview(&session.Overview{
			Graph:         g,
			AgentStatuses: map[session.ID]llmreply.AgentStatus{},
		}),
	}

	a.local.TurnBundles[0].DurableDeltas = []DurableDeltaEntry{{
		Turn: 1,
		Seq:  1,
		Update: action.DurablePayload{
			Method:     action.DurableMethodAcceptDecision,
			DecisionID: "DEC-1",
			Text:       "persist durable update history",
			Basis:      "later requests still need this context",
		},
	}}

	req1 := a.buildLLMRequest(t.Context())
	msgs1 := assemblePromptMessages(a.overview(), a.sessionID, req1)
	if !messagesContain(msgs1, "## Durable Update", "persist durable update history") {
		t.Fatalf("expected first request to include durable update history, got %#v", msgs1)
	}

	a.local.CurrentTurn = 2
	a.local.TurnBundles = append(a.local.TurnBundles, TurnBundle{
		Turn:  2,
		Reply: parsedReply(reply("<working_memory>\nturn two\n</working_memory>\n<status>\n<state>working</state>\n<summary>two</summary>\n</status>\n<speech>two</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"two\")")),
	})
	req2 := a.buildLLMRequest(t.Context())
	msgs2 := assemblePromptMessages(a.overview(), a.sessionID, req2)
	if !messagesContain(msgs2, "## Durable Update", "persist durable update history") {
		t.Fatalf("expected second request to keep first-turn durable update history, got %#v", msgs2)
	}

	a.local.CurrentTurn = 3
	a.local.TurnBundles = append(a.local.TurnBundles, TurnBundle{
		Turn:  3,
		Reply: parsedReply(reply("<working_memory>\nturn three\n</working_memory>\n<status>\n<state>working</state>\n<summary>three</summary>\n</status>\n<speech>three</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"three\")")),
	})
	req3 := a.buildLLMRequest(t.Context())
	msgs3 := assemblePromptMessages(a.overview(), a.sessionID, req3)
	if !messagesContain(msgs3, "## Durable Update", "persist durable update history") {
		t.Fatalf("expected third request to keep first-turn durable update history, got %#v", msgs3)
	}
}

func TestBuildPromptMessages_FinalOutputPromptRemainsSeparated(t *testing.T) {
	msgs := buildPromptFixtureMessages(t)
	var outputMsg string
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.PlainText(), "# Output") {
			outputMsg = msg.PlainText()
			break
		}
	}
	if outputMsg == "" {
		t.Fatalf("missing final output prompt, got %#v", msgs)
	}
	if !strings.Contains(outputMsg, "You MUST output exactly one XML-like `<reply>` block.") || !strings.Contains(outputMsg, "exactly one `<state>...</state>`") || !strings.Contains(outputMsg, "exactly one `<target>...</target>`") || !strings.Contains(outputMsg, "<script lang=\"starlark\">...</script>") {
		t.Fatalf("final developer message missing output guidance, got:\n%s", outputMsg)
	}
	if !strings.Contains(outputMsg, "You MUST use one `<speak>...</speak>` block to reply to the user.") {
		t.Fatalf("final developer message should require speak block when the current round has user input, got:\n%s", outputMsg)
	}
	if !strings.Contains(outputMsg, "Every protocol tag must be on its own line") || !strings.Contains(outputMsg, "`</speak>`") {
		t.Fatalf("final developer message should explain standalone-tag semantics, got:\n%s", outputMsg)
	}
	if strings.Contains(outputMsg, "If state is `idle`, `finished`, or `request_decision`") || strings.Contains(outputMsg, "If state is `working`, `<speak>...</speak>` is optional") {
		t.Fatalf("final developer message should replace the old speak rules when the current round has user input, got:\n%s", outputMsg)
	}
	if strings.Contains(outputMsg, "# Starlark Runtime") || strings.Contains(outputMsg, "# General") {
		t.Fatalf("final developer message should exclude policy/runtime/legacy protocol wording, got:\n%s", outputMsg)
	}
}

func TestBuildDeveloperReturnFormatPrompt_ResponsesProtocolSwitchesOutputGuidance(t *testing.T) {
	output, err := llmprompt.BuildDeveloperReturnFormatPrompt(llmreply.ProtocolResponsesJSON, true)
	if err != nil {
		t.Fatalf("BuildDeveloperReturnFormatPrompt: %v", err)
	}
	if !strings.Contains(output, "Return exactly one JSON object for this turn.") {
		t.Fatalf("missing responses guidance, got:\n%s", output)
	}
	if !strings.Contains(output, "Allowed top-level keys: `state`, `target`, `speak`, `script`.") || !strings.Contains(output, "\"state\": \"working\"") {
		t.Fatalf("responses output should describe structured json reply, got:\n%s", output)
	}
	if !strings.Contains(output, "\"target\": \"implementing nonce validation in the login flow\"") || !strings.Contains(output, "\"speak\": \"I will read the current login handler") {
		t.Fatalf("responses output should reuse the shared exact example values, got:\n%s", output)
	}
	if !strings.Contains(output, "\\nif err:\\n") || !strings.Contains(output, "code.apply_patch(content=r\\\"\\\"\\\"*** Begin Patch") {
		t.Fatalf("responses output should render the shared script example as escaped JSON, got:\n%s", output)
	}
	if strings.Contains(output, "Return plain assistant text only.") || strings.Contains(output, "```starlark") {
		t.Fatalf("responses output should not describe freeform text plus fenced code, got:\n%s", output)
	}
	if strings.Contains(output, "llmreply.LLMReply") || strings.Contains(output, "<reply>") {
		t.Fatalf("responses output should not leak internal protocol metadata or xml tags, got:\n%s", output)
	}
}

func messagesContain(messages []session.LLMMessage, needles ...string) bool {
	for _, msg := range messages {
		match := true
		for _, needle := range needles {
			if !strings.Contains(msg.PlainText(), needle) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestBuildDeveloperReturnFormatPrompt_WithoutPendingUserMessagesKeepsDefaultSpeakRules(t *testing.T) {
	rendered, err := llmprompt.BuildDeveloperReturnFormatPrompt(llmreply.ProtocolXMLReply, false)
	if err != nil {
		t.Fatalf("BuildDeveloperReturnFormatPrompt: %v", err)
	}
	if !strings.Contains(rendered, "If state is `idle`, `finished`, or `request_decision`, you MUST include one `<speak>...</speak>` block.") {
		t.Fatalf("expected default idle/finished/request_decision speak rule, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "If state is `working`, `<speak>...</speak>` is optional.") {
		t.Fatalf("expected default working-state speak rule, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Every protocol tag must be on its own line") || !strings.Contains(rendered, "`</speak>`") {
		t.Fatalf("expected standalone-tag guidance, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "You MUST use one `<speak>...</speak>` block to reply to the user.") {
		t.Fatalf("did not expect forced user-reply speak wording without pending user messages, got:\n%s", rendered)
	}
}

func TestBuildDeveloperReturnFormatPrompt_RejectsInvalidReplyProtocol(t *testing.T) {
	_, err := llmprompt.BuildDeveloperReturnFormatPrompt(llmreply.Protocol("responses"), false)
	if err == nil || !strings.Contains(err.Error(), "invalid reply protocol") {
		t.Fatalf("err=%v", err)
	}
}

func TestHasPendingUserMessages_OnlyTriggersForUnansweredFutureTurn(t *testing.T) {
	if !llmprompt.HasPendingUserMessages(LocalContext{
		CurrentTurn: 2,
		TurnBundles: []TurnBundle{
			{Turn: 1, UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("older")}}}, Reply: parsedReply(reply("<working_memory>\nolder\n</working_memory>\n<status>\n<state>idle</state>\n<summary>done</summary>\n</status>\n<speech>done</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"))},
			{Turn: 3, UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("new user input")}}}},
		},
	}) {
		t.Fatal("expected pending user messages in an unanswered future turn")
	}

	if llmprompt.HasPendingUserMessages(LocalContext{
		CurrentTurn: 2,
		TurnBundles: []TurnBundle{
			{Turn: 2, UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("already handled in current turn")}}}, Reply: parsedReply(reply("<working_memory>\nhandled\n</working_memory>\n<status>\n<state>idle</state>\n<summary>done</summary>\n</status>\n<speech>done</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"))},
			{Turn: 3, UserMessages: []TurnUserMessage{{Parts: []content.Part{content.TextPart("already answered")}}}, Reply: parsedReply(reply("<working_memory>\nanswered\n</working_memory>\n<status>\n<state>idle</state>\n<summary>reply</summary>\n</status>\n<speech>reply</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"))},
		},
	}) {
		t.Fatal("did not expect answered turns to count as pending user messages")
	}
}

func TestBuildConversationHistoryMessages_MultiplePendingSayShareOneDeveloperHistoryBlock(t *testing.T) {
	lc := LocalContext{
		CurrentTurn: 1,
		TurnBundles: []TurnBundle{
			{
				Turn:  1,
				Reply: parsedReply(reply("<working_memory>\nolder\n</working_memory>\n<status>\n<state>working</state>\n<summary>older</summary>\n</status>\n<speech>older</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"older\")")),
			},
			{
				Turn: 2,
				UserMessages: []TurnUserMessage{
					{Parts: []content.Part{content.TextPart("first pending")}},
					{Parts: []content.Part{content.TextPart("second pending")}},
				},
			},
		},
	}

	msgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: session.NewGraph()}, 1, lc, llmreply.ProtocolXMLReply, nil)
	joined := ""
	for _, msg := range msgs {
		joined += "\n---\n" + msg.Role + "\n" + msg.PlainText()
	}

	if strings.Count(joined, "# Script Output\n(empty)") > 1 {
		t.Fatalf("expected at most one empty script-output block around grouped pending says, got:\n%s", joined)
	}
	if !strings.Contains(joined, "first pending") || !strings.Contains(joined, "second pending") {
		t.Fatalf("expected both pending says in history, got:\n%s", joined)
	}
}

func TestBuildPromptMessages_FirstRequestSkipsRedundantStatusUpdate(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus", Children: []session.ID{2}})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusPending, Summary: "child", Parent: ptrSessionID(1)})

	groups := NewPermissionGroupsDefault()

	a := &Agent{
		sessionID:        1,
		permissionGroups: groups,
		local:            LocalContext{},
		runtime: staticRuntimeForOverview(&session.Overview{
			Graph:         g,
			AgentStatuses: map[session.ID]llmreply.AgentStatus{2: {State: llmreply.StateIdle, Target: "waiting"}},
		}),
	}

	req := a.buildLLMRequest(t.Context())
	msgs := assemblePromptMessages(a.overview(), a.sessionID, req)
	for _, msg := range msgs {
		if msg.Role != "developer" {
			continue
		}
		if strings.Contains(msg.PlainText(), "## Session Tree Update") || strings.Contains(msg.PlainText(), "## Durable Update") || strings.Contains(msg.PlainText(), "## Plan Update") || strings.Contains(msg.PlainText(), "### Session Tree Status") || strings.Contains(msg.PlainText(), "### Current Child Status") {
			t.Fatalf("first request should not add a redundant status update block, got:\n%s", msg.PlainText())
		}
	}
	if !a.local.SessionTreePrompted {
		t.Fatalf("first request should mark the session tree as already prompted")
	}
}

func TestBuildPromptMessages_AfterInitialSessionsPutsStatusUpdatesIntoHistory(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus", Children: []session.ID{2}})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusPending, Summary: "child", Parent: ptrSessionID(1)})

	groups := NewPermissionGroupsDefault()

	a := &Agent{
		sessionID:        1,
		permissionGroups: groups,
		local: LocalContext{
			CurrentTurn:         1,
			SessionTreePrompted: true,
			StatusUpdates:       StatusUpdateState{Sessions: true},
			TurnBundles: []TurnBundle{{
				Turn:  1,
				Reply: parsedReply(reply("<working_memory>\nprevious turn\n</working_memory>\n<status>\n<state>working</state>\n<summary>continue</summary>\n</status>\n<speech>continuing</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"ok\")")),
			}},
		},
		runtime: staticRuntimeForOverview(&session.Overview{
			Graph:         g,
			AgentStatuses: map[session.ID]llmreply.AgentStatus{2: {State: llmreply.StateIdle, Target: "waiting"}},
		}),
	}

	req := a.buildLLMRequest(t.Context())
	msgs := assemblePromptMessages(a.overview(), a.sessionID, req)
	found := false
	for _, msg := range msgs {
		if msg.Role == "developer" && strings.Contains(msg.PlainText(), "## Session Tree Update") {
			found = true
			if !strings.Contains(msg.PlainText(), "# Script Output") || !strings.Contains(msg.PlainText(), "### Session Tree Status") {
				t.Fatalf("expected session-tree status update inside history developer message, got:\n%s", msg.PlainText())
			}
			break
		}
	}
	if !found {
		t.Fatalf("expected status update history block after the initial session tree prompt has already been sent, got %#v", msgs)
	}
}

func TestBuildDeveloperStatusUpdatePrompt_RendersOnlyChangedPlan(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperStatusUpdatePrompt(&session.Overview{Graph: g}, 1, LocalContext{
		SessionTreePrompted: true,
		StatusUpdates:       StatusUpdateState{Plan: true},
		PlanState: PlanState{
			Items: []PlanItemState{
				{Step: "inspect auth flow", Status: "InProgress"},
				{Step: "edit nonce validation", Status: "Pending"},
			},
		},
	}, promptPermissionSnapshotPtr(NewPermissionGroupsDefault()))
	if !strings.Contains(rendered, "# Plan Update") || !strings.Contains(rendered, "1. [InProgress] inspect auth flow") {
		t.Fatalf("expected plan-only status update, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "# Session Tree Update") || strings.Contains(rendered, "# Durable Update") {
		t.Fatalf("plan-only status update should not render unrelated sections, got:\n%s", rendered)
	}
}

func TestBuildDeveloperContextPrompt_HidesSessionTreeWithoutSessionPermission(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	groups := NewPermissionGroupsDefault()
	groups.Deny(PermissionGroupSession)

	rendered := llmprompt.BuildDeveloperContextPrompt(&session.Overview{Graph: g}, 1, promptPermissionSnapshotPtr(groups))
	if strings.TrimSpace(rendered) != "" {
		t.Fatalf("expected no session tree without session permission, got:\n%s", rendered)
	}
}

func TestBuildDeveloperContextPrompt_RendersSessionTreeWithSessionPermission(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusPending, Summary: "child", Parent: ptrSessionID(1)})

	rendered := llmprompt.BuildDeveloperContextPrompt(&session.Overview{Graph: g}, 1, promptPermissionSnapshotPtr(NewPermissionGroupsSupervisor()))
	if !strings.Contains(rendered, "## Session Tree") || !strings.Contains(rendered, "**FOCUS**") {
		t.Fatalf("expected session tree content with heading, got:\n%s", rendered)
	}
}

func TestBuildDeveloperStatusUpdatePrompt_HidesSessionTreeUpdateWithoutSessionPermission(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	groups := NewPermissionGroupsDefault()
	groups.Deny(PermissionGroupSession)

	rendered := llmprompt.BuildDeveloperStatusUpdatePrompt(&session.Overview{Graph: g}, 1, LocalContext{
		SessionTreePrompted: true,
		StatusUpdates:       StatusUpdateState{Sessions: true},
	}, promptPermissionSnapshotPtr(groups))
	if strings.Contains(rendered, "Session Tree Update") {
		t.Fatalf("expected no session tree update without session permission, got:\n%s", rendered)
	}
}

func TestAgentBuildDeveloperContextPrompt_UsesAgentPermissionGroups(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusPending, Summary: "child", Parent: ptrSessionID(1)})

	worker := &Agent{permissionGroups: NewPermissionGroupsWorker()}
	if rendered := llmprompt.BuildDeveloperContextPrompt(&session.Overview{Graph: g}, 1, promptPermissionSnapshotPtr(worker.permissionGroups)); strings.TrimSpace(rendered) != "" {
		t.Fatalf("expected worker context prompt to hide session tree, got:\n%s", rendered)
	}

	supervisor := &Agent{permissionGroups: NewPermissionGroupsSupervisor()}
	rendered := llmprompt.BuildDeveloperContextPrompt(&session.Overview{Graph: g}, 1, promptPermissionSnapshotPtr(supervisor.permissionGroups))
	if !strings.Contains(rendered, "## Session Tree") || !strings.Contains(rendered, "**FOCUS**") {
		t.Fatalf("expected supervisor context prompt to include session tree, got:\n%s", rendered)
	}
}

func TestAgentBuildConversationHistoryMessages_UsesAgentPermissionGroups(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus", Children: []session.ID{2}})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusPending, Summary: "child", Parent: ptrSessionID(1)})

	lc := LocalContext{
		CurrentTurn:         1,
		SessionTreePrompted: true,
		StatusUpdates:       StatusUpdateState{Sessions: true},
		TurnBundles: []TurnBundle{{
			Turn:  1,
			Reply: parsedReply(reply("<working_memory>\nturn one\n</working_memory>\n<status>\n<state>working</state>\n<summary>one</summary>\n</status>\n<speech>one</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"one\")")),
		}},
	}

	worker := &Agent{permissionGroups: NewPermissionGroupsWorker()}
	workerMsgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: g}, 1, lc, llmreply.ProtocolXMLReply, promptPermissionSnapshotPtr(worker.permissionGroups))
	for _, msg := range workerMsgs {
		if strings.Contains(msg.PlainText(), "## Session Tree Update") {
			t.Fatalf("expected worker history to hide session tree update, got:\n%s", msg.PlainText())
		}
	}

	supervisor := &Agent{permissionGroups: NewPermissionGroupsSupervisor()}
	supervisorMsgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: g}, 1, lc, llmreply.ProtocolXMLReply, promptPermissionSnapshotPtr(supervisor.permissionGroups))
	foundSessionTreeUpdate := false
	for _, msg := range supervisorMsgs {
		if strings.Contains(msg.PlainText(), "## Session Tree Update") {
			foundSessionTreeUpdate = true
		}
	}
	if !foundSessionTreeUpdate {
		t.Fatalf("expected supervisor history to include session tree update, got %#v", supervisorMsgs)
	}
}

func TestRenderSessions_MasksNonFocusAndNonChildIDs(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusPending, Summary: "root", Children: []session.ID{2, 4}})
	_ = g.Add(&session.Session{ID: 2, Status: session.StatusRunning, Summary: "focus", Parent: ptrSessionID(1), Children: []session.ID{3}})
	_ = g.Add(&session.Session{ID: 3, Status: session.StatusPending, Summary: "child pending", Parent: ptrSessionID(2)})
	_ = g.Add(&session.Session{ID: 4, Status: session.StatusAborted, Summary: "sibling", Parent: ptrSessionID(1)})
	_ = g.Add(&session.Session{ID: 5, Status: session.StatusPending, Summary: "other root"})

	rendered := llmprompt.RenderSessionTree(&session.Overview{Graph: g}, 2)
	want := []string{
		"- [?] (pending) root",
		"- [2] **FOCUS** (running) focus",
		"- [3] (pending) child pending",
		"- [?] (aborted) sibling",
		"- [?] (pending) other root",
	}
	for _, w := range want {
		if !strings.Contains(rendered, w) {
			t.Fatalf("rendered tree missing %q in:\n%s", w, rendered)
		}
	}
	if strings.Contains(rendered, "[1]") || strings.Contains(rendered, "[4]") || strings.Contains(rendered, "[5]") {
		t.Fatalf("rendered tree should mask non-focus and non-child ids, got:\n%s", rendered)
	}
}

func TestRenderLocalContext_MarkdownStyle(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus", Children: []session.ID{3, 9}})
	_ = g.Add(&session.Session{ID: 3, Status: session.StatusRunning, Summary: "queued", Parent: ptrSessionID(1)})
	_ = g.Add(&session.Session{ID: 9, Status: session.StatusPending, Summary: "running child", Parent: ptrSessionID(1)})
	lc := LocalContext{
		SelfStatus:         llmreply.AgentStatus{State: llmreply.StateIdle, Target: "done with current step\nwaiting"},
		CurrentTurn:        3,
		ActionUpdatedTurns: map[uint64]uint64{1: 3, 7: 1},
		TurnBundles: []TurnBundle{
			{
				Turn:  1,
				Reply: spokenReply("older reply transcript"),
				ActionEvents: []ActionEventEntry{
					{
						ActionID:   7,
						Kind:       string(action.KindApplyPatch),
						Name:       "apply_patch",
						Visibility: string(action.VisibilityEphemeral),
						EventKind:  ActionEventKindResult,
						Status:     "errored",
						Summary:    "apply_patch failed\n\nProblem:\na patch hunk could not be located in the current file content\n\nDetails:\nfoo.txt: failed to locate hunk 1\nexpected context:\n-old\nnearby lines:\n>1|new\n\nHow to fix:\n- Read the target file again before writing a new patch.",
						Display:    "apply_patch failed\n\nProblem:\na patch hunk could not be located in the current file content\n\nDetails:\nfoo.txt: failed to locate hunk 1\nexpected context:\n-old\nnearby lines:\n>1|new\n\nHow to fix:\n- Read the target file again before writing a new patch.",
						Turn:       1,
						Seq:        1,
					},
				},
			},
			{
				Turn:  3,
				Reply: parsedReply(reply("<working_memory>\ncurrent turn memory\n</working_memory>\n<status>\n<state>idle</state>\n<summary>queued</summary>\n</status>\n<speech>waiting for parent reply</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>")),
				ActionEvents: []ActionEventEntry{
					{
						ActionID:   1,
						Kind:       string(action.KindFilesystem),
						Name:       "filesystem",
						Visibility: string(action.VisibilityAttached),
						EventKind:  ActionEventKindResult,
						Status:     "completed",
						Summary:    "filesystem.pin \"go.mod\" lines 1-2",
						Display:    "path: go.mod\ncontent:\n```\n1|module github.com/nox\n2|go 1.25\n```",
						Turn:       3,
						Seq:        2,
					},
				},
			},
		},
		NextHistorySeq: 2,
		LLMParseErrors: []string{"bad format"},
	}

	rendered := llmprompt.RenderLocalContext(&session.Overview{Graph: g, AgentStatuses: map[session.ID]llmreply.AgentStatus{3: {State: llmreply.StateWorking}}}, 1, lc)
	want := []string{
		"### Self Status",
		"- state: `idle`",
		"- target: done with current step\\nwaiting",
		"### Child Status",
		"- session 3: state=`working`; target=queued",
		"- session 9: state=`pending`; target=running child",
		"### Work Log",
		"> result: filesystem; status=`completed`; filesystem.pin \"go.mod\" lines 1-2",
		"path: go.mod",
		"1|module github.com/nox",
		"```",
		"> result: apply_patch; status=`errored`; apply_patch failed",
		"apply_patch failed",
		"Problem:",
		"a patch hunk could not be located in the current file content",
		"Details:",
		"foo.txt: failed to locate hunk 1",
		"How to fix:",
		"### Parse Errors of Your Last Output",
	}
	for _, w := range want {
		if !strings.Contains(rendered, w) {
			t.Fatalf("rendered LocalContext missing %q in:\n%s", w, rendered)
		}
	}
	if strings.Contains(rendered, `{"`) {
		t.Fatalf("rendered LocalContext should be markdown-style, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "Dialogue History") {
		t.Fatalf("rendered LocalContext should not include dialogue history, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "### Previous Turn Working Memory") {
		t.Fatalf("rendered LocalContext should not include working memory, got:\n%s", rendered)
	}
}

func TestSummarizeTurnPatchUpdates_IncludesFailedApplyPatchResults(t *testing.T) {
	items := []ActionEventEntry{
		{
			ActionID:  1,
			EventKind: ActionEventKindResult,
			Kind:      string(action.KindApplyPatch),
			Output: map[string]any{
				"results": []map[string]any{
					{"path": "good.txt", "err": ""},
					{"path": "bad.txt", "err": "apply_patch failed: context mismatch"},
				},
				"diff": strings.Join([]string{
					"*** Begin Patch",
					"*** Update File: good.txt",
					"@@",
					"-old",
					"+new",
					"*** End Patch",
				}, "\n"),
			},
		},
	}

	got := llmprompt.SummarizeTurnPatchUpdates(items)
	want := []string{
		"good.txt: +1 -1",
		"bad.txt: context mismatch",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("unexpected patch summaries: got %v want %v", got, want)
	}
}

func TestSummarizeTurnPatchUpdates_KeepsSuccessfulEntriesAlongsideFailures(t *testing.T) {
	items := []ActionEventEntry{
		{
			ActionID:  1,
			EventKind: ActionEventKindResult,
			Kind:      string(action.KindApplyPatch),
			Output: map[string]any{
				"results": []map[string]any{
					{"path": "ok.txt", "err": ""},
					{"path": "bad.txt", "err": `apply_patch: bad.txt: open D:\Projects\Go`},
				},
				"diff": strings.Join([]string{
					"*** Begin Patch",
					"*** Update File: ok.txt",
					"@@",
					"-old",
					"+new",
					"*** End Patch",
				}, "\n"),
			},
		},
	}

	got := llmprompt.SummarizeTurnPatchUpdates(items)
	want := []string{
		"ok.txt: +1 -1",
		"bad.txt: path not found",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("unexpected patch summaries: got %v want %v", got, want)
	}
}

func TestSummarizeTurnPatchUpdates_KeepsDuplicatePathsAsSeparateEntries(t *testing.T) {
	items := []ActionEventEntry{
		{
			ActionID:  1,
			EventKind: ActionEventKindResult,
			Kind:      string(action.KindApplyPatch),
			Output: map[string]any{
				"results": []map[string]any{
					{"path": "tes1t/a.txt", "err": "apply_patch: tes1t/a.txt: failed to locate hunk 1"},
					{"path": "test/a.txt", "err": ""},
					{"path": "test/a.txt", "err": ""},
					{"path": "test", "err": `apply_patch: test: read D:\Projects\Go`},
				},
				"diff": strings.Join([]string{
					"*** Begin Patch",
					"*** Update File: tes1t/a.txt",
					"@@",
					"-TODO filesystem alpha",
					"+DONE filesystem alpha",
					"*** Update File: test/a.txt",
					"@@",
					"-TODO filesystem alpha",
					"+DONE filesystem alpha",
					"*** Update File: test/a.txt",
					"@@",
					"-DONE filesystem alpha",
					"+TODO filesystem alpha",
					"*** Update File: test",
					"@@",
					"-TODO filesystem alpha",
					"+DONE filesystem alpha",
					"*** End Patch",
				}, "\n"),
			},
		},
	}

	got := llmprompt.SummarizeTurnPatchUpdates(items)
	want := []string{
		"tes1t/a.txt: failed to locate hunk",
		"test/a.txt: +1 -1",
		"test/a.txt: +1 -1",
		"test: path not found",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("unexpected patch summaries: got %v want %v", got, want)
	}
}

func TestApplyPatchTurnFailureSummary_KeepsOnlyShortProblem(t *testing.T) {
	got := llmprompt.ApplyPatchTurnFailureSummary("apply_patch: test/a.txt: failed to locate hunk 1\\nsearch started near file line 1\\nlast matched: (none)\\nexpected line: TODO filesystem alpha\\nno lines in this hunk matched the current file content")
	if got != "failed to locate hunk" {
		t.Fatalf("unexpected failure summary: %q", got)
	}
}

func TestApplyPatchTurnFailureSummary_PreservesWindowsPathError(t *testing.T) {
	got := llmprompt.ApplyPatchTurnFailureSummary(`apply_patch: test21/a.txt: open D:\Projects\Go: The system cannot find the path specified.`)
	if got != "path not found" {
		t.Fatalf("unexpected failure summary: %q", got)
	}
}

func TestApplyPatchTurnFailureSummary_StripsOpenWindowsPathPrefixWithoutSystemSuffix(t *testing.T) {
	got := llmprompt.ApplyPatchTurnFailureSummary(`apply_patch: tes1t/a.txt: open D:\Projects\Go`)
	if got != "path not found" {
		t.Fatalf("unexpected failure summary: %q", got)
	}
}

func TestApplyPatchTurnFailureSummary_StripsReadWindowsPathPrefix(t *testing.T) {
	got := llmprompt.ApplyPatchTurnFailureSummary(`apply_patch: test: read D:\Projects\Go`)
	if got != "path not found" {
		t.Fatalf("unexpected failure summary: %q", got)
	}
}

func TestSummarizeTurnPatchUpdates_FallsBackToFailedForUnknownReason(t *testing.T) {
	items := []ActionEventEntry{
		{
			ActionID:  1,
			EventKind: ActionEventKindResult,
			Kind:      string(action.KindApplyPatch),
			Output: map[string]any{
				"results": []map[string]any{
					{"path": "mystery.txt", "err": ""},
				},
			},
		},
	}

	got := llmprompt.SummarizeTurnPatchUpdates(items)
	want := []string{"mystery.txt: failed"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("unexpected patch summaries: got %v want %v", got, want)
	}
}

func TestRenderAvailableActions_TerminalExamplesUseDirectInputFields(t *testing.T) {
	groups := NewPermissionGroupsDefault()

	actions := llmprompt.RenderAvailableActions(promptPermissionSnapshotPtr(groups), llmreply.ProtocolXMLReply)
	if !strings.Contains(actions, "## Script Rules") || !strings.Contains(actions, "## Nox Built-in Libraries") {
		t.Fatalf("runtime docs should expose the current top-level sections, got:\n%s", actions)
	}
	if !strings.Contains(actions, "pattern: str") || !strings.Contains(actions, "ranges: list[(int, int)]") {
		t.Fatalf("library docs should describe parameter types, got:\n%s", actions)
	}
	if !strings.Contains(actions, "### quota") || !strings.Contains(actions, "`quota.*` calls do not consume any quota.") {
		t.Fatalf("quota library docs should describe unlimited inspection calls, got:\n%s", actions)
	}
	if !strings.Contains(actions, "### plan") || !strings.Contains(actions, "plan.create(items: list[str]) -> err: str") || !strings.Contains(actions, "plan.update(step: int, status: str) -> err: str") {
		t.Fatalf("plan library docs should describe create/update, got:\n%s", actions)
	}
	if !strings.Contains(actions, "code.apply_patch(content: str) -> (results: list[(path: str, path_exists: bool, err: str)], err: str)") {
		t.Fatalf("code library docs should expose apply_patch, got:\n%s", actions)
	}
	if !strings.Contains(actions, "Quick pick:") || !strings.Contains(actions, "Common patch workflow: read the full area you plan to edit -> `code.apply_patch(...)` -> if `err == \"\"`, continue or run tests; if `err != \"\"`, inspect per-file patch errors and immediately use `fs.match_context(...)` or `fs.read(...)` on the failed file paths before retrying.") {
		t.Fatalf("code library docs should include apply_patch quick-pick retry guidance, got:\n%s", actions)
	}
	if !strings.Contains(actions, "- `code.apply_patch(content: str) -> (results: list[(path: str, path_exists: bool, err: str)], err: str)`: applies a full `*** Begin Patch` document and executes file blocks independently, so one file miss does not discard other file blocks. Use raw triple-quoted strings: `r\"\"\"...\"\"\"`. Do NOT use plain `\"\"\"...\"\"\"`.") {
		t.Fatalf("code library docs should require raw triple quotes, got:\n%s", actions)
	}
	if !strings.Contains(actions, "Each tuple reports the block's source `path`, whether that path existed before that block ran, and that block's own `err`. The final `err` is still used for whole-document failures and aggregated partial-failure signaling.") {
		t.Fatalf("code library docs should explain multi-patch retry flow, got:\n%s", actions)
	}
	if !strings.Contains(actions, "code.transcode(path: str, encoding: str) -> (changed: bool, err: str)") || !strings.Contains(actions, "Available encodings: `utf-8`, `utf-8-bom`, `utf-16le`, `utf-16le-bom`, `utf-16be`, `utf-16be-bom`, `gbk`.") {
		t.Fatalf("code library docs should expose transcode plus supported encodings, got:\n%s", actions)
	}
	if !strings.Contains(actions, "## Script Rules") || !strings.Contains(actions, "Methods that may fail return zero or more normal values followed by `err: str` as the last return value.") {
		t.Fatalf("starlark runtime docs should explain value-return semantics, got:\n%s", actions)
	}
	if !strings.Contains(actions, "If a failed call is severe and should stop the script, call `fail(err)` yourself.") || !strings.Contains(actions, "Within the step budget and method quotas, prefer executing as much independent useful work as you can in one script.") {
		t.Fatalf("starlark runtime docs should describe command semantics, and execution guidance, got:\n%s", actions)
	}
	if !strings.Contains(actions, "### log") || !strings.Contains(actions, "`print(...)` is redirected to `log.print(...)` with the same defaults as `log.medium(...)`.") || !strings.Contains(actions, "- `log.print(text: str, head: int = 160, tail: int = 160, delay_drop: bool = False)`: appends script output with explicit head/tail keep hints and an optional flag that delays whole-entry dropping until after non-delayed logs are dropped.") || !strings.Contains(actions, "- `log.long(text: str, head: int = 640, tail: int = 640)`: use for file excerpts, diffs, or larger context blocks that should keep a wider head and tail.") || !strings.Contains(actions, "- `log.attach(name: str, detail: str = \"auto\") -> err: str`: appends an already imported image or PDF from the current session's named assets into this script step's non-text output so the next turn can consume it. For images, `detail` maps to the image detail hint.") || !strings.Contains(actions, "Quick pick: use `log.short(...)` for brief status, `log.medium(...)` for ordinary progress, `log.long(...)` for file content or multi-line context, and `log.error(...)` for failures or blockers.") {
		t.Fatalf("log docs should explain unified script log truncation controls, got:\n%s", actions)
	}
	if !strings.Contains(actions, "### asset") ||
		!strings.Contains(actions, "Use `asset` when you want to make a workspace PDF or image directly viewable in the conversation, instead of only reading it as plain text or command output.") ||
		!strings.Contains(actions, "Think of imported assets as session references: import the file once with a stable `name`, then use `log.attach(name=...)` whenever you want to directly look at that PDF or image.") ||
		!strings.Contains(actions, "asset.import_image(path: str, name: str) -> (meta: dict, err: str)") ||
		!strings.Contains(actions, "asset.import_pdf(path: str, name: str) -> (meta: dict, err: str)") ||
		!strings.Contains(actions, "asset.list() -> list[dict]") ||
		!strings.Contains(actions, "asset.remove(name: str) -> err: str") ||
		!strings.Contains(actions, "Need to directly look at a PDF: `asset.import_pdf(...)` -> `log.attach(...)`.") ||
		!strings.Contains(actions, "Need to directly inspect an image: `asset.import_image(...)` -> `log.attach(...)`.") {
		t.Fatalf("asset docs should describe attachment-first usage guidance, got:\n%s", actions)
	}
	if !strings.Contains(actions, "term.exec(terminal_type: str, cmd: str, args: list[str], cwd: str = \".\", env_allowlist: list[str] = [], timeout: str = \"30s\") -> (exit_code: int, stdout: str, stderr: str, timed_out: bool, err: str)") || !strings.Contains(actions, "term.run(terminal_type: str, content: str) -> (pid: int, err: str)") || !strings.Contains(actions, "term.wait(pid: int, duration: str) -> (text: str, running: bool, err: str)") || !strings.Contains(actions, "term.write(pid: int, content: str) -> err: str") || !strings.Contains(actions, "term.tail(pid: int) -> (text: str, running: bool, err: str)") {
		t.Fatalf("terminal docs should use typed script signature, got:\n%s", actions)
	}
	if !strings.Contains(actions, "### web") || !strings.Contains(actions, "web.search(query: str, limit: int = 5, timeout: str = \"20s\") -> (results: list[dict], err: str)") || !strings.Contains(actions, "web.fetch(url: str, timeout: str = \"20s\", max_chars: int = 12000) -> (page: dict, err: str)") {
		t.Fatalf("web docs should use typed script signatures, got:\n%s", actions)
	}
	if !strings.Contains(actions, "splice leading tabs in with `\"\\t\"` string concatenation") {
		t.Fatalf("apply_patch docs should explain how to preserve literal tabs in raw patch strings, got:\n%s", actions)
	}
	if !strings.Contains(actions, "Prefer `term.exec(...)` for one-shot non-interactive commands.") || !strings.Contains(actions, "Always choose and pass the terminal type explicitly.") {
		t.Fatalf("terminal docs should require explicit terminal_type selection, got:\n%s", actions)
	}
	if !strings.Contains(actions, "When any command in a quota group pushes that shared usage past the group's limit, that command fails immediately with a quota error.") || !strings.Contains(actions, "`dangerous`: limit `3`; shared by `web.search`, `web.fetch`, `term.exec`, `term.run`, and `term.write`") {
		t.Fatalf("quota docs should describe the shared dangerous group, got:\n%s", actions)
	}
	if strings.Contains(actions, "`read_only`: limit `16`; shared by `fs.read`, and `fs.match_context`.") || strings.Contains(actions, "`quota.groups() -> list[str]`: returns shared quota groups such as `read_only`") {
		t.Fatalf("quota docs should no longer expose a read_only quota group, got:\n%s", actions)
	}
	if !strings.Contains(actions, "- Unlimited: `fs.find`, `fs.stat`, `fs.grep`, `fs.read`, `fs.match_context`, `fs.exists`, `log.*`, `plan.*`, `matcher.*`, `quota.*`, plus `term.wait`, `term.tail`, `term.status`, and `term.cancel`") {
		t.Fatalf("quota docs should document unlimited filesystem inspection methods, got:\n%s", actions)
	}
	if strings.Contains(actions, "Direct user approval is required before `term.run(...)` or `term.write(...)` is allowed to execute.") || strings.Contains(actions, "waits for approval if needed") {
		t.Fatalf("terminal docs should not mention approval requirement, got:\n%s", actions)
	}
	//if !strings.Contains(actions, "control.say(message: str, target_session_id: int) -> err: str") {
	//	t.Fatalf("control docs should use typed script signature, got:\n%s", actions)
	//}
	//if !strings.Contains(actions, "control.stop(target_session_id: int, reason: str = \"\") -> err: str") || !strings.Contains(actions, "control.interrupt(target_session_id: int, reason: str = \"\") -> err: str") {
	//	t.Fatalf("control stop/interrupt docs should require target_session_id, got:\n%s", actions)
	//}
	if strings.Contains(actions, "quota.snapshot()") || !strings.Contains(actions, "quota.methods() -> list[str]") || !strings.Contains(actions, "quota.groups() -> list[str]") {
		t.Fatalf("quota docs should expose library listing but not snapshot, got:\n%s", actions)
	}
}

func TestBuildDeveloperCurrentStatePrompt_ShowsEmptyDurableStateHint(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{}, promptToolAvailabilitySnapshot(NewPermissionGroupsDefault()), llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Current Durable State") {
		t.Fatalf("expected current durable state section, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "no durable state yet") || !strings.Contains(rendered, "durable commands") {
		t.Fatalf("expected empty durable state guidance, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Spoken Language:") || !strings.Contains(rendered, "set the language for `<speak>...</speak>` replies with `durable.spoken_language(...)`") || !strings.Contains(rendered, "default to the user's language unless the user explicitly requests another language") {
		t.Fatalf("expected spoken language reminder in empty durable state, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "# Current Unavailable Tools") {
		t.Fatalf("default permissions should not mark any Nox built-in library unavailable, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "### Running Work Snapshots") {
		t.Fatalf("did not expect removed snapshot section, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "## Current Active State") || strings.Contains(rendered, "### Session Tree Guide") || strings.Contains(rendered, "### Current Child Status") {
		t.Fatalf("expected current state prompt to only contain direct durable/plan blocks, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersPersistedSpokenLanguage(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	lc := LocalContext{}
	lc.DurableState.SpokenLanguage = "Chinese"
	if lc.DurableState.SpokenLanguage != "Chinese" {
		t.Fatalf("setup lost spoken language: %#v", lc.DurableState)
	}
	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, lc, promptToolAvailabilitySnapshot(NewPermissionGroupsDefault()), llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "Spoken Language:") || !strings.Contains(rendered, "- Chinese") {
		t.Fatalf("expected persisted spoken language, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "default to the user's language unless the user explicitly requests another language") {
		t.Fatalf("did not expect reminder when spoken language is already persisted, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersPlanState(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{
		PlanState: PlanState{
			Items: []PlanItemState{
				{Step: "inspect auth flow", Status: "InProgress"},
				{Step: "edit nonce validation", Status: "Pending"},
			},
		},
	}, promptToolAvailabilitySnapshot(NewPermissionGroupsDefault()), llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Current Durable State") || !strings.Contains(rendered, "# Current Plan") || !strings.Contains(rendered, "1. [InProgress] inspect auth flow") || !strings.Contains(rendered, "2. [Pending] edit nonce validation") {
		t.Fatalf("expected current plan rendering, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersMostRecentDeliveredSpeechWithTurnDistance(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{
		CurrentTurn: 4,
		TurnBundles: []TurnBundle{
			{Turn: 1, Reply: spokenReply("first delivered speech")},
			{Turn: 2},
			{Turn: 3, Reply: spokenReply("latest delivered speech")},
		},
	}, promptToolAvailabilitySnapshot(NewPermissionGroupsDefault()), llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Most Recent Delivered Speech (2 turns ago)") {
		t.Fatalf("missing delivered speech heading, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "latest delivered speech") {
		t.Fatalf("missing delivered speech content, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "first delivered speech") {
		t.Fatalf("expected only latest delivered speech, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersLatestDeliveredSpeechAcrossSilentTurns(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{
		CurrentTurn: 6,
		TurnBundles: []TurnBundle{
			{Turn: 1, Reply: spokenReply("old delivered speech")},
			{Turn: 2},
			{Turn: 3, Reply: spokenReply("most recent delivered speech")},
			{Turn: 4},
			{Turn: 5},
		},
	}, promptToolAvailabilitySnapshot(NewPermissionGroupsDefault()), llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Most Recent Delivered Speech (4 turns ago)") {
		t.Fatalf("missing delivered speech heading with silent-turn distance, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "most recent delivered speech") {
		t.Fatalf("missing latest delivered speech content, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "old delivered speech") {
		t.Fatalf("expected only the latest delivered speech across silent turns, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersUnavailableNoxBuiltInLibrariesFromSnapshot(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{}, []promptstate.ToolAvailabilityStatus{
		{Name: "web.search", Tool: "web", Operation: "search", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeUnavailable, RuntimeSummary: "search endpoint unreachable"},
		{Name: "term", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeUnavailable, RuntimeSummary: "terminal host not ready"},
		{Name: "math", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeAvailable},
		{Name: "json", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeAvailable},
	}, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Current Unavailable Tools") {
		fatal := "expected unavailable-tools block from fresh permissions, got:\n%s"
		t.Fatalf(fatal, rendered)
	}
	if !strings.Contains(rendered, "- web.search: search endpoint unreachable") || !strings.Contains(rendered, "- term: terminal host not ready") {
		t.Fatalf("expected denied built-in libraries to be listed, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "- math") || strings.Contains(rendered, "- json") {
		t.Fatalf("math/json are default built-ins and must not be marked unavailable, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersRestrictedToolsSeparatelyFromRuntimeFailures(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{}, []promptstate.ToolAvailabilityStatus{
		{Name: "term", Permission: promptstate.ToolPermissionDenied, PermissionSummary: "not permitted in this session", Runtime: promptstate.ToolRuntimeUnavailable, RuntimeSummary: "terminal host not ready"},
		{Name: "web.search", Tool: "web", Operation: "search", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeUnavailable, RuntimeSummary: "search endpoint unreachable"},
	}, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Current Restricted Tools") {
		t.Fatalf("expected restricted-tools block, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "- term: not permitted in this session") {
		t.Fatalf("expected denied tool to render as restricted, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "- term: terminal host not ready") {
		t.Fatalf("expected denied tool to avoid duplicate runtime-unavailable rendering, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "# Current Unavailable Tools") || !strings.Contains(rendered, "- web.search: search endpoint unreachable") {
		t.Fatalf("expected runtime-unavailable block to still render allowed tools, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_RendersCurrentDegradedTools(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := llmprompt.BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, LocalContext{}, []promptstate.ToolAvailabilityStatus{
		{Name: "log.attach", Tool: "log", Operation: "attach", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeDegraded, RuntimeSummary: "attached images become text markers for the current model"},
		{Name: "user_attachments", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeDegraded, RuntimeSummary: "pasted or imported PDFs are delivered as extracted text or text summaries for the current model"},
		{Name: "term", Permission: promptstate.ToolPermissionDenied, Runtime: promptstate.ToolRuntimeDegraded, RuntimeSummary: "should not render when denied"},
	}, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "# Current Degraded Tools") {
		t.Fatalf("expected degraded-tools block, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "- log.attach: attached images become text markers for the current model") {
		t.Fatalf("expected log.attach degradation summary, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "- user_attachments: pasted or imported PDFs are delivered as extracted text or text summaries for the current model") {
		t.Fatalf("expected user_attachments degradation summary, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "should not render when denied") {
		t.Fatalf("expected denied degraded tools to stay out of degraded block, got:\n%s", rendered)
	}
}

func TestPromptToolAvailabilitySnapshotFromRegistry_UsesWebSelfMaintainedAvailability(t *testing.T) {
	groups := NewPermissionGroupsDefault()
	groups.Allow(PermissionGroupWeb)

	registry := tool.NewRegistry()
	webTool := tool.Web{SearchURL: "://bad-url"}
	if err := registry.Register(webTool); err != nil {
		t.Fatalf("register web tool: %v", err)
	}
	_ = registry.Availability(t.Context())
	got := promptToolAvailabilitySnapshotFromRegistry(t.Context(), groups, registry)
	foundSearch := false
	foundFetch := false
	for _, item := range got {
		switch item.Name {
		case "web.search":
			foundSearch = true
			if item.Permission != promptstate.ToolPermissionAllowed {
				t.Fatalf("expected allowed web permission for web.search, got %#v", item)
			}
			if item.Runtime != promptstate.ToolRuntimeUnavailable {
				t.Fatalf("expected invalid web endpoint to mark web.search unavailable, got %#v", item)
			}
			if !strings.Contains(item.RuntimeSummary, "invalid search url") {
				t.Fatalf("expected web search failure summary, got %#v", item)
			}
			if strings.TrimSpace(item.RefreshedAt) == "" {
				t.Fatalf("expected refreshed timestamp, got %#v", item)
			}
		case "web.fetch":
			foundFetch = true
			if item.Runtime != promptstate.ToolRuntimeAvailable {
				t.Fatalf("expected web.fetch to remain available, got %#v", item)
			}
		}
	}
	if !foundSearch || !foundFetch {
		t.Fatalf("expected web.search and web.fetch availability entries, got %#v", got)
	}
}

func TestPreparePromptRequest_UsesRuntimeToolRegistryAvailability(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	registry := tool.NewRegistry()
	webTool := tool.Web{SearchURL: "://bad-url"}
	if err := registry.Register(webTool); err != nil {
		t.Fatalf("register web tool: %v", err)
	}
	_ = registry.Availability(t.Context())

	a := &Agent{
		sessionID:        1,
		permissionGroups: NewPermissionGroupsDefault(),
		local:            LocalContext{},
		runtime:          newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g, AgentStatuses: map[session.ID]llmreply.AgentStatus{}}}, registry),
	}

	req := a.preparePromptRequest(t.Context(), 0)
	foundSearch := false
	foundFetch := false
	for _, item := range req.ToolAvailability {
		switch item.Name {
		case "web.search":
			foundSearch = true
			if item.Permission != promptstate.ToolPermissionAllowed {
				t.Fatalf("expected runtime registry web.search permission to stay allowed, got %#v", item)
			}
			if item.Runtime != promptstate.ToolRuntimeUnavailable {
				t.Fatalf("expected runtime registry web.search availability failure, got %#v", item)
			}
			if !strings.Contains(item.RuntimeSummary, "invalid search url") {
				t.Fatalf("expected runtime-backed web.search summary, got %#v", item)
			}
		case "web.fetch":
			foundFetch = true
			if item.Runtime != promptstate.ToolRuntimeAvailable {
				t.Fatalf("expected runtime registry web.fetch availability, got %#v", item)
			}
		}
	}
	if !foundSearch || !foundFetch {
		t.Fatalf("expected web.search and web.fetch availability in request, got %#v", req.ToolAvailability)
	}
}

func TestPreparePromptRequest_MergesRuntimePromptToolAvailability(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rt := newTestAgentRuntimeWithOverview(&session.Overview{Graph: g, AgentStatuses: map[session.ID]llmreply.AgentStatus{}})
	rt.promptToolAvailabilityFunc = func(sid session.ID, base []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
		if sid != 1 {
			t.Fatalf("PromptToolAvailability sid=%d want 1", sid)
		}
		out := make([]promptstate.ToolAvailabilityStatus, len(base), len(base)+1)
		copy(out, base)
		out = append(out, promptstate.ToolAvailabilityStatus{
			Name:           "log.attach",
			Tool:           "log",
			Operation:      "attach",
			Permission:     promptstate.ToolPermissionAllowed,
			Runtime:        promptstate.ToolRuntimeDegraded,
			RuntimeSummary: "attached PDFs are delivered as extracted text or text summaries for the current model",
		})
		return out
	}
	a := &Agent{
		sessionID:        1,
		permissionGroups: NewPermissionGroupsDefault(),
		local:            LocalContext{},
		runtime:          rt,
	}

	req := a.preparePromptRequest(t.Context(), 0)
	found := false
	for _, item := range req.ToolAvailability {
		if item.Name != "log.attach" {
			continue
		}
		found = true
		if item.Runtime != promptstate.ToolRuntimeDegraded {
			t.Fatalf("expected runtime degraded log.attach, got %#v", item)
		}
		if !strings.Contains(item.RuntimeSummary, "attached PDFs are delivered as extracted text or text summaries") {
			t.Fatalf("unexpected runtime summary: %#v", item)
		}
	}
	if !found {
		t.Fatalf("expected runtime-added log.attach availability, got %#v", req.ToolAvailability)
	}
}

func TestPreparePromptRequest_UsesCachedRuntimeToolAvailabilityAfterRefresh(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	registry := tool.NewRegistry()
	fetchServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<html><body>fetch ok</body></html>`))
	}))
	defer fetchServer.Close()
	webTool := tool.Web{SearchURL: "://bad-url", FetchProbeURL: fetchServer.URL}
	if err := registry.Register(webTool); err != nil {
		t.Fatalf("register web tool: %v", err)
	}

	a := &Agent{
		sessionID:        1,
		permissionGroups: NewPermissionGroupsDefault(),
		local:            LocalContext{},
		runtime:          newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g, AgentStatuses: map[session.ID]llmreply.AgentStatus{}}}, registry),
	}

	_ = registry.RefreshAvailabilitySnapshot(t.Context())
	_ = a.preparePromptRequest(t.Context(), 0)
	req := a.preparePromptRequest(t.Context(), 0)
	foundSearch := false
	foundFetch := false
	for _, item := range req.ToolAvailability {
		switch item.Name {
		case "web.search":
			foundSearch = true
			if item.Runtime != promptstate.ToolRuntimeUnavailable {
				t.Fatalf("expected preparePromptRequest to use cached refreshed web.search availability, got %#v", item)
			}
		case "web.fetch":
			foundFetch = true
			if item.Runtime != promptstate.ToolRuntimeAvailable {
				t.Fatalf("expected preparePromptRequest to keep web.fetch available, got %#v", item)
			}
		}
	}
	if !foundSearch || !foundFetch {
		t.Fatalf("expected web.search and web.fetch availability in request, got %#v", req.ToolAvailability)
	}
}

func TestPreparePromptRequest_RefreshesRuntimeToolAvailabilityWithoutCache(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	registry := tool.NewRegistry()
	registry.SetAvailabilityRefreshPolicy(time.Hour, time.Hour)
	webTool := tool.Web{SearchURL: "://bad-url"}
	if err := registry.Register(webTool); err != nil {
		t.Fatalf("register web tool: %v", err)
	}

	a := &Agent{
		sessionID:        1,
		permissionGroups: NewPermissionGroupsDefault(),
		local:            LocalContext{},
		runtime:          newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g, AgentStatuses: map[session.ID]llmreply.AgentStatus{}}}, registry),
	}

	_ = registry.RefreshAvailabilitySnapshot(t.Context())
	req := a.preparePromptRequest(t.Context(), 0)
	foundSearch := false
	for _, item := range req.ToolAvailability {
		if item.Name != "web.search" {
			continue
		}
		foundSearch = true
		if item.Runtime != promptstate.ToolRuntimeUnavailable {
			t.Fatalf("expected initial snapshot refresh to populate web.search failure, got %#v", item)
		}
	}
	if !foundSearch {
		t.Fatalf("expected web.search availability in request, got %#v", req.ToolAvailability)
	}
}

func TestRenderTurnActionUpdates_RendersScriptOutputWindowOnly(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "errored",
				Summary:    "compile error: got indent",
				Display:    "print(\"before\")",
				Turn:       1,
				Seq:        1,
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "# Script Compile Error") || !strings.Contains(rendered, "```text") {
		t.Fatalf("expected compile-error header plus script window, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "print(\"before\")") || !strings.Contains(rendered, "compile error: got indent") {
		t.Fatalf("expected script output and compile error in the window, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "> ") || strings.Contains(rendered, "status=`") || strings.Contains(rendered, "starlark script completed") {
		t.Fatalf("script history window should hide script metadata, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_UsesPersistedScriptOutputsBeforeActionEvents(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "old summary",
				Display:    "old display",
				Turn:       1,
				Seq:        1,
			}},
			ScriptOutputs: []ScriptOutputEntry{{
				Turn:     1,
				Seq:      1,
				ActionID: 1,
				Status:   "errored",
				Summary:  "compile error: persisted",
				Display:  "print(\"persisted\")",
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "print(\"persisted\")") || !strings.Contains(rendered, "compile error: persisted") {
		t.Fatalf("expected persisted script output to drive history rendering, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "old display") || strings.Contains(rendered, "old summary") {
		t.Fatalf("expected action-event fallback to stay unused when ScriptOutputs exist, got:\n%s", rendered)
	}
}

func TestBuildConversationHistoryMessages_KeepsScriptAttachmentsInSameDeveloperMessage(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "vision follow-up ready",
				Display:    "vision.inspect(image[0], question=\"where is the button?\")",
				Turn:       1,
				Seq:        1,
			}},
			ScriptOutputs: []ScriptOutputEntry{{
				Turn:     1,
				Seq:      1,
				ActionID: 1,
				Status:   "completed",
				Summary:  "vision follow-up ready",
				Display:  "vision.inspect(image[0], question=\"where is the button?\")",
				Parts: []content.Part{
					content.ImagePart("sha256:vision-crop", "image/png", "auto", "button-crop.png"),
					content.TextPart("## Vision Result\nbutton is in the top-right crop"),
				},
			}},
		}},
	}

	msgs := llmprompt.BuildConversationHistoryMessages(&session.Overview{Graph: session.NewGraph(), AgentStatuses: map[session.ID]llmreply.AgentStatus{}}, 1, lc, llmreply.ProtocolXMLReply, nil)
	if len(msgs) != 1 {
		t.Fatalf("expected one developer history message, got %#v", msgs)
	}
	msg := msgs[0]
	if msg.Role != "developer" {
		t.Fatalf("expected developer history message, got %#v", msg)
	}
	if len(msg.Parts) < 3 {
		t.Fatalf("expected multipart developer history message, got %#v", msg.Parts)
	}
	if msg.Parts[0].Type != content.PartTypeText || !strings.Contains(msg.Parts[0].Text, "# Script Output") {
		t.Fatalf("expected first part to be script output text block, got %#v", msg.Parts[0])
	}
	if msg.Parts[1].Type != content.PartTypeImage || msg.Parts[1].AssetID != "sha256:vision-crop" {
		t.Fatalf("expected image attachment in same developer message, got %#v", msg.Parts)
	}
	if msg.Parts[2].Type != content.PartTypeText || !strings.Contains(msg.Parts[2].Text, "## Vision Result") {
		t.Fatalf("expected follow-up text part after image, got %#v", msg.Parts[2])
	}
}

func TestRenderTurnActionUpdates_TruncatesOversizedScriptOutput(t *testing.T) {
	headMarker := "head-marker-kept"
	largePrefix := strings.Repeat("A", llmprompt.MaxScriptHistoryWindowTokens*4)
	importantTail := "tail-line-kept"
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "starlark script completed with many log lines",
				Display:    headMarker + "\n" + largePrefix + "\n" + importantTail,
				Turn:       1,
				Seq:        1,
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "(script output too long; truncated)") {
		t.Fatalf("expected truncation notice, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, importantTail) {
		t.Fatalf("expected truncated window to keep the latest tail, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, headMarker) {
		t.Fatalf("expected truncated window to keep small head context, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "...(") || !strings.Contains(rendered, "chars omitted") {
		t.Fatalf("expected oversized single entry to be compacted in-place, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_DeletesNonCoreScriptEntriesBeforeCompactingCoreEntries(t *testing.T) {
	lines := make([]string, 0, 40)
	for i := 0; i < 30; i++ {
		lines = append(lines, fmt.Sprintf("noise-%02d-%s", i, strings.Repeat("n", 1600)))
	}
	lines = append(lines, "tail-context-before-error")
	lines = append(lines, "tail-context-after-error")
	display := strings.Join(lines, "\n")
	summary := "error: agent.star:42:1: boom\nline 42: fail(\"boom\")"
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "errored",
				Summary:    summary,
				Display:    display,
				Turn:       1,
				Seq:        1,
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "(script output too long; truncated)") {
		t.Fatalf("expected truncation notice, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "...(") || !strings.Contains(rendered, "chars omitted") {
		t.Fatalf("expected oversized entries to be compacted or omitted with char markers, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "noise-00-") {
		t.Fatalf("expected earlier head context to remain while truncating from the end, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "fallback display should not drive truncation here") {
		t.Fatalf("unexpected fallback display leakage, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "tail-context-before-error") && !strings.Contains(rendered, "tail-context-after-error") {
		t.Fatalf("expected truncation to proceed from the latest entries, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_UsesStructuredScriptLogHintsWhenTruncating(t *testing.T) {
	logs := make([]any, 0, 34)
	for i := 0; i < 32; i++ {
		logs = append(logs, map[string]any{
			"text":       fmt.Sprintf("noise-%02d-%s", i, strings.Repeat("n", 1600)),
			"profile":    "short",
			"head_chars": 24,
			"tail_chars": 24,
		})
	}
	logs = append(logs, map[string]any{"text": "important-before", "profile": "long", "head_chars": 32, "tail_chars": 32})
	logs = append(logs, map[string]any{"text": "important-after", "profile": "long", "head_chars": 32, "tail_chars": 32})
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "starlark script completed with many log lines",
				Display:    "fallback display should not drive truncation here",
				Output: map[string]any{
					"logs": logs,
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "(script output too long; truncated)") {
		t.Fatalf("expected truncation notice, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "important-before") || !strings.Contains(rendered, "important-after") {
		t.Fatalf("expected later structured logs to survive truncation, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "...(") || !strings.Contains(rendered, "chars omitted") {
		t.Fatalf("expected structured log hints to drive char-based omission markers, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "fallback display should not drive truncation here") {
		t.Fatalf("expected structured logs to take precedence over raw display when present, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_DelaysWholeDropForErrorLogs(t *testing.T) {
	logs := make([]any, 0, 8)
	for i := 0; i < 5; i++ {
		logs = append(logs, map[string]any{
			"text":       fmt.Sprintf("noise-%02d-%s", i, strings.Repeat("n", 9000)),
			"profile":    "medium",
			"head_chars": 0,
			"tail_chars": 0,
		})
	}
	logs = append(logs, map[string]any{
		"text":       "important-error-line",
		"profile":    "error",
		"head_chars": 8,
		"tail_chars": 8,
		"delay_drop": true,
	})
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "starlark script completed with many log lines",
				Output: map[string]any{
					"logs": logs,
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "(script output too long; truncated)") {
		t.Fatalf("expected truncation notice, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "important-error-line") {
		t.Fatalf("expected delayed-drop error log to survive while normal logs are dropped first, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "noise-04-") {
		t.Fatalf("expected newer non-error logs to be dropped before delayed-drop error logs, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_ErroredScriptDoesNotDuplicatePrintedLogs(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindScript),
				Name:       "starlark",
				Visibility: string(action.VisibilityEphemeral),
				EventKind:  ActionEventKindResult,
				Status:     "errored",
				Summary:    "error: agent.star:3:5: fail: 3\nline 3: fail(\"3\")",
				Display:    "1\n2",
				Turn:       1,
				Seq:        1,
			}},
		}},
	}

	rendered := llmprompt.RenderTurnActionUpdates(lc.TurnBundles[0], lc)
	if strings.Count(rendered, "1\n2") != 1 {
		t.Fatalf("expected printed logs once in rendered error window, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "error: agent.star:3:5: fail: 3") || !strings.Contains(rendered, "line 3: fail(\"3\")") {
		t.Fatalf("expected rendered error window to include the failure summary, got:\n%s", rendered)
	}
}

func TestRenderTurnHistoryUpdates_DurableDeltaShowsSemanticChanges(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{
			{
				Turn: 1,
				DurableDeltas: []DurableDeltaEntry{
					{
						Turn: 1,
						Seq:  1,
						Update: action.DurablePayload{
							Method:    action.DurableMethodSetObjective,
							Objective: "ship v1",
						},
					},
				},
			},
			{
				Turn: 2,
				DurableDeltas: []DurableDeltaEntry{
					{
						Turn: 2,
						Seq:  2,
						Update: action.DurablePayload{
							Method:    action.DurableMethodSetObjective,
							Objective: "ship v2",
						},
					},
					{
						Turn: 2,
						Seq:  3,
						Update: action.DurablePayload{
							Method:       action.DurableMethodAddAssumption,
							AssumptionID: "A1",
							Text:         "API schema stays stable",
						},
					},
					{
						Turn: 2,
						Seq:  4,
						Update: action.DurablePayload{
							Method:       action.DurableMethodValidateAssumption,
							AssumptionID: "A1",
						},
					},
				},
			},
		},
	}

	rendered := llmprompt.RenderTurnHistoryUpdates(nil, 0, lc.TurnBundles[1], lc, nil)
	if !strings.Contains(rendered, "# Script Output") {
		t.Fatalf("expected script output header, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "(empty)") || !strings.Contains(rendered, "## Durable Update") {
		t.Fatalf("expected durable update to render alongside script output, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "objective updated") || !strings.Contains(rendered, "objective: ship v1 -> ship v2") {
		t.Fatalf("expected semantic objective delta rendering, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "assumption added") || !strings.Contains(rendered, "assumption A1: (new) API schema stays stable") {
		t.Fatalf("expected semantic assumption-add rendering, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "assumption validated") || !strings.Contains(rendered, "assumption A1 status: active -> validated") {
		t.Fatalf("expected semantic assumption-validation rendering, got:\n%s", rendered)
	}
}

func TestRenderDurableDeltasBlock_HidesInternalMethodDetails(t *testing.T) {
	rendered := llmprompt.RenderDurableDeltasBlock([]DurableDeltaEntry{
		{
			Turn: 1,
			Seq:  1,
			Update: action.DurablePayload{
				Method:   action.DurableMethodAddThread,
				ThreadID: "T1",
				Text:     "decide rollout order",
			},
		},
		{
			Turn: 1,
			Seq:  2,
			Update: action.DurablePayload{
				Method:     action.DurableMethodResolveThread,
				ThreadID:   "T1",
				Resolution: "ship core flow first",
			},
		},
	})

	if !strings.Contains(rendered, "Durable deltas:") || !strings.Contains(rendered, "open thread added") || !strings.Contains(rendered, "thread T1: (open) decide rollout order") {
		t.Fatalf("expected semantic durable delta rendering, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "thread T1 status: open -> resolved") || !strings.Contains(rendered, "resolution: ship core flow first") {
		t.Fatalf("expected semantic thread resolution rendering, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "method:") || strings.Contains(rendered, "thread_id:") || strings.Contains(rendered, "add_thread") || strings.Contains(rendered, "resolve_thread") {
		t.Fatalf("should hide internal durable payload details, got:\n%s", rendered)
	}
}

func ptrSessionID(id session.ID) *session.ID { return &id }
