package runtime

import (
	"strings"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

type sessionPersistenceSnapshot struct {
	SessionID         session.ID
	Session           *session.Session
	AgentID           agent.AgentID
	LastUserInputAt   time.Time
	ProviderName      string
	AgentStatus       llmreply.AgentStatus
	LocalContext      agent.LocalContext
	AgentMeta         agent.PersistedMeta
	LastEventSeq      event.Seq
	ShutdownPrepared  bool
	HasAgentBinding   bool
	HasStatusSnapshot bool
}

func (r *Runtime) collectSessionPersistenceSnapshot(sid session.ID) (sessionPersistenceSnapshot, bool) {
	if r == nil || r.store == nil || r.store.Graph == nil || sid == 0 {
		return sessionPersistenceSnapshot{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return sessionPersistenceSnapshot{}, false
	}
	snap := sessionPersistenceSnapshot{
		SessionID:        sid,
		Session:          session.CloneSession(sess),
		LastUserInputAt:  r.sessionLastInputAt[sid],
		ProviderName:     r.persistedLLMConfigLocked(sid, sess).ProviderName,
		LastEventSeq:     r.state.Seq(),
		ShutdownPrepared: r.shutdownPrepared,
	}
	if aid, ok := r.store.AgentForSession(sid); ok {
		snap.AgentID = aid
		snap.HasAgentBinding = aid != 0
		if agentObj, ok := r.agentObjs[aid]; ok {
			if a, ok := agentObj.(*agent.Agent); ok {
				snap.LocalContext = a.LocalContextSnapshot()
				snap.AgentMeta = a.PersistedMetaSnapshot()
			}
		}
	}
	if st, ok := r.agentStatuses[sid]; ok {
		snap.AgentStatus = st
		snap.HasStatusSnapshot = true
	}
	return snap, true
}

func (r *Runtime) collectSessionPersistenceSnapshots(ids []session.ID) []sessionPersistenceSnapshot {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[session.ID]struct{}, len(ids))
	out := make([]sessionPersistenceSnapshot, 0, len(ids))
	for _, sid := range ids {
		if sid == 0 {
			continue
		}
		if _, ok := seen[sid]; ok {
			continue
		}
		seen[sid] = struct{}{}
		snap, ok := r.collectSessionPersistenceSnapshot(sid)
		if !ok {
			continue
		}
		out = append(out, snap)
	}
	return out
}

func (r *Runtime) persistedLLMConfigLocked(sid session.ID, sess *session.Session) sessionLLMConfig {
	cfg, ok := r.sessionProviders[sid]
	if !ok {
		cfg = sessionLLMConfig{}
	}
	cfg.ProviderName = strings.TrimSpace(cfg.ProviderName)
	if cfg.ProviderName == "" && sess != nil {
		cfg.ProviderName = strings.TrimSpace(sess.Provider)
	}
	if cfg.ProviderName == "" {
		cfg.ProviderName = strings.TrimSpace(r.llmDefaultProvName)
	}
	return cfg
}
