package runtime

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) CreateWorkerSession(ctx context.Context, summary string, deps []session.ID) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	return r.CreateSessionAs(ctx, summary, deps, nil, nil, session.RoleWorker)
}

func (r *Runtime) CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	sid, err := r.CreateSessionAs(ctx, summary, nil, nil, nil, role)
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	t, ok := r.store.Graph.Get(sid)
	if !ok || t == nil {
		r.mu.Unlock()
		return sid, nil
	}
	providerName = strings.TrimSpace(providerName)
	model = strings.TrimSpace(model)
	if providerName == "" {
		providerName = r.llmDefaultProvName
	}
	if model == "" {
		model = r.llmDefaultModel
	}
	t.Provider = providerName
	t.Model = model
	providerType := r.llmDefaultProvType
	if providerName != "" {
		if client, ok := r.llms.Get(providerName); ok && client != nil {
			providerType = client.ProviderType()
		} else {
			providerType = llm.ProviderType(providerName)
		}
	}
	r.sessionProviders[sid] = sessionLLMConfig{
		ProviderName: providerName,
		ProviderType: providerType,
		Model:        model,
	}
	r.mu.Unlock()
	if err := r.markSessionUserInputAccepted(ctx, sid, "create"); err != nil {
		return 0, err
	}
	if err := r.PersistSessionState(sid); err != nil {
		return 0, err
	}
	return sid, nil
}

func (r *Runtime) CreateSessionDetailed(ctx context.Context, summary string, deps []session.ID, parent *session.ID, splittable *bool) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	return r.CreateSessionAs(ctx, summary, deps, parent, splittable, session.RoleWorker)
}

func (r *Runtime) CreateSessionAs(ctx context.Context, summary string, deps []session.ID, parent *session.ID, splittable *bool, role session.Role) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	r.mu.Lock()
	id := r.nextSID
	r.nextSID++
	r.mu.Unlock()
	return r.CreateSessionWithIDDetailedAs(ctx, id, summary, deps, parent, splittable, role)
}

// It updates nextSID to avoid future collisions.
func (r *Runtime) CreateSessionWithID(ctx context.Context, id session.ID, summary string, deps []session.ID) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	return r.CreateSessionWithIDDetailedAs(ctx, id, summary, deps, nil, nil, session.RoleWorker)
}

func (r *Runtime) CreateSessionWithIDDetailedAs(ctx context.Context, id session.ID, summary string, deps []session.ID, parent *session.ID, splittable *bool, role session.Role) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	if id == 0 {
		return 0, fmt.Errorf("session id is 0")
	}
	if parent != nil {
		if _, ok := r.store.Graph.Get(*parent); !ok {
			return 0, fmt.Errorf("unknown parent session %d", *parent)
		}
	}

	r.mu.Lock()
	if id >= r.nextSID {
		r.nextSID = id + 1
	}
	r.mu.Unlock()

	defaultScope := session.Scope{Paths: []string{"."}, Perms: session.ScopeRW, Network: session.NetworkDeny}
	if root := r.WorkspaceRoot(); root != "" {
		defaultScope.Paths = []string{root}
	}
	resolvedSplittable := parent == nil
	if splittable != nil {
		resolvedSplittable = *splittable
	}
	t := session.Session{
		ID:         id,
		Role:       role.Normalize(),
		Priority:   session.P2,
		Status:     session.StatusPending,
		Summary:    summary,
		Deps:       deps,
		Parent:     parent,
		Scope:      defaultScope,
		Splittable: resolvedSplittable,
	}
	_, err = r.emit(ctx, event.TypeSessionCreated, "runtime", &id, nil, struct {
		Session session.Session `json:"session"`
	}{Session: t})
	if err != nil {
		return 0, err
	}
	if parent != nil {
		if err := r.PersistSessionStates(id, *parent); err != nil {
			return 0, err
		}
	} else {
		if err := r.PersistSessionState(id); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (r *Runtime) PatchSession(ctx context.Context, sid session.ID, patch session.Patch) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	return r.patchSession(ctx, sid, patch, true)
}

func (r *Runtime) PatchSessionWithoutUserInput(ctx context.Context, sid session.ID, patch session.Patch) error {
	return r.patchSession(ctx, sid, patch, false)
}

