package action

import (
	"encoding/json"
	"testing"
)

func TestMarshalAudit_PatchAction(t *testing.T) {
	b, err := MarshalAudit(Action{Kind: KindPatch, Patch: &PatchPayload{TaskID: 7, Patch: map[string]any{"summary": "done"}}})
	if err != nil {
		t.Fatalf("MarshalAudit: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["kind"] != string(KindPatch) {
		t.Fatalf("expected kind %q, got %v", KindPatch, m["kind"])
	}
	patch, ok := m["patch"].(map[string]any)
	if !ok || patch["task_id"] == nil {
		t.Fatalf("expected patch payload, got %#v", m["patch"])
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
