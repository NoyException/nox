package llmprompt

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

func TestBuildDeveloperCurrentStatePrompt_RendersPersistedSpokenLanguage(t *testing.T) {
	g := session.NewGraph()
	_ = g.Add(&session.Session{ID: 1, Status: session.StatusRunning, Summary: "focus"})

	rendered := BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: g}, 1, promptstate.LocalContext{
		DurableState: promptstate.DurableState{SpokenLanguage: "Chinese"},
	}, nil, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "Spoken Language:") || !strings.Contains(rendered, "- Chinese") {
		t.Fatalf("expected persisted spoken language, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "Default to the user's language unless the user explicitly requests another language") {
		t.Fatalf("did not expect reminder when spoken language is already persisted, got:\n%s", rendered)
	}
}

func TestBuildDeveloperPolicyPrompt_UsesXMLSpeakBlockGuidance(t *testing.T) {
	rendered := BuildDeveloperPolicyPrompt(session.RoleWorker, nil, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "inside the `<speak>...</speak>` block") {
		t.Fatalf("expected xml policy to mention <speak> block, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "protocol-defined `speak` field") {
		t.Fatalf("did not expect xml policy to mention speak field, got:\n%s", rendered)
	}
}

func TestBuildDeveloperPolicyPrompt_UsesJSONSpeakFieldGuidance(t *testing.T) {
	rendered := BuildDeveloperPolicyPrompt(session.RoleWorker, nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "protocol-defined `speak` field") {
		t.Fatalf("expected json policy to mention speak field, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "inside the `<speak>...</speak>` block") {
		t.Fatalf("did not expect json policy to mention <speak> block, got:\n%s", rendered)
	}
}

func TestBuildWorkerDeveloperPolicyPrompt_UsesWorkerExpectation(t *testing.T) {
	rendered := BuildWorkerDeveloperPolicyPrompt(nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "deliver working code, not just a plan") {
		t.Fatalf("expected worker policy to preserve worker expectation, got:\n%s", rendered)
	}
}

func TestBuildWorkerDeveloperPolicyPrompt_UsesSectionBlocks(t *testing.T) {
	rendered := BuildWorkerDeveloperPolicyPrompt(nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "# General\n\n") || !strings.Contains(rendered, "# Presenting your work and final message\n\n") || !strings.Contains(rendered, "# Starlark Runtime\n\n") {
		t.Fatalf("expected worker policy to be assembled from top-level section blocks, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "## General") {
		t.Fatalf("did not expect nested top-level headings, got:\n%s", rendered)
	}
}

func TestBuildDeveloperPolicyPrompt_UsesReviewerSpecificExpectation(t *testing.T) {
	rendered := BuildDeveloperPolicyPrompt(session.RoleReviewer, nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "perform a code review, not an implementation pass") {
		t.Fatalf("expected reviewer policy to emphasize review behavior, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "# Code Implementation") {
		t.Fatalf("did not expect reviewer policy to retain code implementation section, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "# Review Practice") {
		t.Fatalf("expected reviewer policy to include review-specific section, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "deliver working code, not just a plan") {
		t.Fatalf("did not expect reviewer policy to reuse worker expectation, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "For review requests, lead with findings first, ordered by severity") {
		t.Fatalf("expected reviewer presentation block to differ from worker, got:\n%s", rendered)
	}
}

func TestBuildDeveloperPolicyPrompt_UsesSupervisorSpecificExpectation(t *testing.T) {
	rendered := BuildDeveloperPolicyPrompt(session.RoleSupervisor, nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "coordinate and unblock work across the session tree") {
		t.Fatalf("expected supervisor policy to emphasize coordination behavior, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "# Code Implementation") {
		t.Fatalf("did not expect supervisor policy to retain code implementation section, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "# Coordination and Delegation") || !strings.Contains(rendered, "# Session Oversight") {
		t.Fatalf("expected supervisor policy to include supervisor-specific sections, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "deliver working code, not just a plan") {
		t.Fatalf("did not expect supervisor policy to reuse worker expectation, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Lead with the most important coordination outcome") {
		t.Fatalf("expected supervisor presentation block to differ from worker, got:\n%s", rendered)
	}
}

func TestBuildDeveloperPolicyPrompt_DefaultsToWorkerPolicy(t *testing.T) {
	fromDispatcher := BuildDeveloperPolicyPrompt("", nil, llmreply.ProtocolResponsesJSON)
	worker := BuildWorkerDeveloperPolicyPrompt(nil, llmreply.ProtocolResponsesJSON)
	if fromDispatcher != worker {
		t.Fatalf("expected default role to dispatch to worker policy")
	}
}

func TestBuildDeveloperCurrentStatePrompt_UsesXMLReminderWhenSpokenLanguageMissing(t *testing.T) {
	rendered := BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: session.NewGraph()}, 1, promptstate.LocalContext{}, nil, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "Reminder: set the language for `<speak>...</speak>` replies with `durable.spoken_language(...)`.") {
		t.Fatalf("expected xml durable reminder, got:\n%s", rendered)
	}
}

func TestBuildDeveloperCurrentStatePrompt_UsesJSONReminderWhenSpokenLanguageMissing(t *testing.T) {
	rendered := BuildDeveloperCurrentStatePrompt(&session.Overview{Graph: session.NewGraph()}, 1, promptstate.LocalContext{}, nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "Reminder: set the language for `speak` replies with `durable.spoken_language(...)`.") {
		t.Fatalf("expected json durable reminder, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "<speak>") {
		t.Fatalf("did not expect xml reminder in json mode, got:\n%s", rendered)
	}
}

func TestRenderAvailableActions_UsesXMLSpeakBlockGuidance(t *testing.T) {
	rendered := RenderAvailableActions(nil, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "persists the language you should use in `<speak>...</speak>` replies") {
		t.Fatalf("expected xml durable guidance to mention <speak> replies, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "do not spend your optional `<speak>...</speak>` block just restating the same plan") {
		t.Fatalf("expected xml plan guidance to mention <speak> block, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "`speak` replies") || strings.Contains(rendered, "`speak` field") {
		t.Fatalf("did not expect xml render to mention json speak field, got:\n%s", rendered)
	}
}

func TestRenderAvailableActions_UsesJSONSpeakFieldGuidance(t *testing.T) {
	rendered := RenderAvailableActions(nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "persists the language you should use in `speak` replies") {
		t.Fatalf("expected json durable guidance to mention speak replies, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "do not spend your optional `speak` field just restating the same plan") {
		t.Fatalf("expected json plan guidance to mention speak field, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "`<speak>...</speak>` replies") || strings.Contains(rendered, "`<speak>...</speak>` block") {
		t.Fatalf("did not expect json render to mention xml speak block, got:\n%s", rendered)
	}
}
