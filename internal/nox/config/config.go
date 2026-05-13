package config

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultLLMProvider                          = "mock"
	DefaultLLMModel                             = "gpt-4o-mini"
	DefaultHistoryCompressionTriggerTokenBudget = 192000
	DefaultHistoryCompressionTargetTokenBudget  = 20000
)

type Global struct {
	LogPath string

	LLM                LLM
	HistoryCompression HistoryCompression
	Providers          Providers
	Terminal           Terminal
}

type LLM struct {
	Provider string
	Model    string
	Stream   bool
}

type HistoryCompression struct {
	TriggerTokenBudget int
	TargetTokenBudget  int
}

type Providers struct {
	OpenAI   ProviderEndpoint
	DeepSeek ProviderEndpoint
}

type ProviderEndpoint struct {
	APIKey  string
	BaseURL string
}

type Terminal struct {
	CommandWhitelist *TerminalCommandWhitelist
}

// TerminalCommandWhitelist is a prefix tree for structured term.exec command tokens.
// A leaf node means the matched prefix is considered safe and skips direct user approval.
type TerminalCommandWhitelist struct {
	Leaf     bool                                 `json:"leaf,omitempty"`
	Children map[string]*TerminalCommandWhitelist `json:"children,omitempty"`
}

func (w *TerminalCommandWhitelist) Match(tokens []string) ([]string, bool) {
	if w == nil || len(tokens) == 0 {
		return nil, false
	}
	node := w
	matched := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			return nil, false
		}
		next, ok := node.Children[token]
		if !ok || next == nil {
			return nil, false
		}
		matched = append(matched, token)
		node = next
		if node.Leaf {
			return append([]string(nil), matched...), true
		}
	}
	return nil, false
}

type Agent struct {
	WorkspaceRoot string
}

type Runtime struct {
	Global Global
	Agent  Agent
}

func DefaultGlobal() Global {
	return Global{
		LLM: LLM{
			Provider: DefaultLLMProvider,
			Model:    DefaultLLMModel,
			Stream:   true,
		},
		HistoryCompression: HistoryCompression{
			TriggerTokenBudget: DefaultHistoryCompressionTriggerTokenBudget,
			TargetTokenBudget:  DefaultHistoryCompressionTargetTokenBudget,
		},
		Terminal: Terminal{
			CommandWhitelist: DefaultTerminalCommandWhitelist(),
		},
	}
}

func DefaultAgent() Agent {
	return Agent{}
}

func DefaultRuntime() Runtime {
	return Runtime{
		Global: DefaultGlobal(),
		Agent:  DefaultAgent(),
	}
}

func DefaultRuntimeWithLogPath(logPath string) Runtime {
	cfg := DefaultRuntime()
	cfg.Global.LogPath = strings.TrimSpace(logPath)
	return cfg
}

func (cfg Global) Normalize() Global {
	out := cfg
	out.LogPath = strings.TrimSpace(out.LogPath)
	out.LLM.Provider = strings.TrimSpace(out.LLM.Provider)
	out.LLM.Model = strings.TrimSpace(out.LLM.Model)
	out.Providers.OpenAI.APIKey = strings.TrimSpace(out.Providers.OpenAI.APIKey)
	out.Providers.OpenAI.BaseURL = strings.TrimSpace(out.Providers.OpenAI.BaseURL)
	out.Providers.DeepSeek.APIKey = strings.TrimSpace(out.Providers.DeepSeek.APIKey)
	out.Providers.DeepSeek.BaseURL = strings.TrimSpace(out.Providers.DeepSeek.BaseURL)
	if out.LLM.Provider == "" {
		out.LLM.Provider = DefaultLLMProvider
	}
	if out.LLM.Model == "" {
		out.LLM.Model = DefaultLLMModel
	}
	if out.HistoryCompression.TriggerTokenBudget <= 0 {
		out.HistoryCompression.TriggerTokenBudget = DefaultHistoryCompressionTriggerTokenBudget
	}
	if out.HistoryCompression.TargetTokenBudget <= 0 {
		out.HistoryCompression.TargetTokenBudget = DefaultHistoryCompressionTargetTokenBudget
	}
	if out.HistoryCompression.TargetTokenBudget > out.HistoryCompression.TriggerTokenBudget {
		out.HistoryCompression.TargetTokenBudget = out.HistoryCompression.TriggerTokenBudget
	}
	return out
}