func (r *Runtime) patchSession(ctx context.Context, sid session.ID, patch session.Patch, recordUserInput bool) error {
	_, _ = r.emit(ctx, event.TypePatchRequested, "runtime", &sid, nil, event.PatchRequestedPayload{Patch: patch})

	snap := r.Snapshot().Graph
	if err := snap.PatchSession(sid, patch); err != nil {
		_, _ = r.emit(ctx, event.TypePatchRejected, "runtime", &sid, nil, event.PatchRejectedPayload{Patch: patch, Reason: err.Error()})
		return err
	}

	_, err := r.emit(ctx, event.TypePatchApplied, "runtime", &sid, nil, event.PatchAppliedPayload{Patch: patch})
	if err != nil {
		return err
	}
	if recordUserInput {
		if err := r.markSessionUserInputAccepted(ctx, sid, "patch"); err != nil {
			return err
		}
	}
	return r.PersistSessionState(sid)
}

func (r *Runtime) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	t, ok := r.store.Graph.Get(sid)
	if !ok {
		return fmt.Errorf("unknown session %d", sid)
	}
	parentID := session.ID(0)
	if t.Parent != nil {
		parentID = *t.Parent
	}
	recursive := len(allowChildren) > 0 && allowChildren[0]
	if !recursive && len(t.Children) > 0 {
		return fmt.Errorf("session %d still has child sessions; use /delete recursive to delete the subtree", sid)
	}

	deleteIDs := []session.ID{sid}
	if recursive {
		deleteIDs = collectSessionSubtreeIDs(r.store.Graph, sid)
	}
	for _, deleteID := range deleteIDs {
		target, exists := r.store.Graph.Get(deleteID)
		if !exists || target == nil {
			return fmt.Errorf("unknown session %d", deleteID)
		}
		if target.Status == session.StatusRunning && r.sessionDeleteIsWorking(deleteID) {
			return fmt.Errorf("session %d is still working", deleteID)
		}
	}

	snap := r.Snapshot().Graph
	if err := snap.DeleteSessions(deleteIDs); err != nil {
		return err
	}

	for _, deleteID := range deleteIDs {
		if aid, ok := r.store.AgentForSession(deleteID); ok {
			r.bus.Unregister(aid)
			r.mu.Lock()
			cancel := r.agents[aid]
			if cancel != nil {
				cancel()
			}
			delete(r.agents, aid)
			delete(r.agentObjs, aid)
			r.mu.Unlock()
		}
		r.clearAgentStatus(deleteID)
		r.mu.Lock()
		delete(r.sessionProviders, deleteID)
		delete(r.materializedPromptCache, deleteID)
		delete(r.promptUsageLedger, deleteID)
		r.mu.Unlock()
	}
	_, err = r.emit(ctx, event.TypeSessionDeleted, "runtime", &sid, nil, event.SessionDeletedPayload{
		SessionID:         uint64(sid),
		DeletedSessionIDs: sessionIDsToUint64(deleteIDs),
	})
	if err != nil {
		return err
	}
	if r.pers != nil {
		if err := r.pers.DeleteSessionData(deleteIDs); err != nil {
			return err
		}
	}
	if r.media != nil {
		if err := r.media.DeleteSessionAssets(sessionIDsToUint64(deleteIDs)); err != nil {
			return err
		}
	}
	if parentID != 0 {
		if err := r.PersistSessionState(parentID); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) sessionDeleteIsWorking(sid session.ID) bool {
	if r == nil || sid == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.agentStatuses[sid]
	if !ok {
		return true
	}
	return st.State == llmreply.StateWorking
}

func collectSessionSubtreeIDs(graph *session.Graph, rootID session.ID) []session.ID {
	if graph == nil || rootID == 0 {
		return nil
	}
	seen := map[session.ID]struct{}{}
	out := make([]session.ID, 0, 8)
	var walk func(session.ID)
	walk = func(id session.ID) {
		if id == 0 {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
		t, ok := graph.Get(id)
		if !ok || t == nil {
			return
		}
		for _, childID := range t.Children {
			walk(childID)
		}
	}
	walk(rootID)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sessionIDsToUint64(ids []session.ID) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		out = append(out, uint64(id))
	}
	return out
}

func (r *Runtime) CreateChildSession(ctx context.Context, parentID session.ID, summary string, deps []session.ID, splittable bool) (session.ID, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return 0, err
	}
	defer release()
	if parentID == 0 {
		return 0, fmt.Errorf("parent session id is 0")
	}
	parent, ok := r.store.Graph.Get(parentID)
	if !ok {
		return 0, fmt.Errorf("unknown parent session %d", parentID)
	}
	if !parent.Splittable {
		return 0, fmt.Errorf("session %d is not splittable", parentID)
	}
	return r.CreateSessionAs(ctx, summary, deps, &parentID, &splittable, parent.Role.Normalize())
}
