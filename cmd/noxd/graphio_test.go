package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nox/internal/nox/session"
)

func TestLoadSessions_JSONArray(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "graph.json")
	if err := os.WriteFile(p, []byte(`[
  {"id": 1, "summary": "A", "status": "ready"},
  {"id": 2, "summary": "B", "status": "pending", "deps": [1]}
]`), 0o600); err != nil {
		t.Fatal(err)
	}

	sessions, err := loadSessions(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(sessions))
	}
	if sessions[0].ID != 1 || sessions[1].Deps[0] != 1 {
		t.Fatalf("unexpected sessions parsed: %+v", sessions)
	}
	_ = session.ID(0)
}

func TestLoadSessions_JSONL(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "graph.jsonl")
	if err := os.WriteFile(p, []byte(`{"id": 1, "summary": "A"}
{"id": 2, "summary": "B", "deps": [1]}
`), 0o600); err != nil {
		t.Fatal(err)
	}

	sessions, err := loadSessions(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(sessions))
	}
	if sessions[0].ID != 1 || len(sessions[1].Deps) != 1 || sessions[1].Deps[0] != 1 {
		t.Fatalf("unexpected sessions parsed: %+v", sessions)
	}
}
