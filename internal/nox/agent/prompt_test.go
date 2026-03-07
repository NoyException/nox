package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/task"
	"github.com/nox/internal/nox/tool"
)

func TestBuildSystemPrompt_IncludesRequiredSections(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusReady, Summary: "root"})
	_ = g.Add(&task.Task{ID: 2, Status: task.StatusRunning, Summary: "child", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusReady, Summary: "grandchild", Parent: ptrTaskID(2)})

	lc := LocalContext{
		SelfStatus:  llmreply.Status{State: llmreply.StateWorking, Summary: "implemented prompt wording"},
		ToolDeltas:  []string{"d1 recent delta"},
		ToolResults: []string{"r1 filesystem.list . -> 3 entries: cmd/, go.mod, internal/", "r2 echo"},
		ChildStatus: map[string]llmreply.Status{"3": {State: llmreply.StateIdle, Summary: "waiting"}},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{{
				Kind:     llmreply.ReasoningMemEntryKindUser,
				UnixTime: 1710000000,
				UserSay:  "please continue",
			}},
		},
	}

	tReg := tool.NewRegistry()
	_ = tReg.Register(tool.Echo{})
	_ = tReg.Register(tool.Filesystem{})
	as := NewActionSetDefault(tReg)

	s := BuildSystemPrompt(g, 2, lc, as, tReg)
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
	if !strings.Contains(s, "decompose it into child tasks") || !strings.Contains(s, "assign agents to suitable child tasks") || !strings.Contains(s, "supervise child execution") {
		t.Fatalf("system prompt should explain decomposition, assignment, and supervision responsibilities")
	}
	if !strings.Contains(s, "You can only spawn agent when a child task status is ready to make it advance.") {
		t.Fatalf("system prompt should explain spawn guidance for ready child tasks")
	}
	if !strings.Contains(s, "[2]") {
		t.Fatalf("system prompt should mention focused task")
	}
	if !strings.Contains(s, "[3]") {
		t.Fatalf("system prompt should expose direct child task ids")
	}
	if !strings.Contains(s, "[?] (ready) root") {
		t.Fatalf("system prompt should mask unrelated task ids")
	}
	if !strings.Contains(s, "### Self Status") || !strings.Contains(s, "### Tool Results") || !strings.Contains(s, "### Child Status") {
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
}

func TestRenderTaskTree_MasksNonFocusAndNonChildIDs(t *testing.T) {
	g := task.NewGraph()
	_ = g.Add(&task.Task{ID: 1, Status: task.StatusReady, Summary: "root", Children: []task.TaskID{2, 4}})
	_ = g.Add(&task.Task{ID: 2, Status: task.StatusRunning, Summary: "focus", Parent: ptrTaskID(1), Children: []task.TaskID{3}})
	_ = g.Add(&task.Task{ID: 3, Status: task.StatusReady, Summary: "child ready", Parent: ptrTaskID(2)})
	_ = g.Add(&task.Task{ID: 4, Status: task.StatusBlocked, Summary: "sibling", Parent: ptrTaskID(1)})
	_ = g.Add(&task.Task{ID: 5, Status: task.StatusPending, Summary: "other root"})

	rendered := RenderTaskTree(g, 2)
	want := []string{
		"- [?] (ready) root",
		"- [2] **FOCUS** (running) focus",
		"- [3] (ready) child ready",
		"- [?] (blocked) sibling",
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
	lc := LocalContext{
		SelfStatus: llmreply.Status{State: llmreply.StateIdle, Summary: "done with current step\nwaiting"},
		ChildStatus: map[string]llmreply.Status{
			"9": {State: llmreply.StateWorking, Summary: "running child"},
			"3": {State: llmreply.StateIdle, Summary: "queued"},
		},
		ToolDeltas:  []string{"d1 delta one", ""},
		ToolResults: []string{"r1 result line"},
		ReasoningMem: llmreply.ReasoningMem{
			Entries: []llmreply.ReasoningMemEntry{{
				Kind:     llmreply.ReasoningMemEntryKindAgent,
				UnixTime: 1710000001,
				LLMReply: &llmreply.LLMReply{Status: llmreply.Status{State: llmreply.StateIdle, Summary: "queued", Reasoning: "waiting for parent reply"}},
			}},
		},
		LLMParseErrors: []string{"bad format"},
	}

	rendered := RenderLocalContext(lc)
	want := []string{
		"### Self Status",
		"- state: `idle`",
		"- summary: done with current step\\nwaiting",
		"### Child Status",
		"- task 3: state=`idle`; summary=queued",
		"- task 9: state=`working`; summary=running child",
		"### Tool Deltas",
		"- `d1` delta one",
		"### Tool Results",
		"- `r1` result line",
		"### Reasoning Memories",
		"03:00:00.001 You: waiting for parent reply",
		"### Parse Errors",
	}
	for _, w := range want {
		if !strings.Contains(rendered, w) {
			t.Fatalf("rendered LocalContext missing %q in:\n%s", w, rendered)
		}
	}
	if strings.Contains(rendered, `"self_status"`) || strings.Contains(rendered, `{`) {
		t.Fatalf("rendered LocalContext should be markdown-style, got:\n%s", rendered)
	}
}

func TestRenderAvailableActions_TerminalExamplesUseDirectInputFields(t *testing.T) {
	tReg := tool.NewRegistry()
	_ = tReg.Register(tool.Terminal{Manager: nil})
	_ = tReg.Register(tool.TerminalInput{Manager: nil})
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
