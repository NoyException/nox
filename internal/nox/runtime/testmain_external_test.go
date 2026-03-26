package runtime_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	cleanupRuntimeSourceArtifacts()
	code := m.Run()
	cleanupRuntimeSourceArtifacts()
	os.Exit(code)
}

func cleanupRuntimeSourceArtifacts() {
	_ = os.RemoveAll(filepath.Join(".", "session-state"))
	_ = os.RemoveAll(filepath.Join(".", ".nox"))
}
