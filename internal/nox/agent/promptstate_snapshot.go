package agent

import (
	"context"
	"strings"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/promptstate"
)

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

func promptToolAvailabilitySnapshot(groups *PermissionGroups) []promptstate.ToolAvailabilityStatus {
	if groups == nil {
		return nil
	}
	candidates := []struct {
		name  string
		group PermissionGroup
	}{
		{name: "fs", group: PermissionGroupFS},
		{name: "matcher", group: PermissionGroupMatcher},
		{name: "plan", group: PermissionGroupPlan},
		{name: "log", group: PermissionGroupLog},
		{name: "quota", group: PermissionGroupQuota},
		{name: "code", group: PermissionGroupCode},
		{name: "web", group: PermissionGroupWeb},
		{name: "durable", group: PermissionGroupDurable},
		{name: "term", group: PermissionGroupTerm},
	}
	out := make([]promptstate.ToolAvailabilityStatus, 0, len(candidates))
	for _, item := range candidates {
		permission := promptstate.ToolPermissionDenied
		permissionSummary := "not permitted in this session"
		if groups.Allows(item.group) {
			permission = promptstate.ToolPermissionAllowed
			permissionSummary = ""
		}
		out = append(out, promptstate.ToolAvailabilityStatus{
			Name:              item.name,
			Permission:        permission,
			PermissionSummary: permissionSummary,
			Runtime:           promptstate.ToolRuntimeUnknown,
		})
	}
	return out
}

func promptToolAvailabilitySnapshotFromRegistry(ctx context.Context, groups *PermissionGroups, registry *tool.Registry) []promptstate.ToolAvailabilityStatus {
	_ = ctx
	base := promptToolAvailabilitySnapshot(groups)
	if registry == nil {
		return base
	}
	current := map[string]promptstate.ToolAvailabilityStatus{}
	for _, item := range registry.AvailabilitySnapshot() {
		permission, permissionSummary := promptToolPermissionStatus(groups, item.Tool, item.Name)
		current[item.Name] = promptstate.ToolAvailabilityStatus{
			Name:              item.Name,
			Tool:              item.Tool,
			Operation:         item.Operation,
			Permission:        permission,
			PermissionSummary: permissionSummary,
			Runtime:           promptRuntimeState(item.Available),
			RuntimeSummary:    item.Summary,
			RefreshedAt:       item.CheckedAt,
		}
	}
	out := make([]promptstate.ToolAvailabilityStatus, 0, len(base))
	for _, item := range base {
		if currentItem, ok := current[item.Name]; ok {
			currentItem.Permission = item.Permission
			if currentItem.PermissionSummary == "" {
				currentItem.PermissionSummary = item.PermissionSummary
			}
			out = append(out, currentItem)
			delete(current, item.Name)
			continue
		}
		out = append(out, item)
	}
	for _, item := range current {
		out = append(out, item)
	}
	return out
}

func promptRuntimeState(available bool) promptstate.ToolRuntimeState {
	if available {
		return promptstate.ToolRuntimeAvailable
	}
	return promptstate.ToolRuntimeUnavailable
}

func promptToolPermissionStatus(groups *PermissionGroups, names ...string) (promptstate.ToolPermissionState, string) {
	for _, name := range names {
		if group, ok := promptPermissionGroupForToolName(name); ok {
			if groups != nil && groups.Allows(group) {
				return promptstate.ToolPermissionAllowed, ""
			}
			return promptstate.ToolPermissionDenied, "not permitted in this session"
		}
	}
	if groups == nil {
		return promptstate.ToolPermissionDenied, "not permitted in this session"
	}
	return promptstate.ToolPermissionAllowed, ""
}

func promptPermissionGroupForToolName(name string) (PermissionGroup, bool) {
	switch strings.TrimSpace(strings.ToLower(name)) {
	case "fs", "filesystem":
		return PermissionGroupFS, true
	case "matcher":
		return PermissionGroupMatcher, true
	case "plan":
		return PermissionGroupPlan, true
	case "log":
		return PermissionGroupLog, true
	case "quota":
		return PermissionGroupQuota, true
	case "code", "code_move":
		return PermissionGroupCode, true
	case "web":
		return PermissionGroupWeb, true
	case "durable":
		return PermissionGroupDurable, true
	case "term", "terminal":
		return PermissionGroupTerm, true
	case "session":
		return PermissionGroupSession, true
	case "control":
		return PermissionGroupControl, true
	default:
		return "", false
	}
}
