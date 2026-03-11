package agent

import (
	"strings"
	"testing"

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
		SelfStatus:            llmreply.Status{State: llmreply.StateWorking, Summary: "implemented prompt wording"},
		PreviousTurnActionIDs: []uint64{1},
		CurrentTurn:           2,
		ActionUpdatedTurns:    map[uint64]uint64{1: 2, 2: 2},
		DetachedActions: map[string]DetachedActionSnapshot{
			"file:go.mod": {
				ActionID:  1,
				Kind:      string(action.KindFilesystem),
				Name:      "filesystem",
				Status:    "completed",
				RenderKey: "file:go.mod",
				Summary:   "filesystem.read_range \"go.mod\" lines 1-2",
				Display:   "path: go.mod\ncontent:\n```\n1|module github.com/nox\n```",
			},
		},
		ActionResults: []string{"A2: say delivered to task 3"},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{
				{
					Kind:     llmreply.ReasoningMemEntryKindAgent,
					Turn:     1,
					UnixTime: 1710000000,
					LLMReply: &llmreply.LLMReply{Status: llmreply.Status{Speech: "older reply transcript"}},
				},
				{
					Kind:           llmreply.ReasoningMemEntryKindAgent,
					Turn:           2,
					UnixTime:       1710000001,
					AssistantReply: "<working_memory>\nremember the completed filesystem check and continue from the last planned validation step.\n</working_memory>\n<status>\nstate: working\nsummary: inspect current state first\nspeech: I will inspect the current state first.\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>\n```filesystem\nmethod: read_range\npath: go.mod\nstart_line: 1\nline_count: 20\n```",
					LLMReply:       &llmreply.LLMReply{Status: llmreply.Status{Speech: "I will inspect the current state first."}},
				},
				{
					Kind:     llmreply.ReasoningMemEntryKindUser,
					Turn:     3,
					UnixTime: 1710000002,
					UserSay:  "please continue",
				},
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
	if len(req.Messages) != 8 {
		t.Fatalf("expected 8 messages, got %d: %#v", len(req.Messages), req.Messages)
	}
	if req.Messages[0].Role != "system" {
		t.Fatalf("message 0 role=%q", req.Messages[0].Role)
	}
	if !strings.Contains(req.Messages[0].Content, "Environment:") || strings.Contains(req.Messages[0].Content, "## Task Tree") {
		t.Fatalf("system prompt should only contain identity and environment, got:\n%s", req.Messages[0].Content)
	}
	if strings.Contains(req.Messages[0].Content, "Prompt structure policy") {
		t.Fatalf("system prompt should not narrate prompt layout, got:\n%s", req.Messages[0].Content)
	}
	if req.Messages[1].Role != "developer" {
		t.Fatalf("message 1 role=%q", req.Messages[1].Role)
	}
	if !strings.Contains(req.Messages[1].Content, "## Task Tree") || strings.Contains(req.Messages[1].Content, "## Local Context") {
		t.Fatalf("first developer message should contain only stable task context, got:\n%s", req.Messages[1].Content)
	}
	if strings.Contains(req.Messages[1].Content, "### Dialogue History") || strings.Contains(req.Messages[1].Content, "## Available Actions") || strings.Contains(req.Messages[1].Content, "## Return Format") {
		t.Fatalf("first developer message should exclude history and reply instructions, got:\n%s", req.Messages[1].Content)
	}
	if req.Messages[2].Role != "developer" || req.Messages[2].Content != "Assistant transcript: older reply transcript" {
		t.Fatalf("message 2=%#v", req.Messages[2])
	}
	if req.Messages[3].Role != "assistant" || !strings.Contains(req.Messages[3].Content, "<working_memory>") || !strings.Contains(req.Messages[3].Content, "I will inspect the current state first.") {
		t.Fatalf("message 3=%#v", req.Messages[3])
	}
	if req.Messages[4].Role != "developer" || !strings.Contains(req.Messages[4].Content, "### Detached Action Calls") || !strings.Contains(req.Messages[4].Content, "A1 [just updated]") {
		t.Fatalf("message 4=%#v", req.Messages[4])
	}
	if strings.Contains(req.Messages[4].Content, "## Action Updates") {
		t.Fatalf("history should not include an Action Updates wrapper, got:\n%s", req.Messages[4].Content)
	}
	if strings.Contains(req.Messages[4].Content, "1|module github.com/nox") {
		t.Fatalf("history detached action updates should not include full display, got:\n%s", req.Messages[4].Content)
	}
	if !strings.Contains(req.Messages[4].Content, "filesystem.read_range \"go.mod\" lines 1-2") || !strings.Contains(req.Messages[4].Content, "### Instant Action Results") || !strings.Contains(req.Messages[4].Content, "A2 [just updated]: say delivered to task 3") {
		t.Fatalf("history should use detached-call and instant-result semantics, got:\n%s", req.Messages[4].Content)
	}
	if req.Messages[5].Role != "user" || req.Messages[5].Content != "please continue" {
		t.Fatalf("message 5=%#v", req.Messages[5])
	}
	if req.Messages[6].Role != "developer" || !strings.Contains(req.Messages[6].Content, "## Current Active State") {
		t.Fatalf("message 6=%#v", req.Messages[6])
	}
	if strings.Contains(req.Messages[6].Content, "### Current Agent Status") {
		t.Fatalf("current active state should not repeat agent status, got:\n%s", req.Messages[6].Content)
	}
	if strings.Contains(req.Messages[6].Content, "### Current Action Results") || strings.Contains(req.Messages[6].Content, "### Current Action Errors") {
		t.Fatalf("current active state should not repeat instant action logs, got:\n%s", req.Messages[6].Content)
	}
	if !strings.Contains(req.Messages[6].Content, "### Current Detached Actions") || !strings.Contains(req.Messages[6].Content, "A1: filesystem; status=`completed`") || !strings.Contains(req.Messages[6].Content, "1|module github.com/nox") {
		t.Fatalf("current active state should include compact detached header plus display, got:\n%s", req.Messages[6].Content)
	}
	if req.Messages[7].Role != "developer" {
		t.Fatalf("message 7 role=%q", req.Messages[7].Role)
	}
	if !strings.Contains(req.Messages[7].Content, "## Available Actions") || !strings.Contains(req.Messages[7].Content, "## Return Format") {
		t.Fatalf("final developer message should contain actions and reply format, got:\n%s", req.Messages[7].Content)
	}
	if strings.Index(req.Messages[7].Content, "## Available Actions") > strings.Index(req.Messages[7].Content, "## Return Format") {
		t.Fatalf("available actions should appear before return format, got:\n%s", req.Messages[7].Content)
	}
	if !strings.Contains(req.Messages[7].Content, "```filesystem") || !strings.Contains(req.Messages[7].Content, "```apply_patch") || !strings.Contains(req.Messages[7].Content, "```task") {
		t.Fatalf("final developer message should contain action examples, got:\n%s", req.Messages[7].Content)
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
		SelfStatus:            llmreply.Status{State: llmreply.StateIdle, Summary: "done with current step\nwaiting"},
		PreviousTurnActionIDs: []uint64{1},
		CurrentTurn:           3,
		ActionUpdatedTurns:    map[uint64]uint64{1: 3, 7: 1},
		DetachedActions: map[string]DetachedActionSnapshot{
			"file:go.mod": {
				ActionID: 1,
				Kind:     string(action.KindFilesystem),
				Status:   "completed",
				Summary:  "filesystem.read_range \"go.mod\" lines 1-2",
				Display:  "path: go.mod\ncontent:\n```\n1|module github.com/nox\n2|go 1.25\n```",
			},
		},
		ActionResults: []string{"A1: result line"},
		ActionErrors:  []string{"A7: apply_patch failed\n\nProblem:\na patch hunk could not be located in the current file content\n\nDetails:\nfoo.txt: failed to locate hunk 1\nexpected context:\n-old\nnearby lines:\n>1|new\n\nHow to fix:\n- Read the target file again before writing a new patch."},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{
				{
					Kind:     llmreply.ReasoningMemEntryKindAgent,
					UnixTime: 1710000001,
					LLMReply: &llmreply.LLMReply{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "queued", Speech: "older reply transcript"}},
				},
				{
					Kind:           llmreply.ReasoningMemEntryKindAgent,
					UnixTime:       1710000002,
					AssistantReply: "<working_memory>\ncurrent turn memory\n</working_memory>\n<status>\nstate: idle\nsummary: queued\nspeech: waiting for parent reply\n</status>\n<next_wake>1s</next_wake>\n<close>none</close>",
					LLMReply:       &llmreply.LLMReply{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "queued", Speech: "waiting for parent reply"}},
				},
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
		"### Detached Action Snapshots",
		"A1 [just updated]: status=`completed`",
		"path: go.mod",
		"1|module github.com/nox",
		"```",
		"### Action Results",
		"- A1 [just updated]: result line",
		"### Action Errors",
		"- A7 [2 turn ago]:",
		"  apply_patch failed",
		"  Problem:",
		"  a patch hunk could not be located in the current file content",
		"  Details:",
		"  foo.txt: failed to locate hunk 1",
		"  How to fix:",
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
	if !strings.Contains(actions, "```terminal") || !strings.Contains(actions, "terminal_type: powershell.exe") || !strings.Contains(actions, "content: |") {
		t.Fatalf("terminal example should use terminal action fields, got:\n%s", actions)
	}
	if !strings.Contains(actions, "```apply_patch") || !strings.Contains(actions, "*** Begin Patch") {
		t.Fatalf("apply_patch example should use literal block syntax, got:\n%s", actions)
	}
	if !strings.Contains(actions, "pid: 1234") || !strings.Contains(actions, "content: |") {
		t.Fatalf("terminal existing-pid example should use pid + content, got:\n%s", actions)
	}
	if !strings.Contains(actions, "at least 2s") || !strings.Contains(actions, "at least 4s") {
		t.Fatalf("terminal docs should include next_wake guidance, got:\n%s", actions)
	}
}

func ptrTaskID(id task.TaskID) *task.TaskID { return &id }
