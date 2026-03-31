package runtime

import (
	"context"
	"fmt"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) ensureLiveAgentForSession(ctx context.Context, sid session.ID) (agent.AgentID, error) {
	if r == nil {
		return 0, fmt.Errorf("runtime is nil")
	}
	if sid == 0 {
		return 0, fmt.Errorf("session id is 0")
	}
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return 0, fmt.Errorf("session %d not found", sid)
	}
	if aid, ok := r.store.AgentForSession(sid); ok && aid != 0 {
		if r.agentIsLive(aid) {
			return aid, nil
		}
		delete(r.store.Agents, aid)
	}
	switch sess.Status {
	case session.StatusPending:
		if !r.store.Graph.DepsFinished(sess) {
			return 0, fmt.Errorf("session %d is waiting on deps", sid)
		}
		return r.SpawnAgent(ctx, sid)
	default:
		return r.spawnRecoveredAgent(ctx, sid)
	}
}

func (r *Runtime) agentIsLive(aid agent.AgentID) bool {
	if r == nil || aid == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, hasCancel := r.agents[aid]
	_, hasObj := r.agentObjs[aid]
	return hasCancel || hasObj
}

func (r *Runtime) loadPersistedSessionRecord(sid session.ID) (persist.SessionRecord, bool) {
	if r == nil || r.pers == nil || sid == 0 {
		return persist.SessionRecord{}, false
	}
	record, err := r.pers.ReadSessionRecord(sid)
	if err != nil {
		return persist.SessionRecord{}, false
	}
	return record, true
}

func (r *Runtime) spawnRecoveredAgent(ctx context.Context, sid session.ID) (agent.AgentID, error) {
	sess, ok := r.store.Graph.Get(sid)
	if !ok || sess == nil {
		return 0, fmt.Errorf("session %d not found", sid)
	}
	record, hasRecord := r.loadPersistedSessionRecord(sid)

	r.mu.Lock()
	aid := agent.AgentID(record.AgentID)
	if aid == 0 {
		aid = r.nextAID
	}
	if aid >= r.nextAID {
		r.nextAID = aid + 1
	}
	if sess.Status == session.StatusRunning {
		r.runningAgents++
	}
	r.mu.Unlock()

	a := agent.NewAgent(
		aid,
		sid,
		r,
		agent.AgentOptions{
			Compression: agent.CompressionConfig{
				HistoryTriggerTokenBudget: r.historyCompressionTriggerTokenBudget,
				HistoryTargetTokenBudget:  r.historyCompressionTargetTokenBudget,
			},
		},
	)
	if hasRecord {
		a.RestorePersistedMeta(record.AgentMeta)
		snapshot := record.LocalContext
		if record.AgentStatus.State != "" {
			snapshot.SelfStatus = record.AgentStatus
		}
		a.RestoreLocalContext(snapshot)
	}
	r.bus.Register(aid, a.Mailbox())
	r.store.Agents[aid] = sid

	r.mu.Lock()
	if r.agentObjs == nil {
		r.agentObjs = map[agent.AgentID]agent.MicroAgent{}
	}
	r.agentObjs[aid] = a
	r.store.Agents[aid] = sid
	r.mu.Unlock()

	ctxA, cancel := r.newAgentContext()
	r.mu.Lock()
	r.agents[aid] = cancel
	r.mu.Unlock()

	if _, err := r.emit(ctx, event.TypeAgentSpawned, "runtime", &sid, &aid, event.AgentSpawnedPayload{SessionID: uint64(sid)}); err != nil {
		return 0, err
	}
	initial := a.ControlState()
	if err := r.UpdateAgentStatus(sid, initial.Status, initial.Blocked, initial.SafePoint); err != nil {
		return 0, err
	}

	go a.Run(ctxA)

	return aid, nil
}

func (r *Runtime) SpawnAgent(ctx context.Context, sid session.ID) (agent.AgentID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	if aid, ok := r.store.AgentForSession(sid); ok && aid != 0 {
		return aid, nil
	}

	if t, ok := r.store.Graph.Get(sid); ok {
		if t.Status != session.StatusPending {
			return 0, fmt.Errorf("session %d is not spawnable (status=%s)", sid, t.Status)
		}
		if !r.store.Graph.DepsFinished(t) {
			return 0, fmt.Errorf("session %d is waiting on deps", sid)
		}
	}

	r.mu.Lock()
	if !r.scheduler.CanSpawn(r.runningAgents) {
		r.mu.Unlock()
		return 0, fmt.Errorf("agent concurrency limit reached")
	}
	aid := r.nextAID
	r.nextAID++
	r.runningAgents++
	r.mu.Unlock()

	from := ""
	if t, ok := r.store.Graph.Get(sid); ok {
		from = string(t.Status)
	}
	to := string(session.StatusRunning)
	if _, err := r.emit(ctx, event.TypeSessionStatusChanged, "runtime", &sid, &aid, event.SessionStatusChangedPayload{From: from, To: to}); err != nil {
		r.mu.Lock()
		if r.runningAgents > 0 {
			r.runningAgents--
		}
		r.mu.Unlock()
		return 0, err
	}

	a := agent.NewAgent(
		aid,
		sid,
		r,
		agent.AgentOptions{
			Compression: agent.CompressionConfig{
				HistoryTriggerTokenBudget: r.historyCompressionTriggerTokenBudget,
				HistoryTargetTokenBudget:  r.historyCompressionTargetTokenBudget,
			},
		},
	)
	r.bus.Register(aid, a.Mailbox())

	r.mu.Lock()
	if r.agentObjs == nil {
		r.agentObjs = map[agent.AgentID]agent.MicroAgent{}
	}
	r.agentObjs[aid] = a
	r.mu.Unlock()

	ctxA, cancel := r.newAgentContext()
	r.mu.Lock()
	r.agents[aid] = cancel
	r.mu.Unlock()

	if _, err := r.emit(ctx, event.TypeAgentSpawned, "runtime", &sid, &aid, event.AgentSpawnedPayload{SessionID: uint64(sid)}); err != nil {
		return 0, err
	}
	initial := a.ControlState()
	if err := r.UpdateAgentStatus(sid, initial.Status, initial.Blocked, initial.SafePoint); err != nil {
		return 0, err
	}

	go a.Run(ctxA)

	return aid, nil
}

func (r *Runtime) newAgentContext() (context.Context, context.CancelFunc) {
	if r != nil && r.rootCtx != nil {
		return context.WithCancel(r.rootCtx)
	}
	return context.WithCancel(context.Background())
}
