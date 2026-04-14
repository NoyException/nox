package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) beginExternalMutation() (func(), error) {
	if r == nil {
		return func() {}, nil
	}
	r.gateMu.RLock()
	switch r.gateState {
	case runtimeGateOpen:
		return r.gateMu.RUnlock, nil
	case runtimeGateClosed:
		r.gateMu.RUnlock()
		return nil, errRuntimeClosed
	default:
		r.gateMu.RUnlock()
		return nil, errRuntimeClosing
	}
}

func (r *Runtime) beginExitAttempt() (func(success bool), error) {
	if r == nil {
		return func(bool) {}, nil
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	switch r.gateState {
	case runtimeGateOpen:
		r.gateState = runtimeGateClosing
	case runtimeGateClosed:
		return nil, errRuntimeClosed
	default:
		return nil, errRuntimeClosing
	}
	return func(success bool) {
		if success || r == nil {
			return
		}
		r.gateMu.Lock()
		defer r.gateMu.Unlock()
		if r.gateState == runtimeGateClosing {
			r.gateState = runtimeGateOpen
		}
	}, nil
}

func (r *Runtime) beginPermanentClose() {
	if r == nil {
		return
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	if r.gateState == runtimeGateOpen {
		r.gateState = runtimeGateClosing
	}
}

func (r *Runtime) finishPermanentClose() {
	if r == nil {
		return
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	r.gateState = runtimeGateClosed
}

func (r *Runtime) closeRuntime() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		r.beginPermanentClose()
		defer r.finishPermanentClose()
		if r.rootCancel != nil {
			r.rootCancel()
		}
		if r.toolCleanup != nil {
			r.toolCleanup()
		}
		if err := r.flushSessionPersistence(); err != nil {
			r.closeErr = err
			return
		}
		if r.state != nil {
			r.closeErr = r.state.Close()
		}
	})
	return r.closeErr
}

func (r *Runtime) SafeExit(ctx context.Context, reason string) ([]session.ID, error) {
	release, err := r.beginExitAttempt()
	if err != nil {
		if errors.Is(err, errRuntimeClosed) {
			return nil, nil
		}
		return nil, err
	}
	var parked []*agent.Agent
	blockers := make([]session.ID, 0)
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if !item.HasLiveAgent {
			continue
		}
		if !item.canTryParkNow() {
			blockers = append(blockers, item.SessionID)
			continue
		}
		a, ok := r.liveAgentForSession(item.SessionID)
		if !ok {
			blockers = append(blockers, item.SessionID)
			continue
		}
		if a.TryParkNowForExit() {
			parked = append(parked, a)
			continue
		}
		blockers = append(blockers, item.SessionID)
	}
	if len(blockers) > 0 {
		r.rollbackExitPark(parked)
		release(false)
		return blockers, nil
	}
	blockers, err = r.tryExit(ctx, reason)
	if err != nil {
		r.rollbackExitPark(parked)
		release(false)
		return nil, err
	}
	if len(blockers) > 0 {
		r.rollbackExitPark(parked)
		release(false)
		return blockers, nil
	}
	release(true)
	return nil, nil
}

func (r *Runtime) ForceExit(ctx context.Context, reason string) ([]session.ID, error) {
	release, err := r.beginExitAttempt()
	if err != nil {
		if errors.Is(err, errRuntimeClosed) {
			return nil, nil
		}
		return nil, err
	}
	var (
		touched     []*agent.Agent
		interrupted []session.ID
	)
	rollback := func() {
		r.rollbackExitPark(touched)
		release(false)
	}
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if !item.HasLiveAgent {
			continue
		}
		a, ok := r.liveAgentForSession(item.SessionID)
		if !ok {
			continue
		}
		if item.canTryParkNow() && a.TryParkNowForExit() {
			touched = append(touched, a)
			continue
		}
		a.InterruptAndParkForExit(reason)
		touched = append(touched, a)
		if err := r.InterruptSessionWithoutUserInput(context.Background(), item.SessionID, reason); err != nil {
			rollback()
			return nil, err
		}
		interrupted = append(interrupted, item.SessionID)
	}
	if err := r.waitForInterruptedExitParks(context.Background(), interrupted); err != nil {
		rollback()
		return nil, err
	}
	blockers, err := r.tryExit(context.Background(), reason)
	if err != nil {
		rollback()
		return nil, err
	}
	if len(blockers) > 0 {
		panic(fmt.Sprintf("runtime: ForceExit reached tryExit with remaining blockers: %v", blockers))
	}
	release(true)
	return nil, nil
}

