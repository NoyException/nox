package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestBuildPromptMessages_SplitByRoleAndOrder(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusPending, Summary: "root"})
	_ = g.Add(&task.Task{ID: 2, Status: task.StatusRunning, Summary: "child", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusPending, Summary: "grandchild", Parent: ptrTaskID(2)})

	lc := LocalContext{
		SelfStatus:         llmreply.Status{State: llmreply.StateWorking, Summary: "implemented prompt wording"},
		CurrentTurn:        2,
		ActionUpdatedTurns: map[uint64]uint64{1: 2, 2: 2},
		TurnBundles: []TurnBundle{
			{
				Turn:            1,
				AssistantReply:  reply("<working_memory>\nolder turn\n</working_memory>\n<status>\n<state>working</state>\n<summary>older</summary>\n</status>\n<speech>older reply transcript</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nprint(\"older\")"),
				AssistantSpeech: "older reply transcript",
			},
			{
				Turn:            2,
				AssistantReply:  reply("<working_memory>\nremember the completed filesystem check and continue from the last planned validation step.\n</working_memory>\n<status>\n<state>working</state>\n<summary>inspect current state first</summary>\n</status>\n<speech>I will inspect the current state first.</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>\nfs.read_text(path=\"go.mod\")"),
				AssistantSpeech: "I will inspect the current state first.",
				ActionEvents: []ActionEventEntry{
					{
						ActionID:   2,
						Kind:       string(action.KindSay),
						Name:       "say",
						Visibility: string(action.VisibilityEphemeral),
						EventKind:  ActionEventKindResult,
						Status:     "completed",
						Summary:    "say delivered to task 3",
						Turn:       2,
						Seq:        1,
					},
				},
			},
			{
				Turn:         3,
				UserMessages: []string{"please continue"},
			},
		},
		NextHistorySeq: 1,
		ActionSnapshots: map[string]ActionSnapshot{
			"terminal:7": {
				ActionID:      1,
				StartTurn:     1,
				Kind:          string(action.KindTerminal),
				Name:          "terminal",
				Status:        "running",
				RenderKey:     "terminal:7",
				Summary:       "terminal pid=7 running",
				Display:       "[sent] > go test ./...\n[received] < (no output yet)\n[status] still running",
				Visibility:    string(action.VisibilityAttached),
				ExecutionMode: string(action.ExecutionGraceAsync),
			},
		},
	}

	tReg := tool.NewRegistry()
	_ = tReg.Register(tool.Filesystem{})
	as := NewActionSetDefault(tReg)

	a := &Agent{
		taskID:    2,
		tools:     tReg,
		actionSet: as,
		local:     lc,
		overviewProvider: staticOverviewProvider{overview: &task.Overview{
			Graph:         g,
			AgentStatuses: map[task.TaskID]llmreply.Status{3: {State: llmreply.StateIdle, Summary: "waiting"}},
		}},
	}

	req := a.buildLLMRequest(t.Context())
	if len(req.Messages) != 11 {
		t.Fatalf("expected 11 messages, got %d: %#v", len(req.Messages), req.Messages)
	}
	if req.Messages[0].Role != "system" {
		t.Fatalf("message 0 role=%q", req.Messages[0].Role)
	}
	if !strings.Contains(req.Messages[0].Content, "Environment:") || strings.Contains(req.Messages[0].Content, "## Task Tree") {
		t.Fatalf("system prompt should only contain identity and environment, got:\n%s", req.Messages[0].Content)
	}
	if !strings.Contains(req.Messages[0].Content, "its results only become visible in the next turn") {
		t.Fatalf("system prompt should explain that script results appear next turn, got:\n%s", req.Messages[0].Content)
	}
	if !strings.Contains(req.Messages[0].Content, "durable: long-lived persistent memory") {
		t.Fatalf("system prompt should explain durable semantics, got:\n%s", req.Messages[0].Content)
	}
	if !strings.Contains(req.Messages[0].Content, "each reply you produce is exactly one turn.") {
		t.Fatalf("system prompt should start with turn semantics, got:\n%s", req.Messages[0].Content)
	}
	if strings.Contains(req.Messages[0].Content, "Prompt structure policy") {
		t.Fatalf("system prompt should not narrate prompt layout, got:\n%s", req.Messages[0].Content)
	}
	if req.Messages[1].Role != "developer" {
		t.Fatalf("message 1 role=%q", req.Messages[1].Role)
	}
	if !strings.Contains(req.Messages[1].Content, "# Decision Policy") || !strings.Contains(req.Messages[1].Content, "# Starlark Runtime") {
		t.Fatalf("first developer message should contain policy and starlark runtime guidance, got:\n%s", req.Messages[1].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "`10_000_000` abstract Starlark steps") || !strings.Contains(req.Messages[1].Content, "Use `quota.*` to inspect the current budget while scripting.") || !strings.Contains(req.Messages[1].Content, "Quota: up to `1` `term.run(...)` call per script turn.") {
		t.Fatalf("policy message should contain starlark step and quota guidance, got:\n%s", req.Messages[1].Content)
	}
	if strings.Contains(req.Messages[1].Content, "## Task Tree") || strings.Contains(req.Messages[1].Content, "## Return Format") {
		t.Fatalf("policy message should exclude stable context and return format, got:\n%s", req.Messages[1].Content)
	}
	if req.Messages[2].Role != "developer" {
		t.Fatalf("message 2=%#v", req.Messages[2])
	}
	if !strings.Contains(req.Messages[2].Content, "## Task Tree") || strings.Contains(req.Messages[2].Content, "## Local Context") || strings.Contains(req.Messages[2].Content, "## Starlark Runtime") {
		t.Fatalf("second developer message should contain only stable task context, got:\n%s", req.Messages[2].Content)
	}
	if req.Messages[3].Role != "assistant" || !strings.Contains(req.Messages[3].Content, "<working_memory>") || !strings.Contains(req.Messages[3].Content, "older reply transcript") {
		t.Fatalf("message 3=%#v", req.Messages[3])
	}
	if req.Messages[4].Role != "developer" || !strings.Contains(req.Messages[4].Content, "# Turn 1") || !strings.Contains(req.Messages[4].Content, "Supervisor did not speak in this turn and continued waiting for you to finish the task.") || !strings.Contains(req.Messages[4].Content, "## Results") || !strings.Contains(req.Messages[4].Content, "(empty)") {
		t.Fatalf("message 4=%#v", req.Messages[4])
	}
	if req.Messages[5].Role != "assistant" || !strings.Contains(req.Messages[5].Content, "<working_memory>") || !strings.Contains(req.Messages[5].Content, "I will inspect the current state first.") {
		t.Fatalf("message 5=%#v", req.Messages[5])
	}
	if req.Messages[6].Role != "developer" || strings.Contains(req.Messages[6].Content, "unfinished snapshot") || !strings.Contains(req.Messages[6].Content, "# Turn 2") || !strings.Contains(req.Messages[6].Content, "Supervisor did not speak in this turn and continued waiting for you to finish the task.") || !strings.Contains(req.Messages[6].Content, "## Results") || !strings.Contains(req.Messages[6].Content, "> say: status=`completed`; say delivered to task 3") {
		t.Fatalf("message 6=%#v", req.Messages[6])
	}
	if strings.Contains(req.Messages[6].Content, "Tracked Action Calls") || strings.Contains(req.Messages[6].Content, "Instant Action Results") || strings.Contains(req.Messages[6].Content, "Instant Action Errors") {
		t.Fatalf("history should not use old action section titles, got:\n%s", req.Messages[6].Content)
	}
	if strings.Contains(req.Messages[6].Content, "terminal pid=7 running") || strings.Contains(req.Messages[6].Content, "[status] still running") || !strings.Contains(req.Messages[6].Content, "say delivered to task 3") {
		t.Fatalf("history should render only result events, got:\n%s", req.Messages[6].Content)
	}
	if req.Messages[7].Role != "user" || req.Messages[7].Content != "please continue" {
		t.Fatalf("message 7=%#v", req.Messages[7])
	}
	if req.Messages[8].Role != "developer" || !strings.Contains(req.Messages[8].Content, "# Turn 3") || strings.Contains(req.Messages[8].Content, "Supervisor did not speak in this turn") || !strings.Contains(req.Messages[8].Content, "## Results") || !strings.Contains(req.Messages[8].Content, "(empty)") {
		t.Fatalf("message 8=%#v", req.Messages[8])
	}
	if req.Messages[9].Role != "developer" || !strings.Contains(req.Messages[9].Content, "## Current Active State") {
		t.Fatalf("message 9=%#v", req.Messages[9])
	}
	if !strings.Contains(req.Messages[9].Content, "Continue the same active task from the previous assistant reply") {
		t.Fatalf("current active state should explicitly continue the in-flight task, got:\n%s", req.Messages[9].Content)
	}
	if !strings.Contains(req.Messages[9].Content, "Any running work shown here as a snapshot is still in progress") {
		t.Fatalf("current active state should explain snapshot semantics, got:\n%s", req.Messages[9].Content)
	}
	if strings.Contains(req.Messages[9].Content, "### Current Agent Status") {
		t.Fatalf("current active state should not repeat agent status, got:\n%s", req.Messages[9].Content)
	}
	if strings.Contains(req.Messages[9].Content, "### Current Action Results") || strings.Contains(req.Messages[9].Content, "### Current Action Errors") {
		t.Fatalf("current active state should not repeat instant action logs, got:\n%s", req.Messages[9].Content)
	}
	if !strings.Contains(req.Messages[9].Content, "### Running Work Snapshots") || !strings.Contains(req.Messages[9].Content, "> A1 [just updated] unfinished snapshot: terminal; status=`running`; started=`1 turn ago`") || !strings.Contains(req.Messages[9].Content, "[status] still running") {
		t.Fatalf("current active state should include running snapshot header plus display, got:\n%s", req.Messages[9].Content)
	}
	if req.Messages[10].Role != "developer" {
		t.Fatalf("message 10 role=%q", req.Messages[10].Role)
	}
	if !strings.Contains(req.Messages[10].Content, "## Return Format") {
		t.Fatalf("final developer message should contain return format, got:\n%s", req.Messages[10].Content)
	}
	if !strings.Contains(req.Messages[10].Content, "You MUST output exactly one top-level <reply>...</reply> block.") || !strings.Contains(req.Messages[10].Content, "Only one <reply> is allowed in the entire response.") {
		t.Fatalf("final developer message should require a single top-level <reply> block, got:\n%s", req.Messages[10].Content)
	}
	if !strings.Contains(req.Messages[10].Content, "Zero or one script block after </cancel>.") || !strings.Contains(req.Messages[10].Content, "There can be only one <script_...> block in the entire reply.") || !strings.Contains(req.Messages[10].Content, "If no script step is needed, end the reply immediately after </cancel>.") {
		t.Fatalf("final developer message should describe only script block output format, got:\n%s", req.Messages[10].Content)
	}
	if strings.Contains(req.Messages[10].Content, "envelope") {
		t.Fatalf("final developer message should not mention envelope wording, got:\n%s", req.Messages[10].Content)
	}
	if strings.Contains(req.Messages[10].Content, "Calls that return values give you those values immediately in the script.") || strings.Contains(req.Messages[10].Content, "Quick pick: `fs.list(...)` for directory structure") {
		t.Fatalf("final developer message should not repeat starlark runtime guidance, got:\n%s", req.Messages[10].Content)
	}
	if strings.Contains(req.Messages[10].Content, "# Starlark Runtime") || strings.Contains(req.Messages[10].Content, "# Decision Policy") {
		t.Fatalf("final developer message should exclude policy and runtime guidance, got:\n%s", req.Messages[10].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "matches = fs.search(path=\"src\", content=\"TODO\", filename=matcher.end_with(\".go\")") || !strings.Contains(req.Messages[1].Content, "### fs") || !strings.Contains(req.Messages[1].Content, "code.replace(path: str, old: str, new: str) -> None") {
		t.Fatalf("policy message should contain starlark runtime guidance, got:\n%s", req.Messages[1].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "fs.read_lines(path: str, start_line: int | None = None, end_line: int | None = None) -> list[dict]") || !strings.Contains(req.Messages[1].Content, "fs.search(path: str, content: str | pattern | list[str | pattern] | None = None") {
		t.Fatalf("policy message should document the new fs read/search APIs, got:\n%s", req.Messages[1].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "### matcher") || !strings.Contains(req.Messages[1].Content, "matcher.regex(value: str) -> pattern") || !strings.Contains(req.Messages[1].Content, "matcher.matches(pattern: str | pattern, text: str) -> bool") || !strings.Contains(req.Messages[1].Content, "matcher.replace(pattern: str | pattern, text: str, repl: str, count: int = -1) -> str") {
		t.Fatalf("policy message should document matcher helpers, got:\n%s", req.Messages[1].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "### quota") || !strings.Contains(req.Messages[1].Content, "quota.remaining(library: str) -> int | None") {
		t.Fatalf("policy message should document the quota inspection library, got:\n%s", req.Messages[1].Content)
	}
}

func TestRenderTaskTree_MasksNonFocusAndNonChildIDs(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusPending, Summary: "root", Children: []task.TaskID{2, 4}})
	_ = g.Add(&task.Task{ID: 2, Status: task.StatusRunning, Summary: "focus", Parent: ptrTaskID(1), Children: []task.TaskID{3}})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusPending, Summary: "child pending", Parent: ptrTaskID(2)})
	_ = g.Add(&task.Task{ID: 4, Status: task.StatusAborted, Summary: "sibling", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 5, Status: task.StatusPending, Summary: "other root"})

	rendered := RenderTaskTree(&task.Overview{Graph: g}, 2)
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
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "focus", Children: []task.TaskID{3, 9}})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusRunning, Summary: "queued", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 9, Status: task.StatusPending, Summary: "running child", Parent: ptrTaskID(1)})
	lc := LocalContext{
		SelfStatus:         llmreply.Status{State: llmreply.StateIdle, Summary: "done with current step\nwaiting"},
		CurrentTurn:        3,
		ActionUpdatedTurns: map[uint64]uint64{1: 3, 7: 1},
		TurnBundles: []TurnBundle{
			{
				Turn:            1,
				AssistantSpeech: "older reply transcript",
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
				Turn:            3,
				AssistantReply:  reply("<working_memory>\ncurrent turn memory\n</working_memory>\n<status>\n<state>idle</state>\n<summary>queued</summary>\n</status>\n<speech>waiting for parent reply</speech>\n<next_wake>1s</next_wake>\n<cancel>none</cancel>"),
				AssistantSpeech: "waiting for parent reply",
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
		ActionSnapshots: map[string]ActionSnapshot{
			"file:go.mod": {
				ActionID: 1,
				Kind:     string(action.KindFilesystem),
				Status:   "completed",
				Summary:  "filesystem.pin \"go.mod\" lines 1-2",
				Display:  "path: go.mod\ncontent:\n```\n1|module github.com/nox\n2|go 1.25\n```",
			},
		},
		LLMParseErrors: []string{"bad format"},
	}

	rendered := RenderLocalContext(&task.Overview{Graph: g, AgentStatuses: map[task.TaskID]llmreply.Status{3: {State: llmreply.StateWorking}}}, 1, lc)
	want := []string{
		"### Self Status",
		"- state: `idle`",
		"- summary: done with current step\\nwaiting",
		"### Child Status",
		"- task 3: state=`working`; summary=queued",
		"- task 9: state=`pending`; summary=running child",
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

func TestRenderAvailableActions_TerminalExamplesUseDirectInputFields(t *testing.T) {
	tReg := tool.NewRegistry()
	_ = tReg.Register(tool.Filesystem{})
	_ = tReg.Register(tool.Terminal{Manager: nil})
	as := NewActionSetDefault(tReg)

	actions := RenderAvailableActions(as)
	if !strings.Contains(actions, "# Starlark Runtime") || !strings.Contains(actions, "## Running Work Semantics") || !strings.Contains(actions, "## Script Rules") {
		t.Fatalf("runtime docs should expose the current top-level sections, got:\n%s", actions)
	}
	if !strings.Contains(actions, "pattern: str") || !strings.Contains(actions, "start_line: int | None = None, end_line: int | None = None") {
		t.Fatalf("library docs should describe parameter types, got:\n%s", actions)
	}
	if !strings.Contains(actions, "### quota") || !strings.Contains(actions, "Quota: unlimited. `quota.*` calls do not consume any library quota.") {
		t.Fatalf("quota library docs should describe unlimited inspection calls, got:\n%s", actions)
	}
	if !strings.Contains(actions, "returns workspace-relative paths matching the glob pattern") {
		t.Fatalf("library docs should describe method meaning, got:\n%s", actions)
	}
	if !strings.Contains(actions, "code.apply_patch(content: str) -> None") {
		t.Fatalf("code library docs should expose apply_patch, got:\n%s", actions)
	}
	if !strings.Contains(actions, "code.transcode(path: str, encoding: str) -> None") || !strings.Contains(actions, "Available encodings for `code.transcode(...)`: `utf-8`, `utf-8-bom`, `utf-16le`, `utf-16le-bom`, `utf-16be`, `utf-16be-bom`, `gbk`.") {
		t.Fatalf("code library docs should expose transcode plus supported encodings, got:\n%s", actions)
	}
	if !strings.Contains(actions, "## Script Rules") || !strings.Contains(actions, "Calls that return values execute immediately, return usable values inline, and are side-effect free.") {
		t.Fatalf("starlark runtime docs should explain value-return semantics, got:\n%s", actions)
	}
	if !strings.Contains(actions, "Commands that return `None` do not block the script.") || !strings.Contains(actions, "Use `load()` only for whitelisted official modules: `math` and `json`.") || !strings.Contains(actions, "Within the step budget and library quotas, prefer executing as much independent useful work as you can in one script.") {
		t.Fatalf("starlark runtime docs should describe command semantics, load rules, and execution guidance, got:\n%s", actions)
	}
	if !strings.Contains(actions, "matches = fs.search(path=\"src\", content=\"TODO\", filename=matcher.end_with(\".go\")") || !strings.Contains(actions, "print(item[\"path\"] + \":\" + str(item[\"line\"]), item[\"text\"])") {
		t.Fatalf("starlark example should use direct command calls, got:\n%s", actions)
	}
	if !strings.Contains(actions, "term.run(content: str, pid: int | None = None, terminal_type: str | None = None) -> None") {
		t.Fatalf("terminal docs should use typed script signature, got:\n%s", actions)
	}
	if !strings.Contains(actions, "Quota: up to `1` `term.run(...)` call per script turn.") {
		t.Fatalf("terminal docs should mention the per-turn quota, got:\n%s", actions)
	}
	if !strings.Contains(actions, "Direct user approval is required before `term.run(...)` is allowed to execute.") {
		t.Fatalf("terminal docs should mention approval requirement, got:\n%s", actions)
	}
	if !strings.Contains(actions, "control.say(message: str, target_task_id: int) -> None") {
		t.Fatalf("control docs should use typed script signature, got:\n%s", actions)
	}
	if !strings.Contains(actions, "control.stop(target_task_id: int, reason: str = \"\") -> None") || !strings.Contains(actions, "control.kill(target_task_id: int, reason: str = \"\") -> None") {
		t.Fatalf("control stop/kill docs should require target_task_id, got:\n%s", actions)
	}
	if strings.Contains(actions, "quota.snapshot()") || !strings.Contains(actions, "quota.libraries() -> list[str]") {
		t.Fatalf("quota docs should expose library listing but not snapshot, got:\n%s", actions)
	}
}

func TestRenderCurrentActionSnapshots_ShowStartTurnAgeWithoutOlderUpdateSuffix(t *testing.T) {
	rendered := renderCurrentActionSnapshotRefs(map[string]ActionSnapshot{
		"terminal:7": {
			ActionID:      7,
			StartTurn:     1,
			Kind:          string(action.KindTerminal),
			Name:          "terminal",
			Status:        "running",
			RenderKey:     "terminal:7",
			Display:       "[received] < waiting\n[status] still running",
			Visibility:    string(action.VisibilityAttached),
			ExecutionMode: string(action.ExecutionGraceAsync),
			Output: map[string]any{
				"last_input":      "go test ./...",
				"last_input_turn": uint64(1),
			},
		},
	}, 3, map[uint64]uint64{7: 1})
	if strings.Contains(rendered, "[just updated]") {
		t.Fatalf("older update suffix should be omitted, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "started=`2 turns ago`") {
		t.Fatalf("expected started-turn age in snapshot header, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_ShowsEmptyDurableStateHint(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusRunning, Summary: "focus"})

	rendered := BuildDeveloperCurrentStatePrompt(&task.Overview{Graph: g}, 1, LocalContext{})
	if !strings.Contains(rendered, "### Current Durable State") {
		t.Fatalf("expected current durable state section, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "no durable state yet") || !strings.Contains(rendered, "durable commands") {
		t.Fatalf("expected empty durable state guidance, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "### Running Work Snapshots") || !strings.Contains(rendered, "(empty)") {
		t.Fatalf("expected empty running snapshot section, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_PinResultFiltersOnlyStaleLines(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(path, []byte("line1\nchanged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lc := LocalContext{
		CurrentTurn:        2,
		ActionUpdatedTurns: map[uint64]uint64{1: 1},
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindFilesystem),
				Name:       "filesystem",
				Visibility: string(action.VisibilityAttached),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "filesystem.pin sample.txt lines 1-2",
				Display:    "method: pin\npath: sample.txt\ntotal_lines: 2\ncontent:\n```\n1|line1\n2|line2\n```",
				Output: map[string]any{
					"method":        "pin",
					"path":          "sample.txt",
					"resolved_path": path,
					"total_lines":   2,
					"lines": []map[string]any{
						{"line": 1, "text": "line1"},
						{"line": 2, "text": "line2"},
					},
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
	}

	rendered := renderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "# Turn 1") || !strings.Contains(rendered, "Supervisor did not speak in this turn and continued waiting for you to finish the task.") || !strings.Contains(rendered, "## Results") || !strings.Contains(rendered, "> filesystem: status=`completed`; filesystem.pin sample.txt lines 1-2") {
		t.Fatalf("expected turn results header plus filesystem prefix, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "(stale)") {
		t.Fatalf("expected partial stale filtering instead of full stale marker, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "1|line1") || strings.Contains(rendered, "2|line2") {
		t.Fatalf("expected only still-valid lines to remain, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_PinResultShowsStaleWhenNoLinesRemain(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(path, []byte("changed1\nchanged2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lc := LocalContext{
		CurrentTurn:        2,
		ActionUpdatedTurns: map[uint64]uint64{1: 1},
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindFilesystem),
				Name:       "filesystem",
				Visibility: string(action.VisibilityAttached),
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "filesystem.pin sample.txt lines 1-2",
				Display:    "method: pin\npath: sample.txt\ntotal_lines: 2\ncontent:\n```\n1|line1\n2|line2\n```",
				Output: map[string]any{
					"method":        "pin",
					"path":          "sample.txt",
					"resolved_path": path,
					"total_lines":   2,
					"lines": []map[string]any{
						{"line": 1, "text": "line1"},
						{"line": 2, "text": "line2"},
					},
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
	}

	rendered := renderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "# Turn 1") || !strings.Contains(rendered, "Supervisor did not speak in this turn and continued waiting for you to finish the task.") || !strings.Contains(rendered, "## Results") || !strings.Contains(rendered, "> filesystem: status=`completed`; filesystem.pin sample.txt lines 1-2") {
		t.Fatalf("expected turn results header plus filesystem prefix, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "(stale)") {
		t.Fatalf("expected stale marker when no valid lines remain, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "1|line1") || strings.Contains(rendered, "2|line2") {
		t.Fatalf("fully stale pin snapshot should not render old lines, got:\n%s", rendered)
	}
}

func TestRenderTurnActionUpdates_EventLevelStaleOverridesDisplay(t *testing.T) {
	lc := LocalContext{
		TurnBundles: []TurnBundle{{
			Turn: 1,
			ActionEvents: []ActionEventEntry{{
				ActionID:   1,
				Kind:       string(action.KindTerminal),
				Name:       "terminal",
				Visibility: string(action.VisibilityAttached),
				Stale:      true,
				EventKind:  ActionEventKindResult,
				Status:     "completed",
				Summary:    "terminal pid=123 completed",
				Display:    "[sent] > go test ./...\n[received] < ok\n[status] completed",
				Output: map[string]any{
					"pid":   123,
					"stale": true,
				},
				Turn: 1,
				Seq:  1,
			}},
		}},
	}

	rendered := renderTurnActionUpdates(lc.TurnBundles[0], lc)
	if !strings.Contains(rendered, "# Turn 1") || !strings.Contains(rendered, "Supervisor did not speak in this turn and continued waiting for you to finish the task.") || !strings.Contains(rendered, "## Results") || !strings.Contains(rendered, "> terminal: status=`completed`; terminal pid=123 completed") {
		t.Fatalf("expected turn results header plus terminal prefix, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "(stale)") {
		t.Fatalf("expected stale marker, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "[status] completed") || strings.Contains(rendered, "[received] < ok") {
		t.Fatalf("stale event should not render old terminal details, got:\n%s", rendered)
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

	rendered := renderTurnHistoryUpdates(lc.TurnBundles[1], lc)
	if !strings.Contains(rendered, "# Turn 2") || !strings.Contains(rendered, "Supervisor did not speak in this turn and continued waiting for you to finish the task.") || !strings.Contains(rendered, "## Results") {
		t.Fatalf("expected results header, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "- durable: objective updated") || !strings.Contains(rendered, "objective: ship v1 -> ship v2") {
		t.Fatalf("expected objective before/after semantics, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "assumption A1: (new) API schema stays stable") {
		t.Fatalf("expected semantic assumption-add rendering, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "assumption A1 status: active -> validated") {
		t.Fatalf("expected semantic assumption status transition, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "method:") || strings.Contains(rendered, "set_objective") || strings.Contains(rendered, "assumption_id:") {
		t.Fatalf("should hide internal durable payload details, got:\n%s", rendered)
	}
}

func TestRenderDurableDeltasBlock_HidesInternalMethodDetails(t *testing.T) {
	rendered := renderDurableDeltasBlock([]DurableDeltaEntry{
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

func ptrTaskID(id task.TaskID) *task.TaskID { return &id }
