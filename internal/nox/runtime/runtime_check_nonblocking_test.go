package runtime_test

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/nox/internal/nox/session"
)

type blockingRuntimeWriteSyncer struct {
	block <-chan struct{}
}

func (w blockingRuntimeWriteSyncer) Write(p []byte) (int, error) {
	<-w.block
	return len(p), nil
}

func (w blockingRuntimeWriteSyncer) Sync() error { return nil }

func TestRuntime_CheckSession_ReturnsEvenIfLoggerSinkWouldBlock(t *testing.T) {
	block := make(chan struct{})
	logger := zap.New(zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(blockingRuntimeWriteSyncer{block: block}),
		zapcore.InfoLevel,
	))
	prev := zap.L()
	zap.ReplaceGlobals(logger)
	defer func() {
		_ = logger.Sync()
		zap.ReplaceGlobals(prev)
		close(block)
	}()

	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() {
		if rt != nil {
			_, _ = rt.ForceExit(context.Background(), "cleanup")
		}
	}()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if _, err := rt.SpawnAgent(context.Background(), tid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CheckSession(context.Background(), tid)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CheckSession: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CheckSession blocked on logger path")
	}

	assertRuntimeForceExitReturns(t, rt, 200*time.Millisecond)
	rt = nil
}

func TestRuntime_CheckSession_NoAgentStillReturns(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", []session.ID{999})
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CheckSession(context.Background(), tid)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CheckSession: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CheckSession without agent blocked")
	}
}

func TestRuntime_CompressSession_ReturnsEvenIfLoggerSinkWouldBlock(t *testing.T) {
	block := make(chan struct{})
	logger := zap.New(zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(blockingRuntimeWriteSyncer{block: block}),
		zapcore.InfoLevel,
	))
	prev := zap.L()
	zap.ReplaceGlobals(logger)
	defer func() {
		_ = logger.Sync()
		zap.ReplaceGlobals(prev)
		close(block)
	}()

	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() {
		if rt != nil {
			_, _ = rt.ForceExit(context.Background(), "cleanup")
		}
	}()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if _, err := rt.SpawnAgent(context.Background(), tid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CompressSession(context.Background(), tid, 0)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CompressSession: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CompressSession blocked on logger path")
	}

	assertRuntimeForceExitReturns(t, rt, 200*time.Millisecond)
	rt = nil
}

func TestRuntime_CompressSession_NoAgentStillReturns(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "t", []session.ID{999})
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CompressSession(context.Background(), tid, 0)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CompressSession: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CompressSession without agent blocked")
	}
}

func assertRuntimeForceExitReturns(t *testing.T, rt interface {
	ForceExit(context.Context, string) ([]session.ID, error)
}, timeout time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := rt.ForceExit(context.Background(), "cleanup")
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ForceExit: %v", err)
		}
	case <-time.After(timeout):
		t.Fatal("ForceExit blocked on logger path")
	}
}
