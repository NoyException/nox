package runtime_test

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/nox/internal/nox/task"
)

type blockingRuntimeWriteSyncer struct {
	block <-chan struct{}
}

func (w blockingRuntimeWriteSyncer) Write(p []byte) (int, error) {
	<-w.block
	return len(p), nil
}

func (w blockingRuntimeWriteSyncer) Sync() error { return nil }

func TestRuntime_CheckTask_ReturnsEvenIfLoggerSinkWouldBlock(t *testing.T) {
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
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := rt.SpawnAgent(context.Background(), tid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CheckTask(context.Background(), tid)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CheckTask: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CheckTask blocked on logger path")
	}
}

func TestRuntime_CheckTask_NoAgentStillReturns(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", []task.TaskID{999})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CheckTask(context.Background(), tid)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CheckTask: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CheckTask without agent blocked")
	}
}

func TestRuntime_CompressTask_ReturnsEvenIfLoggerSinkWouldBlock(t *testing.T) {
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
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := rt.SpawnAgent(context.Background(), tid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CompressTask(context.Background(), tid, 0)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CompressTask: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CompressTask blocked on logger path")
	}
}

func TestRuntime_CompressTask_NoAgentStillReturns(t *testing.T) {
	rt, err := newRuntimeWithConfigForTest(Config{})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer func() { _ = rt.Close() }()

	tid, err := rt.CreateTask(context.Background(), "t", []task.TaskID{999})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- rt.CompressTask(context.Background(), tid, 0)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("CompressTask: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("CompressTask without agent blocked")
	}
}
