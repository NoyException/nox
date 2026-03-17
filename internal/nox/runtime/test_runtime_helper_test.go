package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/bootstrap"
	"github.com/nox/internal/nox/llm"
	runtimepkg "github.com/nox/internal/nox/runtime"
)

type Runtime = runtimepkg.Runtime
type Config = runtimepkg.Config

func defaultRootTaskSummaryForTest() string {
	return runtimepkg.DefaultRootTaskSummary()
}

func llmRequestTimeoutForTest(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	return runtimepkg.LLMRequestTimeout(prov, timeoutMS)
}

func llmContextTimeoutForTest(prov llm.Provider, timeoutMS int64) (time.Duration, bool) {
	return runtimepkg.LLMContextTimeout(prov, timeoutMS)
}

func llmRequestContextForTest(ctx context.Context, timeout time.Duration, hasTimeout bool) (context.Context, context.CancelFunc) {
	return runtimepkg.LLMRequestContext(ctx, timeout, hasTimeout)
}

func newRuntimeForTest(logPath string) (*Runtime, error) {
	return bootstrap.NewRuntime(bootstrap.RuntimeConfig{LogPath: logPath})
}

func newRuntimeWithConfigForTest(cfg Config) (*Runtime, error) {
	return bootstrap.NewRuntime(bootstrap.RuntimeConfig{
		LogPath:                              cfg.LogPath,
		ProjectRoot:                          cfg.ProjectRoot,
		LLMProvider:                          cfg.LLMProvider,
		LLMModel:                             cfg.LLMModel,
		LLMStream:                            cfg.LLMStream,
		HistoryCompressionTriggerTokenBudget: cfg.HistoryCompressionTriggerTokenBudget,
		HistoryCompressionTargetTokenBudget:  cfg.HistoryCompressionTargetTokenBudget,
		OpenAIAPIKey:                         cfg.OpenAIAPIKey,
		OpenAIBaseURL:                        cfg.OpenAIBaseURL,
		DeepSeekAPIKey:                       cfg.DeepSeekAPIKey,
		DeepSeekBaseURL:                      cfg.DeepSeekBaseURL,
	})
}

func requireRuntime(tb testing.TB, rt *Runtime, err error) *Runtime {
	tb.Helper()
	if err != nil {
		tb.Fatalf("new runtime: %v", err)
	}
	return rt
}
