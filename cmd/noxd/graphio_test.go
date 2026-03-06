package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nox/internal/nox/task"
)

func TestLoadTasks_JSONArray(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "graph.json")
	if err := os.WriteFile(p, []byte(`[
  {"id": 1, "summary": "A", "status": "ready"},
  {"id": 2, "summary": "B", "status": "pending", "deps": [1]}
]`), 0o600); err != nil {
		t.Fatal(err)
	}

	tasks, err := loadTasks(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(tasks))
	}
	if tasks[0].ID != 1 || tasks[1].Deps[0] != 1 {
		t.Fatalf("unexpected tasks parsed: %+v", tasks)
	}
	_ = task.TaskID(0)
}

func TestLoadTasks_JSONL(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "graph.jsonl")
	if err := os.WriteFile(p, []byte(`{"id": 1, "summary": "A"}
{"id": 2, "summary": "B", "deps": [1]}
`), 0o600); err != nil {
		t.Fatal(err)
	}

	tasks, err := loadTasks(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(tasks))
	}
	if tasks[0].ID != 1 || len(tasks[1].Deps) != 1 || tasks[1].Deps[0] != 1 {
		t.Fatalf("unexpected tasks parsed: %+v", tasks)
	}
}
