package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nox/internal/nox/bootstrap"
	noxconfig "github.com/nox/internal/nox/config"
)

func TestRestoreRuntimeFromPersistence_ReplaysExistingLog(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	cfg, err := noxconfig.DefaultRuntimeWithLogPath(logPath).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := bootstrap.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := rt.CreateWorkerSession(ctx, "restored", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}

	rt2, err := bootstrap.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	restored, err := restoreRuntimeFromPersistence(ctx, rt2, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !restored {
		t.Fatal("expected runtime to restore existing state")
	}
	if rt2.ReplayLLMMode() {
		t.Fatal("expected restore to resume live llm mode")
	}
	if got := len(rt2.Overview().Graph.Sessions); got != 1 {
		t.Fatalf("restored sessions=%d want 1", got)
	}
}

func TestRestoreRuntimeFromPersistence_FallsBackToIndexSnapshot(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	cfg, err := noxconfig.DefaultRuntimeWithLogPath(logPath).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := bootstrap.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := rt.CreateWorkerSession(ctx, "snapshot-only", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}

	rt2, err := bootstrap.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()

	restored, err := restoreRuntimeFromPersistence(ctx, rt2, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !restored {
		t.Fatal("expected runtime to restore from index snapshot")
	}
	if rt2.ReplayLLMMode() {
		t.Fatal("expected restore from index snapshot to resume live llm mode")
	}
	if got := len(rt2.Overview().Graph.Sessions); got != 1 {
		t.Fatalf("restored sessions=%d want 1", got)
	}
}

func TestRestoreRuntimeFromPersistence_EmptyNoxStateDoesNotError(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")

	cfg, err := noxconfig.DefaultRuntimeWithLogPath(logPath).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := bootstrap.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	restored, err := restoreRuntimeFromPersistence(context.Background(), rt, logPath)
	if err != nil {
		t.Fatal(err)
	}
	if restored {
		t.Fatal("expected empty .nox state to skip restore")
	}
}
