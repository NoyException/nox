package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	noxconfig "github.com/nox/internal/nox/config"
	"gopkg.in/yaml.v3"
)

type runtimeConfigFlags struct {
	llmProvider                     *string
	llmModel                        *string
	historyCompressionTriggerTokens *int
	historyCompressionTargetTokens  *int
	openAIKey                       *string
	openAIBase                      *string
	deepSeekKey                     *string
	deepSeekBase                    *string
	terminalWhitelistFile           *string
}

func bindRuntimeConfigFlags(fs *flag.FlagSet) runtimeConfigFlags {
	defaults := runtimeGlobalDefaultsFromEnv()
	return runtimeConfigFlags{
		llmProvider: fs.String("llm-provider", defaults.LLM.Provider, "llm provider: mock|human|openai|deepseek"),
		llmModel:    fs.String("llm-model", defaults.LLM.Model, "llm model"),
		historyCompressionTriggerTokens: fs.Int(
			"history-compression-trigger-tokens",
			defaults.HistoryCompression.TriggerTokenBudget,
			"estimated prompt token threshold that triggers old-history compression",
		),
		historyCompressionTargetTokens: fs.Int(
			"history-compression-target-tokens",
			defaults.HistoryCompression.TargetTokenBudget,
			"estimated prompt token target after old-history compression runs",
		),
		openAIKey:   fs.String("openai-key", defaults.Providers.OpenAI.APIKey, "openai api key (or env NOX_OPENAI_API_KEY)"),
		openAIBase:  fs.String("openai-base", defaults.Providers.OpenAI.BaseURL, "openai base url (optional; expected to include any required version prefix)"),
		deepSeekKey: fs.String("deepseek-key", defaults.Providers.DeepSeek.APIKey, "deepseek api key (or env NOX_DEEPSEEK_API_KEY)"),
		deepSeekBase: fs.String(
			"deepseek-base",
			defaults.Providers.DeepSeek.BaseURL,
			"deepseek base url (optional)",
		),
		terminalWhitelistFile: fs.String(
			"terminal-whitelist-file",
			getenvDefault("NOX_TERMINAL_WHITELIST_FILE", ""),
			"path to a YAML file containing terminal exec safe prefixes",
		),
	}
}

func runtimeGlobalDefaultsFromEnv() noxconfig.Global {
	cfg := noxconfig.DefaultGlobal()
	cfg.LLM.Provider = getenvDefault("NOX_LLM_PROVIDER", cfg.LLM.Provider)
	cfg.LLM.Model = getenvDefault("NOX_LLM_MODEL", cfg.LLM.Model)
	cfg.HistoryCompression.TriggerTokenBudget = getenvDefaultInt("NOX_HISTORY_COMPRESSION_TRIGGER_TOKENS", cfg.HistoryCompression.TriggerTokenBudget)
	cfg.HistoryCompression.TargetTokenBudget = getenvDefaultInt("NOX_HISTORY_COMPRESSION_TARGET_TOKENS", cfg.HistoryCompression.TargetTokenBudget)
	cfg.Providers.OpenAI.APIKey = os.Getenv("NOX_OPENAI_API_KEY")
	cfg.Providers.OpenAI.BaseURL = getenvDefault("NOX_OPENAI_BASE_URL", "")
	cfg.Providers.DeepSeek.APIKey = os.Getenv("NOX_DEEPSEEK_API_KEY")
	cfg.Providers.DeepSeek.BaseURL = getenvDefault("NOX_DEEPSEEK_BASE_URL", "")
	return cfg.Normalize()
}

func (f runtimeConfigFlags) Global(logPath string) (noxconfig.Global, error) {
	cfg := runtimeGlobalDefaultsFromEnv()
	cfg.LogPath = strings.TrimSpace(logPath)
	cfg.LLM.Provider = strings.TrimSpace(*f.llmProvider)
	cfg.LLM.Model = strings.TrimSpace(*f.llmModel)
	cfg.HistoryCompression.TriggerTokenBudget = *f.historyCompressionTriggerTokens
	cfg.HistoryCompression.TargetTokenBudget = *f.historyCompressionTargetTokens
	cfg.Providers.OpenAI.APIKey = strings.TrimSpace(*f.openAIKey)
	cfg.Providers.OpenAI.BaseURL = strings.TrimSpace(*f.openAIBase)
	cfg.Providers.DeepSeek.APIKey = strings.TrimSpace(*f.deepSeekKey)
	cfg.Providers.DeepSeek.BaseURL = strings.TrimSpace(*f.deepSeekBase)
	whitelistFile := strings.TrimSpace(*f.terminalWhitelistFile)
	if whitelistFile != "" {
		whitelist, err := loadTerminalWhitelistFile(whitelistFile)
		if err != nil {
			return noxconfig.Global{}, err
		}
		cfg.Terminal.CommandWhitelist = noxconfig.MergeTerminalCommandWhitelists(cfg.Terminal.CommandWhitelist, whitelist)
	}
	return cfg.Normalize(), nil
}

func runtimeAgentConfigFromWorkingDir() (noxconfig.Agent, error) {
	return noxconfig.DefaultAgent().Normalize()
}

type terminalWhitelistFileConfig struct {
	Prefixes [][]string `yaml:"prefixes"`
}

func loadTerminalWhitelistFile(path string) (*noxconfig.TerminalCommandWhitelist, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load terminal whitelist file: %w", err)
	}
	var cfg terminalWhitelistFileConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse terminal whitelist file: %w", err)
	}
	whitelist := noxconfig.TerminalCommandWhitelistFromPrefixes(cfg.Prefixes...)
	if whitelist == nil {
		return nil, fmt.Errorf("terminal whitelist file %q does not define any valid prefixes", path)
	}
	return whitelist, nil
}
