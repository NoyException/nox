package agent

import "github.com/nox/internal/nox/promptstate"

func promptPermissionSnapshot(groups *PermissionGroups) promptstate.PermissionSnapshot {
	if groups == nil {
		return promptstate.PermissionSnapshot{}
	}
	allowed := groups.List()
	snapshot := promptstate.PermissionSnapshot{}
	for _, group := range allowed {
		snapshot.Allow(promptstate.PermissionGroup(group))
	}
	return snapshot
}

func promptPermissionSnapshotPtr(groups *PermissionGroups) *promptstate.PermissionSnapshot {
	if groups == nil {
		return nil
	}
	snapshot := promptPermissionSnapshot(groups)
	return &snapshot
}
