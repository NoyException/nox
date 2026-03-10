package action

import (
	"encoding/json"
	"testing"
)

func TestMarshalAudit_TaskAction(t *testing.T) {
	b, err := MarshalAudit(Action{Kind: KindTask, Task: &TaskPayload{Method: "patch", TaskID: 7, Summary: "done"}})
	if err != nil {
		t.Fatalf("MarshalAudit: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["kind"] != string(KindTask) {
		t.Fatalf("expected kind %q, got %v", KindTask, m["kind"])
	}
	taskValue, ok := m["task"].(map[string]any)
	if !ok || taskValue["task_id"] == nil {
		t.Fatalf("expected task payload, got %#v", m["task"])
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
