package tui

import (
	"errors"
	"os"
	"testing"
)

func TestCrashLogger_RecordAnomalyDoesNotWriteWithoutRealFailure(t *testing.T) {
	dir := t.TempDir()
	logger := &crashLogger{
		dir:         dir,
		anomalySeen: map[string]struct{}{},
	}

	logger.RecordAnomaly("sanitize", "stripped control bytes", map[string]any{"field": "input"})

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no files after anomaly-only record, got %d", len(entries))
	}
}

func TestCrashLogger_RecordErrorFlushesPendingAnomalies(t *testing.T) {
	dir := t.TempDir()
	logger := &crashLogger{
		dir:         dir,
		anomalySeen: map[string]struct{}{},
	}

	logger.RecordAnomaly("sanitize", "stripped control bytes", map[string]any{"field": "input"})
	logger.RecordError("render", errors.New("boom"), nil, false)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected anomaly plus error files after real failure, got %d", len(entries))
	}
}