func (r *Runtime) liveAgentForSession(sid session.ID) (*agent.Agent, bool) {
	if r == nil || sid == 0 || r.store == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	aid, ok := r.store.AgentForSession(sid)
	if !ok || aid == 0 {
		return nil, false
	}
	obj, ok := r.agentObjs[aid]
	if !ok || obj == nil {
		return nil, false
	}
	a, ok := obj.(*agent.Agent)
	return a, ok
}

func (r *Runtime) rollbackExitPark(agents []*agent.Agent) {
	if r == nil || len(agents) == 0 {
		return
	}
	seen := map[*agent.Agent]struct{}{}
	for _, a := range agents {
		if a == nil {
			continue
		}
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		a.UnparkAfterExitAbort()
	}
}

func (r *Runtime) waitForInterruptedExitParks(ctx context.Context, sids []session.ID) error {
	if r == nil || len(sids) == 0 {
		return nil
	}
	pending := make(map[session.ID]struct{}, len(sids))
	for _, sid := range sids {
		if sid != 0 {
			pending[sid] = struct{}{}
		}
	}
	if len(pending) == 0 {
		return nil
	}
	for {
		if err := r.stabilizeControlTransitions(ctx); err != nil {
			return err
		}
		snapshots := r.collectRuntimeSessionSnapshots()
		snapshotByID := make(map[session.ID]runtimeSessionSnapshot, len(snapshots))
		for _, item := range snapshots {
			snapshotByID[item.SessionID] = item
		}
		remaining := 0
		remainingIDs := make([]session.ID, 0, len(pending))
		for sid := range pending {
			item, ok := snapshotByID[sid]
			if !ok || !item.HasLiveAgent || item.AgentExitParked {
				continue
			}
			remaining++
			remainingIDs = append(remainingIDs, sid)
		}
		if remaining == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w waiting for exit park on sessions %v", ctx.Err(), remainingIDs)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (r *Runtime) tryExit(ctx context.Context, reason string) ([]session.ID, error) {
	if r == nil {
		return nil, nil
	}
	if err := r.stabilizeControlTransitions(ctx); err != nil {
		return nil, err
	}
	issues := r.exitSafetyIssues()
	if len(issues) > 0 {
		blockers := make([]session.ID, 0, len(issues))
		for _, item := range issues {
			if item.SessionID != 0 {
				blockers = append(blockers, item.SessionID)
			}
		}
		return blockers, nil
	}
	if err := r.sealSessionsForExit(ctx, reason); err != nil {
		return nil, err
	}
	if err := r.closeRuntime(); err != nil {
		return nil, err
	}
	return nil, nil
}

func (r *Runtime) exitSafetyIssues() []runtimeSessionSnapshot {
	issues := make([]runtimeSessionSnapshot, 0)
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if !item.exitReady() {
			issues = append(issues, item)
		}
	}
	return issues
}

func (r *Runtime) sealSessionsForExit(ctx context.Context, _ string) error {
	if r == nil || r.store == nil || r.store.Graph == nil {
		return nil
	}
	for _, item := range r.collectRuntimeSessionSnapshots() {
		if item.Lifecycle == session.StatusFinished {
			continue
		}
		status := item.Lifecycle
		if status == session.StatusStopping || status == session.StatusInterrupting {
			status = session.StatusAborted
		}
		if status == session.StatusAborted {
			continue
		}
		if err := r.transitionSessionStatus(ctx, item.SessionID, item.AgentID, session.StatusAborted); err != nil {
			return err
		}
	}
	return nil
}
