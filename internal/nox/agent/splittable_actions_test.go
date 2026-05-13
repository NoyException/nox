package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmprompt"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestRenderAvailableActions_IncludesAddChildAndPatchSchema(t *testing.T) {
	workerRendered := llmprompt.RenderAvailableActions(promptPermissionSnapshotPtr(NewPermissionGroupsWorker()), llmreply.ProtocolXMLReply)
	if !strings.Contains(workerRendered, "Use `durable` for long-lived memory that must survive later prompt compression") {
		t.Fatalf("expected durable section to explain long-term memory purpose, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "code.transcode(path: str, encoding: str) -> (changed: bool, err: str)") || !strings.Contains(workerRendered, "`utf-8`, `utf-8-bom`, `utf-16le`, `utf-16le-bom`, `utf-16be`, `utf-16be-bom`, `gbk`") {
		t.Fatalf("expected worker code docs with supported encodings, got:\n%s", workerRendered)
	}
	if strings.Contains(workerRendered, "code.replace(") || strings.Contains(workerRendered, "code.insert_before(") || strings.Contains(workerRendered, "code.insert_after(") || strings.Contains(workerRendered, "code.replace_all(") {
		t.Fatalf("expected code docs to expose only apply_patch/transcode edit helpers, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "durable.validate_assumption(assumption_id: str) -> err: str") || !strings.Contains(workerRendered, "durable.resolve_thread(thread_id: str, resolution: str) -> err: str") {
		t.Fatalf("expected durable variants to be expanded explicitly, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "durable.spoken_language(spoken_language: str) -> err: str") {
		t.Fatalf("expected durable spoken_language helper in docs, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "### quota") || !strings.Contains(workerRendered, "quota.limit(name: str) -> int | None") || !strings.Contains(workerRendered, "quota.groups() -> list[str]") {
		t.Fatalf("expected quota inspection library docs, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "### matcher") || !strings.Contains(workerRendered, "matcher.matches(pattern: str | pattern, text: str) -> bool") {
		t.Fatalf("expected matcher helper docs, got:\n%s", workerRendered)
	}
	if strings.Contains(workerRendered, "fs.unpin") {
		t.Fatalf("did not expect deprecated fs.unpin docs, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "## Script Rules") || !strings.Contains(workerRendered, "Methods that may fail return zero or more normal values followed by `err: str` as the last return value.") || !strings.Contains(workerRendered, "If a failed call is severe and should stop the script, call `fail(err)` yourself.") {
		t.Fatalf("expected compact script rules guidance, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "Within the step budget and method quotas, prefer executing as much independent useful work as you can in one script.") {
		t.Fatalf("expected term and budget guidance in script rules, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "Built in by default: `math`") || !strings.Contains(workerRendered, "`json` for `json.encode`, `json.decode`, `json.indent`") {
		t.Fatalf("expected built-in math/json docs, got:\n%s", workerRendered)
	}
	if strings.Contains(workerRendered, "load(\"regex\", \"regex\")") {
		t.Fatalf("did not expect deprecated regex load docs, got:\n%s", workerRendered)
	}
	if !strings.Contains(workerRendered, "Other libraries and direct external access are disabled.") {
		t.Fatalf("expected library restriction guidance, got:\n%s", workerRendered)
	}
	if strings.Contains(workerRendered, "### session") || strings.Contains(workerRendered, "session.add_child(") {
		t.Fatalf("worker should not render session docs, got:\n%s", workerRendered)
	}
	if strings.Contains(workerRendered, "### control") {
		t.Fatalf("worker should not render control docs, got:\n%s", workerRendered)
	}

	supervisorRendered := llmprompt.RenderAvailableActions(promptPermissionSnapshotPtr(NewPermissionGroupsSupervisor()), llmreply.ProtocolXMLReply)
	supervisorLower := strings.ToLower(supervisorRendered)
	if !strings.Contains(supervisorRendered, "### session") || !strings.Contains(supervisorRendered, "session.add_child(") {
		t.Fatalf("expected supervisor session docs in actions, got:\n%s", supervisorRendered)
	}
	if !strings.Contains(supervisorRendered, "session.add_child(summary: str") || !strings.Contains(supervisorRendered, "session.delete(session_id: int)") {
		t.Fatalf("expected supervisor typed session command signatures in actions, got:\n%s", supervisorRendered)
	}
	if !strings.Contains(supervisorLower, "splittable: bool | none") || !strings.Contains(supervisorLower, "deps: list[int] | none") || !strings.Contains(supervisorLower, "scope: dict | none") {
		t.Fatalf("expected supervisor typed session argument docs in actions, got:\n%s", supervisorRendered)
	}
	if !strings.Contains(supervisorRendered, "`priority` accepts `P0`, `P1`, `P2`, `P3`") {
		t.Fatalf("expected supervisor session field notes for priority levels, got:\n%s", supervisorRendered)
	}
	if !strings.Contains(supervisorRendered, "Do not create a child session for small, linear work") {
		t.Fatalf("expected supervisor session section guidance, got:\n%s", supervisorRendered)
	}
	if strings.Contains(supervisorRendered, "### code") || strings.Contains(supervisorRendered, "code.transcode(") {
		t.Fatalf("supervisor should not render code docs, got:\n%s", supervisorRendered)
	}
}

func TestAgent_SessionOverviewHidesPatchAndAddChildWhenNotSplittable(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus", Splittable: false})
	requester := newRecordingLLMRequester(1)
	a := NewAgent(1, 1, newTestAgentRuntimeFromParts(staticOverviewProvider{overview: &session.Overview{Graph: g}}, requester), AgentOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go a.RunWithEmit(ctx, func(action.Action) {})

	a.Mailbox() <- event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("continue")}})}

	select {
	case call := <-requester.ch:
		if call.sid != 1 || len(assemblePromptMessages(a.overview(), call.sid, call.req)) == 0 {
			t.Fatalf("expected llm request, got %+v", call)
		}
	case <-time.After(750 * time.Millisecond):
		t.Fatalf("timed out waiting for llm request")
	}

	if a.permissionGroups.Allows(PermissionGroupSession) {
		t.Fatalf("session permission should be hidden for non-splittable session")
	}
}

func TestRenderAvailableActions_HidesLibrariesWithoutPermission(t *testing.T) {
	groups := NewPermissionGroupsWorker()
	groups.Deny(PermissionGroupSession)
	groups.Deny(PermissionGroupDurable)
	rendered := llmprompt.RenderAvailableActions(promptPermissionSnapshotPtr(groups), llmreply.ProtocolXMLReply)
	if strings.Contains(rendered, "### session") || strings.Contains(rendered, "session.add_child(") {
		t.Fatalf("did not expect session docs without session permission, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "### durable") || strings.Contains(rendered, "durable.set_objective(") {
		t.Fatalf("did not expect durable docs without durable permission, got:\n%s", rendered)
	}
}

func TestDefaultPermissionGroups_Roles(t *testing.T) {
	worker := NewPermissionGroupsWorker()
	if !worker.Allows(PermissionGroupFS) || !worker.Allows(PermissionGroupCode) || !worker.Allows(PermissionGroupWeb) || !worker.Allows(PermissionGroupTerm) {
		t.Fatalf("worker should include fs/code/web/term permissions")
	}
	if worker.Allows(PermissionGroupSession) || worker.Allows(PermissionGroupControl) {
		t.Fatalf("worker should not include session/control permissions")
	}

	reviewer := NewPermissionGroupsReviewer()
	if !reviewer.Allows(PermissionGroupFS) || !reviewer.Allows(PermissionGroupWeb) || !reviewer.Allows(PermissionGroupTerm) {
		t.Fatalf("reviewer should include fs/web/term permissions")
	}
	if reviewer.Allows(PermissionGroupCode) || reviewer.Allows(PermissionGroupSession) || reviewer.Allows(PermissionGroupControl) {
		t.Fatalf("reviewer should not include code/session/control permissions")
	}

	supervisor := NewPermissionGroupsSupervisor()
	if !supervisor.Allows(PermissionGroupFS) || !supervisor.Allows(PermissionGroupWeb) || !supervisor.Allows(PermissionGroupTerm) || !supervisor.Allows(PermissionGroupSession) || !supervisor.Allows(PermissionGroupControl) {
		t.Fatalf("supervisor should include fs/web/term/session/control permissions")
	}
	if supervisor.Allows(PermissionGroupCode) {
		t.Fatalf("supervisor should not include code permission")
	}
}
