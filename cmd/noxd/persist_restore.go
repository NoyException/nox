package main

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/runtime"
)

func defaultPersistentLogPath() string {
	wd, err := os.Getwd()
	if err != nil {
		return persist.DefaultLogPath(".")
	}
	return persist.DefaultLogPath(wd)
}

func hasPersistentState(logPath string) (bool, error) {
	clean := strings.TrimSpace(logPath)
	if clean == "" || strings.EqualFold(clean, os.DevNull) {
		return false, nil
	}
	if _, err := os.Stat(clean); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	store := persist.NewSessionStoreFromLogPath(clean)
	if store == nil {
		return false, nil
	}
	return store.HasData()
}

func restoreRuntimeFromPersistence(ctx context.Context, rt *runtime.Runtime, logPath string) (bool, error) {
	if rt == nil {
		return false, nil
	}
	ok, err := hasPersistentState(logPath)
	if err != nil || !ok {
		return false, err
	}
	s, err := rt.Replay(ctx, logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	rt.ResumeLiveLLM()
	return s != nil && len(s.Graph.Sessions) > 0, nil
}
