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
	rendered := BuildDeveloperPolicyPrompt(nil, llmreply.ProtocolXMLReply)
	if !strings.Contains(rendered, "inside the `<speak>...</speak>` block") {
		t.Fatalf("expected xml policy to mention <speak> block, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "protocol-defined `speak` field") {
		t.Fatalf("did not expect xml policy to mention speak field, got:\n%s", rendered)
	}
}

func TestBuildDeveloperPolicyPrompt_UsesJSONSpeakFieldGuidance(t *testing.T) {
	rendered := BuildDeveloperPolicyPrompt(nil, llmreply.ProtocolResponsesJSON)
	if !strings.Contains(rendered, "protocol-defined `speak` field") {
		t.Fatalf("expected json policy to mention speak field, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "inside the `<speak>...</speak>` block") {
		t.Fatalf("did not expect json policy to mention <speak> block, got:\n%s", rendered)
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
