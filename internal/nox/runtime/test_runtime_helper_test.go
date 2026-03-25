package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/bootstrap"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/llm"
	runtimepkg "github.com/nox/internal/nox/runtime"
)

type Runtime = runtimepkg.Runtime

type Config struct {
	LogPath string

	WorkspaceRoot string

	LLMProvider string
	LLMModel    string
	LLMStream   bool

	HistoryCompressionTriggerTokenBudget int
	HistoryCompressionTargetTokenBudget  int

	OpenAIAPIKey  string
	OpenAIBaseURL string

	DeepSeekAPIKey  string
	DeepSeekBaseURL string
}

func defaultRootTaskSummaryForTest() string {
	return runtimepkg.DefaultRootTaskSummary()
}

func llmRequestTimeoutForTest(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return runtimepkg.LLMRequestTimeout(prov, timeoutMS)
}

func llmContextTimeoutForTest(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return runtimepkg.LLMContextTimeout(prov, timeoutMS)
}

func llmFirstDeltaTimeoutForTest(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return runtimepkg.LLMFirstDeltaTimeout(prov, timeoutMS)
}

func llmDeltaIdleTimeoutForTest(prov llm.ProviderType, timeoutMS int64) (time.Duration, bool) {
	return runtimepkg.LLMDeltaIdleTimeout(prov, timeoutMS)
}

func llmRequestContextForTest(ctx context.Context, timeout time.Duration, hasTimeout bool) (context.Context, context.CancelFunc) {
	return runtimepkg.LLMRequestContext(ctx, timeout, hasTimeout)
}

func newRuntimeForTest(logPath string) (*Runtime, error) {
	return bootstrap.NewRuntime(noxconfig.DefaultRuntimeWithLogPath(logPath))
}

func newRuntimeWithConfigForTest(cfg Config) (*Runtime, error) {
	rtCfg := noxconfig.DefaultRuntime()
	rtCfg.Global.LogPath = cfg.LogPath
	rtCfg.Global.LLM.Provider = cfg.LLMProvider
	rtCfg.Global.LLM.Model = cfg.LLMModel
	rtCfg.Global.LLM.Stream = cfg.LLMStream
	rtCfg.Global.HistoryCompression.TriggerTokenBudget = cfg.HistoryCompressionTriggerTokenBudget
	rtCfg.Global.HistoryCompression.TargetTokenBudget = cfg.HistoryCompressionTargetTokenBudget
	rtCfg.Global.Providers.OpenAI.APIKey = cfg.OpenAIAPIKey
	rtCfg.Global.Providers.OpenAI.BaseURL = cfg.OpenAIBaseURL
	rtCfg.Global.Providers.DeepSeek.APIKey = cfg.DeepSeekAPIKey
	rtCfg.Global.Providers.DeepSeek.BaseURL = cfg.DeepSeekBaseURL
	rtCfg.Agent.WorkspaceRoot = cfg.WorkspaceRoot
	return bootstrap.NewRuntime(rtCfg)
}

func requireRuntime(tb testing.TB, rt *Runtime, err error) *Runtime {
	tb.Helper()
	if err != nil {
		tb.Fatalf("new runtime: %v", err)
	}
	return rt
}
