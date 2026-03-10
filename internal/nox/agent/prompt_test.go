package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestBuildSystemPrompt_IncludesRequiredSections(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusPending, Summary: "root"})
	_ = g.Add(&task.Task{ID: 2, Status: task.StatusRunning, Summary: "child", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusPending, Summary: "grandchild", Parent: ptrTaskID(2)})

	lc := LocalContext{
		SelfStatus:            llmreply.Status{State: llmreply.StateWorking, Summary: "implemented prompt wording"},
		WorkingMemory:         "remember the completed filesystem check and continue from the last planned validation step.",
		PreviousTurnActionIDs: []uint64{1},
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
		ActionResults: []string{"A1: filesystem.list . -> 3 entries: cmd/, go.mod, internal/"},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{{
				Kind:     llmreply.ReasoningMemEntryKindUser,
				UnixTime: 1710000000,
				UserSay:  "please continue",
			}},
		},
	}

	tReg := tool.NewRegistry()
	_ = tReg.Register(tool.Filesystem{})
	as := NewActionSetDefault(tReg)

	s := BuildSystemPrompt(&task.Overview{Graph: g, AgentStatuses: map[task.TaskID]llmreply.Status{3: {State: llmreply.StateIdle, Summary: "waiting"}}}, 2, lc, as, tReg)
	want := []string{"## Task Tree", "## Local Context", "## Available Actions", "## Return Format"}
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Fatalf("system prompt missing %q", w)
		}
	}
	if !strings.Contains(s, "The task marked **FOCUS** is the task you are directly responsible for.") {
		t.Fatalf("system prompt should explain FOCUS task ownership")
	}
	if !strings.Contains(s, "square brackets contain the task id") || !strings.Contains(s, "parentheses contain the task status") {
		t.Fatalf("system prompt should explain tree notation")
	}
	if !strings.Contains(s, "[2]") {
		t.Fatalf("system prompt should mention focused task")
	}
	if !strings.Contains(s, "[3]") {
		t.Fatalf("system prompt should expose direct child task ids")
	}
	if !strings.Contains(s, "[?] (pending) root") {
		t.Fatalf("system prompt should mask unrelated task ids")
	}
	if !strings.Contains(s, "### Self Status") || !strings.Contains(s, "### Action Results") || !strings.Contains(s, "### Child Status") {
		t.Fatalf("system prompt should render LocalContext as markdown sections")
	}
	if !strings.Contains(s, "### Detached Action Snapshots") || !strings.Contains(s, "A1 [just updated]: status=`completed`") {
		t.Fatalf("system prompt should render detached action snapshots")
	}
	if !strings.Contains(s, "A1 [just updated]: status=`completed`") {
		t.Fatalf("system prompt should mark recently updated detached actions")
	}
	if !strings.Contains(s, "path: go.mod") {
		t.Fatalf("system prompt should render detached action display")
	}
	if !strings.Contains(s, "### Previous Turn Working Memory") || !strings.Contains(s, "that is what you should do in this turn") {
		t.Fatalf("system prompt should render previous turn working memory guidance")
	}
	if !strings.Contains(s, "<status>") || !strings.Contains(s, "speech:") || strings.Contains(s, "<status_summary>") {
		t.Fatalf("system prompt should document the new status protocol")
	}
	if !strings.Contains(s, "<working_memory>") || !strings.Contains(s, "This is plain text, can be multi-line") {
		t.Fatalf("system prompt should document the working_memory block")
	}
	if !strings.Contains(s, "appended to dialogue history") || !strings.Contains(s, "omit the speech field entirely") {
		t.Fatalf("system prompt should document optional appended speech semantics")
	}
	if !strings.Contains(s, "A1 [just updated]: filesystem.list . -> 3 entries") {
		t.Fatalf("system prompt should render action logs with action ids")
	}
	actions := RenderAvailableActions(as)
	if !strings.Contains(actions, "```filesystem") || !strings.Contains(actions, "method: list") || !strings.Contains(actions, "path: .") {
		t.Fatalf("available actions should include filesystem action examples")
	}
	if !strings.Contains(s, "```filesystem") {
		t.Fatalf("system prompt should include filesystem protocol code blocks")
	}
	if !strings.Contains(s, "```apply_patch") {
		t.Fatalf("system prompt should include apply_patch protocol code blocks")
	}
	if strings.Contains(s, "```finish") {
		t.Fatalf("system prompt should not include finish protocol code blocks")
	}
	if !strings.Contains(s, "```task") || !strings.Contains(s, "method: add_child") {
		t.Fatalf("system prompt should include unified task protocol code blocks")
	}
	if !strings.Contains(s, "state: working|idle|finished|request_decision") || !strings.Contains(s, "- finished: the task is currently complete in your judgment.") {
		t.Fatalf("system prompt should document finished state")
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
		WorkingMemory:         "keep the old good lines, inspect fresh output, then continue from the next planned step.",
		PreviousTurnActionIDs: []uint64{1},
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
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{{
				Kind:     llmreply.ReasoningMemEntryKindAgent,
				UnixTime: 1710000001,
				LLMReply: &llmreply.LLMReply{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "queued", Speech: "waiting for parent reply"}},
			}},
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
		"### Previous Turn Working Memory",
		"that is what you should do in this turn",
		"keep the old good lines, inspect fresh output",
		"### Dialogue History",
		"03:00:00.001 You: waiting for parent reply",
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
