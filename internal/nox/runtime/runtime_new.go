package runtime

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/media"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
	"github.com/nox/internal/nox/state"
	"github.com/nox/internal/nox/store"
)

type Config = noxconfig.Runtime

// Deps carries non-config runtime collaborators so configuration stays
// independent from protocol/tool/runtime packages.
type Deps struct {
	ActionEngine  protocol.Engine
	ToolRegistry  *tool.Registry
	ToolCleanup   func()
	MediaStore    *media.Store
	LLMRegistry   *llm.Registry
	SyncProviders func() (*llm.Registry, error)
}

func New(logPath string) (*Runtime, error) {
	cfg, err := noxconfig.DefaultRuntimeWithLogPath(logPath).Normalize()
	if err != nil {
		return nil, err
	}
	return NewWithConfig(cfg, Deps{})
}

func NewWithConfig(cfg Config, deps Deps) (*Runtime, error) {
	global := cfg.Global
	agentCfg := cfg.Agent

	if strings.TrimSpace(agentCfg.WorkspaceRoot) == "" {
		return nil, fmt.Errorf("runtime: workspace root is empty; normalize config before NewWithConfig")
	}

	logPath := global.LogPath
	if logPath == "" {
		logPath = os.DevNull
	}

	w, err := event.NewWriterAppend(logPath)
	if err != nil {
		return nil, err
	}

	reg := deps.ToolRegistry
	toolCleanup := deps.ToolCleanup
	if reg == nil {
		return nil, fmt.Errorf("runtime: tool registry is nil; assemble tools outside runtime and pass runtime.Deps.ToolRegistry")
	}
	llmReg := deps.LLMRegistry
	if llmReg == nil {
		return nil, fmt.Errorf("runtime: llm registry is nil; assemble llms outside runtime and pass runtime.Deps.LLMRegistry")
	}

	defProvName := strings.TrimSpace(global.LLM.Provider)
	defProvType := llm.ProviderType(defProvName)
	if client, ok := llmReg.Get(defProvName); ok && client != nil {
		defProvType = client.ProviderType()
	}
	defModel := global.LLM.Model
	defStream := global.LLM.Stream
	compressionTriggerBudget := global.HistoryCompression.TriggerTokenBudget
	compressionTargetBudget := global.HistoryCompression.TargetTokenBudget

	memStore := store.NewMemStore()
	pers := persist.NewSessionStoreFromLogPath(logPath)
	rootCtx, rootCancel := context.WithCancel(context.Background())
	rt := &Runtime{
		rootCtx:                              rootCtx,
		rootCancel:                           rootCancel,
		store:                                memStore,
		bus:                                  NewEventBus(),
		scheduler:                            NewScheduler(8),
		state:                                state.New(w, memStore, pers),
		tools:                                reg,
		toolCleanup:                          toolCleanup,
		media:                                deps.MediaStore,
		agentConfig:                          agentCfg,
		agents:                               map[agent.AgentID]context.CancelFunc{},
		agentObjs:                            map[agent.AgentID]agent.MicroAgent{},
		agentStatuses:                        map[session.ID]llmreply.AgentStatus{},
		agentSafePoints:                      map[session.ID]bool{},
		pendingSays:                          map[session.ID][]event.SayRequestedPayload{},
		stopReasons:                          map[session.ID]string{},
		interruptReasons:                     map[session.ID]string{},
		nextSID:                              1,
		nextAID:                              1,
		llms:                                 llmReg,
		llmDefaultProvName:                   defProvName,
		llmDefaultProvType:                   defProvType,
		llmDefaultModel:                      defModel,
		llmStream:                            defStream,
		sessionProviders:                     map[session.ID]sessionLLMConfig{},
		sessionLastInputAt:                   map[session.ID]time.Time{},
		materializedPromptCache:              map[session.ID]map[string]materializedPromptCacheEntry{},
		promptUsageLedger:                    map[session.ID]map[string][]promptUsageSample{},
		historyCompressionTriggerTokenBudget: compressionTriggerBudget,
		historyCompressionTargetTokenBudget:  compressionTargetBudget,
		replayNoLLM:                          false,
		llmReplay:                            map[string]event.LLMRespondedPayload{},
		llmReqs:                              map[session.ID]map[string]context.CancelFunc{},
		controlEventSubs:                     []chan event.Event{},
		sessionEventSubs:                     map[session.ID][]chan event.Event{},
		visibleApprovalBySession:             map[session.ID]uint64{},
		pers:                                 pers,
		lazy:                                 newSessionLazyLoader(pers),
	}
	rt.syncProviders = deps.SyncProviders
	rt.actions = deps.ActionEngine
	reg.ScheduleAvailabilityRefresh(rootCtx)
	return rt, nil
}
