package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/agent"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
	"github.com/nox/internal/nox/store"
)

type recoveredRuntimeState struct {
	Store              *store.MemStore
	LastSeq            event.Seq
	LLMReplay          map[string]event.LLMRespondedPayload
	AgentStatuses      map[session.ID]llmreply.AgentStatus
	AgentSafePoints    map[session.ID]bool
	SessionProviders   map[session.ID]sessionLLMConfig
	SessionLastInputAt map[session.ID]time.Time
	PromptUsageLedger  map[session.ID]map[string][]promptUsageSample
	ReplayMode         bool
}

func (r *Runtime) Replay(ctx context.Context, eventsPath string) (*store.MemStore, error) {
	_ = ctx
	rec, err := buildReplayState(eventsPath)
	if err != nil {
		return nil, err
	}
	r.installRecoveredState(rec)
	return rec.Store, nil
}

func (r *Runtime) Restore(ctx context.Context, logPath string) (*store.MemStore, error) {
	_ = ctx
	rec, err := restoreSessionSnapshot(logPath)
	if err != nil {
		return nil, err
	}
	r.installRecoveredState(rec)
	return rec.Store, nil
}

func buildReplayState(eventsPath string) (recoveredRuntimeState, error) {
	evts, err := replayEvents(eventsPath)
	if err != nil {
		return recoveredRuntimeState{}, err
	}

	rec := recoveredRuntimeState{
		Store:              store.NewMemStore(),
		LLMReplay:          map[string]event.LLMRespondedPayload{},
		AgentStatuses:      map[session.ID]llmreply.AgentStatus{},
		AgentSafePoints:    map[session.ID]bool{},
		SessionLastInputAt: map[session.ID]time.Time{},
		PromptUsageLedger:  map[session.ID]map[string][]promptUsageSample{},
		ReplayMode:         true,
	}
	pendingPromptRequests := map[string]observedPromptRequest{}
	for _, e := range evts {
		if err := rec.Store.Apply(e); err != nil {
			return recoveredRuntimeState{}, err
		}
		if e.Seq > rec.LastSeq {
			rec.LastSeq = e.Seq
		}
		if e.Type == event.TypeLLMRequested {
			var p event.LLMRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err == nil {
				sid := runtimeEventSessionID(e)
				if sid != 0 && strings.TrimSpace(p.RequestID) != "" {
					pendingPromptRequests[strings.TrimSpace(p.RequestID)] = observedPromptRequest{
						SessionID:          sid,
						MaterializationKey: strings.TrimSpace(p.MaterializationKey),
						Messages:           decodeRecordedLLMMessages(p.Messages),
					}
				}
			}
		}
		if e.Type == event.TypeLLMResponded {
			var p event.LLMRespondedPayload
			if err := json.Unmarshal(e.Payload, &p); err == nil && p.RequestID != "" {
				rec.LLMReplay[p.RequestID] = p
				recordObservedPromptUsage(rec.PromptUsageLedger, pendingPromptRequests[strings.TrimSpace(p.RequestID)], p.PromptTokens)
				delete(pendingPromptRequests, strings.TrimSpace(p.RequestID))
			}
		}
		if e.Type == event.TypeLLMFailed {
			var p event.LLMFailedPayload
			if err := json.Unmarshal(e.Payload, &p); err == nil && strings.TrimSpace(p.RequestID) != "" {
				delete(pendingPromptRequests, strings.TrimSpace(p.RequestID))
			}
		}
		if e.SessionID != nil {
			sid := session.ID(*e.SessionID)
			switch e.Type {
			case event.TypeStatusUpdated:
				var p event.StatusUpdatedPayload
				if err := json.Unmarshal(e.Payload, &p); err == nil && p.Status.State != "" {
					rec.AgentStatuses[sid] = p.Status
					rec.AgentSafePoints[sid] = p.SafePoint
				}
			}
		}
		if runtimeShouldTouchSessionOrder(e) {
			if sid := runtimeEventSessionID(e); sid != 0 {
				if current := rec.SessionLastInputAt[sid]; current.Before(e.TS) {
					rec.SessionLastInputAt[sid] = e.TS
				}
			}
		}
		if e.Type == event.TypeSessionDeleted {
			var pl event.SessionDeletedPayload
			if err := json.Unmarshal(e.Payload, &pl); err == nil {
				for _, sid := range runtimeSessionDeleteIDsFromPayload(e.SessionID, pl) {
					delete(rec.SessionLastInputAt, sid)
					delete(rec.PromptUsageLedger, sid)
				}
			}
		}
	}
	return rec, nil
}

