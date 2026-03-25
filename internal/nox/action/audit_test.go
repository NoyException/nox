package action

import (
	"encoding/json"
	"testing"
)

func TestMarshalAudit_SessionAction(t *testing.T) {
	b, err := MarshalAudit(Action{Kind: KindSession, Session: &SessionPayload{Method: "patch", SessionID: 7, Summary: "done"}})
	if err != nil {
		t.Fatalf("MarshalAudit: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["kind"] != string(KindSession) {
		t.Fatalf("expected kind %q, got %v", KindSession, m["kind"])
	}
	sessionValue, ok := m["session"].(map[string]any)
	if !ok || sessionValue["session_id"] == nil {
		t.Fatalf("expected session payload, got %#v", m["session"])
	}
}

func TestMarshalAudit_ToolAction(t *testing.T) {
	b, err := MarshalAudit(Action{Kind: KindFilesystem, Filesystem: &FilesystemPayload{Method: "list", Path: "."}})
	if err != nil {
		t.Fatalf("MarshalAudit: %v", err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["kind"] != string(KindFilesystem) {
		t.Fatalf("expected kind %q, got %v", KindFilesystem, m["kind"])
	}
}
