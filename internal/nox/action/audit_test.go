package action

import (
	"encoding/json"
	"testing"
)

func TestMarshalAudit_FinishAction(t *testing.T) {
	b, err := MarshalAudit(Action{Kind: KindFinish, Finish: &FinishPayload{Reason: "ok"}})
	if err != nil {
		t.Fatalf("MarshalAudit: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["kind"] != string(KindFinish) {
		t.Fatalf("expected kind %q, got %v", KindFinish, m["kind"])
	}
	finish, ok := m["finish"].(map[string]any)
	if !ok || finish["reason"] != "ok" {
		t.Fatalf("expected finish.reason ok, got %#v", m["finish"])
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