func (r *Runtime) installRecoveredState(rec recoveredRuntimeState) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.store = rec.Store
	r.state.SetStore(rec.Store)
	r.state.SetSeq(rec.LastSeq)
	r.initIDsFromStoreLocked()
	r.replayNoLLM = rec.ReplayMode
	r.llmReplay = rec.LLMReplay
	r.agentStatuses = rec.AgentStatuses
	r.agentSafePoints = make(map[session.ID]bool, len(rec.AgentSafePoints))
	for sid, safePoint := range rec.AgentSafePoints {
		r.agentSafePoints[sid] = safePoint
	}
	r.sessionProviders = r.restoreSessionProvidersLocked(rec.Store, rec.SessionProviders)
	r.sessionLastInputAt = make(map[session.ID]time.Time, len(rec.SessionLastInputAt))
	for sid, ts := range rec.SessionLastInputAt {
		r.sessionLastInputAt[sid] = ts
	}
	r.promptUsageLedger = clonePromptUsageLedger(rec.PromptUsageLedger)
}

func restoreSessionSnapshot(logPath string) (recoveredRuntimeState, error) {
	pers := persist.NewSessionStoreFromLogPath(logPath)
	if pers == nil {
		return recoveredRuntimeState{}, os.ErrNotExist
	}
	records, err := pers.ReadAllRecords()
	if err != nil {
		return recoveredRuntimeState{}, err
	}
	if len(records) == 0 {
		return recoveredRuntimeState{}, os.ErrNotExist
	}

	rec := recoveredRuntimeState{
		Store:              store.NewMemStore(),
		LLMReplay:          nil,
		AgentStatuses:      map[session.ID]llmreply.AgentStatus{},
		AgentSafePoints:    map[session.ID]bool{},
		SessionProviders:   map[session.ID]sessionLLMConfig{},
		SessionLastInputAt: map[session.ID]time.Time{},
		PromptUsageLedger:  map[session.ID]map[string][]promptUsageSample{},
		ReplayMode:         false,
	}
	sessionsByID := make(map[session.ID]*session.Session, len(records))
	parentToChildren := make(map[session.ID][]session.ID, len(records))
	for _, record := range records {
		sid := session.ID(record.SessionID)
		if sid == 0 || record.Session == nil {
			continue
		}
		sess := session.CloneSession(record.Session)
		if sess.ID == 0 {
			sess.ID = sid
		}
		if record.Status != "" {
			sess.Status = session.Status(record.Status)
		}
		if sess.Status == "" {
			sess.Status = session.StatusPending
		}
		if providerName := strings.TrimSpace(record.LLMConfig.ProviderName); providerName != "" {
			sess.Provider = providerName
		}
		sessionsByID[sid] = sess
		if sess.Parent != nil && *sess.Parent != 0 {
			parentToChildren[*sess.Parent] = append(parentToChildren[*sess.Parent], sid)
		}
		if record.AgentID != 0 {
			rec.Store.Agents[agent.AgentID(record.AgentID)] = sid
		}
		if record.AgentStatus.State != "" {
			rec.AgentStatuses[sid] = record.AgentStatus
		}
		if record.AgentMeta.StatusBlocked && !record.AgentMeta.ApprovalBlocked && !record.AgentMeta.AwaitingReplyScriptResult {
			rec.AgentSafePoints[sid] = true
		}
		if strings.TrimSpace(record.LLMConfig.ProviderName) != "" {
			rec.SessionProviders[sid] = sessionLLMConfig{
				ProviderName: strings.TrimSpace(record.LLMConfig.ProviderName),
			}
		}
		if record.LastEventSeq > rec.LastSeq {
			rec.LastSeq = record.LastEventSeq
		}
		rec.SessionLastInputAt[sid] = record.LastUserInputAt
	}

	for parentID, childIDs := range parentToChildren {
		parent, ok := sessionsByID[parentID]
		if !ok || parent == nil {
			return recoveredRuntimeState{}, fmt.Errorf("missing parent session %d during snapshot replay", parentID)
		}
		sort.Slice(childIDs, func(i, j int) bool { return childIDs[i] < childIDs[j] })
		parent.Children = append([]session.ID(nil), childIDs...)
	}

	rootIDs := make([]session.ID, 0, len(sessionsByID))
	for sid, sess := range sessionsByID {
		if sess == nil || sess.Parent == nil || *sess.Parent == 0 {
			rootIDs = append(rootIDs, sid)
		}
	}

	seen := make(map[session.ID]struct{}, len(sessionsByID))
	var addSubtree func(session.ID) error
	addSubtree = func(sid session.ID) error {
		if sid == 0 {
			return nil
		}
		if _, ok := seen[sid]; ok {
			return nil
		}
		sess, ok := sessionsByID[sid]
		if !ok || sess == nil {
			return fmt.Errorf("missing session %d during snapshot replay", sid)
		}
		if err := rec.Store.Graph.Add(sess); err != nil {
			return err
		}
		seen[sid] = struct{}{}
		for _, childID := range sess.Children {
			if childID == 0 {
				continue
			}
			if err := addSubtree(childID); err != nil {
				return err
			}
		}
		return nil
	}

	sort.Slice(rootIDs, func(i, j int) bool { return rootIDs[i] < rootIDs[j] })
	for _, sid := range rootIDs {
		if err := addSubtree(sid); err != nil {
			return recoveredRuntimeState{}, err
		}
	}
	for sid := range sessionsByID {
		if _, ok := seen[sid]; ok {
			continue
		}
		if err := addSubtree(sid); err != nil {
			return recoveredRuntimeState{}, err
		}
	}
	if len(rec.Store.Graph.Sessions) == 0 {
		return recoveredRuntimeState{}, os.ErrNotExist
	}
	if pers != nil {
		events, err := pers.ReadAllEvents()
		if err == nil {
			rec.PromptUsageLedger = buildPromptUsageLedgerFromEvents(events)
			for sid := range rec.PromptUsageLedger {
				if _, ok := rec.Store.Graph.Get(sid); !ok {
					delete(rec.PromptUsageLedger, sid)
				}
			}
		}
	}
	return rec, nil
}

