package agent

import (
	"strings"
	"testing"

	tool2 "github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
)

func TestBuildSystemPrompt_IncludesRequiredSections(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusPending, Summary: "root"})
	_ = g.Add(&task.Task{ID: 2, Status: task.StatusRunning, Summary: "child", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusPending, Summary: "grandchild", Parent: ptrTaskID(2)})

	lc := LocalContext{
		SelfStatus:    llmreply.Status{State: llmreply.StateWorking, Summary: "implemented prompt wording"},
		ActionDeltas:  []string{"d1 recent delta"},
		ActionResults: []string{"r1 filesystem.list . -> 3 entries: cmd/, go.mod, internal/", "r2 echo"},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{{
				Kind:     llmreply.ReasoningMemEntryKindUser,
				UnixTime: 1710000000,
				UserSay:  "please continue",
			}},
		},
	}

	tReg := tool2.NewRegistry()
	_ = tReg.Register(tool2.Echo{})
	_ = tReg.Register(tool2.Filesystem{})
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
	if !strings.Contains(s, "<status>") || !strings.Contains(s, "reasoning:") || strings.Contains(s, "<status_summary>") {
		t.Fatalf("system prompt should document the new status protocol")
	}
	if !strings.Contains(s, "`r1` filesystem.list . -> 3 entries") {
		t.Fatalf("system prompt should render numbered logs")
	}
	actions := RenderAvailableActions(as, tReg)
	if !strings.Contains(actions, `"name":"filesystem"`) || !strings.Contains(actions, `"method":"list"`) || !strings.Contains(actions, `"path":"."`) || strings.Contains(actions, `"request":`) {
		t.Fatalf("available actions should include flattened filesystem tool JSON example")
	}
	if !strings.Contains(s, "finish") {
		t.Fatalf("system prompt should include finish action")
	}
	if !strings.Contains(s, "```tool") {
		t.Fatalf("system prompt should include tool JSON protocol code blocks")
	}
	if !strings.Contains(s, "```finish") {
		t.Fatalf("system prompt should include finish JSON protocol code blocks")
	}
	if !strings.Contains(s, "```add_child") {
		t.Fatalf("system prompt should include add_child JSON protocol code blocks")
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
		SelfStatus:    llmreply.Status{State: llmreply.StateIdle, Summary: "done with current step\nwaiting"},
		ActionDeltas:  []string{"d1 delta one", ""},
		ActionResults: []string{"r1 result line"},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{{
				Kind:     llmreply.ReasoningMemEntryKindAgent,
				UnixTime: 1710000001,
				LLMReply: &llmreply.LLMReply{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "queued", Reasoning: "waiting for parent reply"}},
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
		"### Action Deltas",
		"- `d1` delta one",
		"### Action Results",
		"- `r1` result line",
		"### Reasoning Memories",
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
	tReg := tool2.NewRegistry()
	_ = tReg.Register(tool2.Terminal{Manager: nil})
	_ = tReg.Register(tool2.TerminalInput{Manager: nil})
	as := NewActionSetDefault(tReg)

	actions := RenderAvailableActions(as, tReg)
	if !strings.Contains(actions, `"name":"terminal"`) || !strings.Contains(actions, `"shell":"powershell.exe"`) {
		t.Fatalf("terminal example should use direct input fields, got:\n%s", actions)
	}
	if strings.Contains(actions, `"name":"terminal","input":{"method":`) || strings.Contains(actions, `"method":"create"`) {
		t.Fatalf("terminal example should not include input.method, got:\n%s", actions)
	}
	if !strings.Contains(actions, `"name":"terminal_input"`) || !strings.Contains(actions, `"pid":1234`) || !strings.Contains(actions, `"text":"dir"`) || !strings.Contains(actions, `"append_newline":true`) {
		t.Fatalf("terminal_input example should use direct input fields, got:\n%s", actions)
	}
	if strings.Contains(actions, `"method":"send"`) {
		t.Fatalf("terminal_input example should not include input.method, got:\n%s", actions)
	}
}

func ptrTaskID(id task.TaskID) *task.TaskID { return &id }
