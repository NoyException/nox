package runtime

import (
	"sort"

	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

func sessionRecordFromPersistenceSnapshot(snap sessionPersistenceSnapshot) persist.SessionRecord {
	record := persist.SessionRecord{
		SessionID:       uint64(snap.SessionID),
		LastUserInputAt: snap.LastUserInputAt,
		Session:         session.CloneSession(snap.Session),
		LLMConfig: persist.SessionLLMConfig{
			ProviderName: snap.ProviderName,
		},
		LastEventSeq: snap.LastEventSeq,
	}
	if snap.Session != nil {
		record.Status = string(snap.Session.Status)
	}
	if snap.HasAgentBinding {
		record.AgentID = uint64(snap.AgentID)
	}
	if snap.HasStatusSnapshot {
		record.AgentStatus = snap.AgentStatus
	}
	record.LocalContext = snap.LocalContext
	record.AgentMeta = snap.AgentMeta
	// Reply-script execution does not survive restart, so persisting that
	// execution wait only creates unrecoverable stale blocks on replay.
	record.AgentMeta.AwaitingReplyScriptResult = false
	record.AgentMeta.Blocked = record.AgentMeta.StatusBlocked || record.AgentMeta.ApprovalBlocked
	if snap.ShutdownPrepared && (record.Status == string(session.StatusRunning) || record.Status == string(session.StatusStopping) || record.Status == string(session.StatusInterrupting)) {
		record.Status = string(session.StatusAborted)
		if record.Session != nil {
			record.Session.Status = session.StatusAborted
		}
	}
	return record
}

func (r *Runtime) PersistSessionState(sid session.ID) error {
	if r == nil || r.pers == nil || sid == 0 {
		return nil
	}
	snap, ok := r.collectSessionPersistenceSnapshot(sid)
	if !ok {
		return nil
	}
	record := sessionRecordFromPersistenceSnapshot(snap)
	r.persistMu.Lock()
	defer r.persistMu.Unlock()
	return r.pers.WriteSessionRecord(record)
}

func (r *Runtime) PersistSessionStates(ids ...session.ID) error {
	if r == nil || r.pers == nil || len(ids) == 0 {
		return nil
	}
	snaps := r.collectSessionPersistenceSnapshots(ids)
	if len(snaps) == 0 {
		return nil
	}
	r.persistMu.Lock()
	defer r.persistMu.Unlock()
	for _, snap := range snaps {
		if err := r.pers.WriteSessionRecord(sessionRecordFromPersistenceSnapshot(snap)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) flushSessionPersistence() error {
	if r == nil || r.pers == nil {
		return nil
	}
	r.mu.Lock()
	ids := make([]session.ID, 0, len(r.store.Graph.Sessions))
	for sid := range r.store.Graph.Sessions {
		ids = append(ids, sid)
	}
	r.mu.Unlock()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	snaps := r.collectSessionPersistenceSnapshots(ids)
	records := make([]persist.SessionRecord, 0, len(snaps))
	for _, snap := range snaps {
		records = append(records, sessionRecordFromPersistenceSnapshot(snap))
	}
	r.persistMu.Lock()
	defer r.persistMu.Unlock()
	return r.pers.WriteSessionRecords(records)
}