func (r *Runtime) restoreSessionProvidersLocked(s *store.MemStore, restored map[session.ID]sessionLLMConfig) map[session.ID]sessionLLMConfig {
	out := make(map[session.ID]sessionLLMConfig, len(restored))
	for sid, cfg := range restored {
		out[sid] = r.normalizeRestoredSessionProviderLocked(cfg)
	}
	if s == nil || s.Graph == nil {
		return out
	}
	for sid, sess := range s.Graph.Sessions {
		if sess == nil {
			continue
		}
		if _, ok := out[sid]; ok {
			continue
		}
		cfg := sessionLLMConfig{
			ProviderName: strings.TrimSpace(sess.Provider),
		}
		if cfg.ProviderName == "" {
			continue
		}
		out[sid] = r.normalizeRestoredSessionProviderLocked(cfg)
	}
	return out
}

func (r *Runtime) normalizeRestoredSessionProviderLocked(cfg sessionLLMConfig) sessionLLMConfig {
	cfg.ProviderName = strings.TrimSpace(cfg.ProviderName)
	if cfg.ProviderType == "" {
		switch {
		case cfg.ProviderName != "":
			if client, ok := r.llms.Get(cfg.ProviderName); ok && client != nil {
				cfg.ProviderType = client.ProviderType()
			} else {
				cfg.ProviderType = llm.ProviderType(cfg.ProviderName)
			}
		default:
			cfg.ProviderType = r.llmDefaultProvType
		}
	}
	if cfg.Model == "" {
		cfg.Model = strings.TrimSpace(r.providerRegistryModelLocked(cfg.ProviderName))
	}
	return cfg
}

func (r *Runtime) providerRegistryModelLocked(providerName string) string {
	providerName = strings.TrimSpace(providerName)
	if providerName == "" {
		return strings.TrimSpace(r.llmDefaultModel)
	}
	if strings.EqualFold(providerName, strings.TrimSpace(r.llmDefaultProvName)) {
		return strings.TrimSpace(r.llmDefaultModel)
	}
	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		return ""
	}
	for _, provider := range providers {
		item := provider.Normalize()
		if !strings.EqualFold(item.Name, providerName) {
			continue
		}
		return strings.TrimSpace(item.Model)
	}
	return ""
}

func replayEvents(eventsPath string) ([]event.Event, error) {
	pers := persist.NewSessionStoreFromLogPath(eventsPath)
	if pers != nil && pers.SplitMainLogBySession() {
		return replaySplitEvents(eventsPath, pers)
	}
	if _, err := os.Stat(eventsPath); err == nil {
		return event.ReadFile(eventsPath)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	loader := newSessionLazyLoader(pers)
	if loader != nil {
		evts, err := loader.AllEvents()
		if err != nil {
			return nil, err
		}
		if len(evts) > 0 {
			return evts, nil
		}
	}
	return event.ReadFile(eventsPath)
}

func replaySplitEvents(eventsPath string, pers *persist.SessionStore) ([]event.Event, error) {
	out := make([]event.Event, 0)
	if _, err := os.Stat(eventsPath); err == nil {
		evts, err := event.ReadFile(eventsPath)
		if err != nil {
			return nil, err
		}
		out = append(out, evts...)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if pers != nil {
		loader := newSessionLazyLoader(pers)
		if loader != nil {
			evts, err := loader.AllEvents()
			if err != nil {
				return nil, err
			}
			out = append(out, evts...)
		}
	}
	if len(out) == 0 {
		return nil, os.ErrNotExist
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq == out[j].Seq {
			return out[i].ID < out[j].ID
		}
		return out[i].Seq < out[j].Seq
	})
	return out, nil
}