func (cfg Agent) Normalize() (Agent, error) {
	out := cfg
	root := strings.TrimSpace(out.WorkspaceRoot)
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return Agent{}, err
		}
		root = wd
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return Agent{}, err
	}
	out.WorkspaceRoot = filepath.Clean(abs)
	return out, nil
}

func (cfg Runtime) Normalize() (Runtime, error) {
	out := cfg
	out.Global = out.Global.Normalize()
	agentCfg, err := out.Agent.Normalize()
	if err != nil {
		return Runtime{}, err
	}
	out.Agent = agentCfg
	return out, nil
}

func DefaultTerminalCommandWhitelist() *TerminalCommandWhitelist {
	return TerminalCommandWhitelistFromPrefixes(
		[]string{"go", "version"},
		[]string{"go", "env"},
		[]string{"go", "test"},
		[]string{"go", "fmt"},
		[]string{"go", "doc"},
		[]string{"gofmt"},
		[]string{"git", "status"},
		[]string{"git", "blame"},
		[]string{"git", "cat-file"},
		[]string{"git", "describe"},
		[]string{"git", "diff"},
		[]string{"git", "grep"},
		[]string{"git", "ls-files"},
		[]string{"git", "ls-tree"},
		[]string{"git", "log"},
		[]string{"git", "merge-base"},
		[]string{"git", "rev-list"},
		[]string{"git", "show"},
		[]string{"git", "rev-parse", "--show-toplevel"},
		[]string{"git", "branch", "--show-current"},
		[]string{"python", "--version"},
		[]string{"python3", "--version"},
		[]string{"node", "--version"},
		[]string{"npm", "--version"},
		[]string{"cargo", "--version"},
		[]string{"rustc", "--version"},
	)
}

func TerminalCommandWhitelistFromPrefixes(prefixes ...[]string) *TerminalCommandWhitelist {
	root := &TerminalCommandWhitelist{}
	for _, prefix := range prefixes {
		if len(prefix) == 0 {
			continue
		}
		node := root
		for _, token := range prefix {
			token = strings.TrimSpace(token)
			if token == "" {
				node = nil
				break
			}
			if node.Children == nil {
				node.Children = map[string]*TerminalCommandWhitelist{}
			}
			child := node.Children[token]
			if child == nil {
				child = &TerminalCommandWhitelist{}
				node.Children[token] = child
			}
			node = child
		}
		if node != nil {
			node.Leaf = true
		}
	}
	if len(root.Children) == 0 && !root.Leaf {
		return nil
	}
	return root
}

func MergeTerminalCommandWhitelists(base, overlay *TerminalCommandWhitelist) *TerminalCommandWhitelist {
	switch {
	case base == nil && overlay == nil:
		return nil
	case base == nil:
		return cloneTerminalCommandWhitelist(overlay)
	case overlay == nil:
		return cloneTerminalCommandWhitelist(base)
	}
	out := &TerminalCommandWhitelist{
		Leaf:     base.Leaf || overlay.Leaf,
		Children: map[string]*TerminalCommandWhitelist{},
	}
	for token, child := range base.Children {
		out.Children[token] = cloneTerminalCommandWhitelist(child)
	}
	for token, child := range overlay.Children {
		out.Children[token] = MergeTerminalCommandWhitelists(out.Children[token], child)
	}
	if len(out.Children) == 0 && !out.Leaf {
		return nil
	}
	return out
}

func cloneTerminalCommandWhitelist(in *TerminalCommandWhitelist) *TerminalCommandWhitelist {
	if in == nil {
		return nil
	}
	out := &TerminalCommandWhitelist{
		Leaf: in.Leaf,
	}
	if len(in.Children) > 0 {
		out.Children = make(map[string]*TerminalCommandWhitelist, len(in.Children))
		for token, child := range in.Children {
			out.Children[token] = cloneTerminalCommandWhitelist(child)
		}
	}
	return out
}
