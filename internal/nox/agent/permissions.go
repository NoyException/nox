package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/session"
)

type PermissionGroup string

type DefaultPermissionGroup string

const (
	PermissionGroupFS      PermissionGroup = "fs"
	PermissionGroupMatcher PermissionGroup = "matcher"
	PermissionGroupPlan    PermissionGroup = "plan"
	PermissionGroupLog     PermissionGroup = "log"
	PermissionGroupQuota   PermissionGroup = "quota"
	PermissionGroupCode    PermissionGroup = "code"
	PermissionGroupWeb     PermissionGroup = "web"
	PermissionGroupSession PermissionGroup = "session"
	PermissionGroupDurable PermissionGroup = "durable"
	PermissionGroupTerm    PermissionGroup = "term"
	PermissionGroupControl PermissionGroup = "control"

	DefaultPermissionGroupWorker     DefaultPermissionGroup = "worker"
	DefaultPermissionGroupReviewer   DefaultPermissionGroup = "reviewer"
	DefaultPermissionGroupSupervisor DefaultPermissionGroup = "supervisor"
)

type PermissionGroups struct {
	allowed map[PermissionGroup]struct{}
}

func defaultPermissionGroupForSessionRole(role session.Role) DefaultPermissionGroup {
	switch role.Normalize() {
	case session.RoleReviewer:
		return DefaultPermissionGroupReviewer
	case session.RoleSupervisor:
		return DefaultPermissionGroupSupervisor
	default:
		return DefaultPermissionGroupWorker
	}
}

func NewPermissionGroupsForSessionRole(role session.Role, tools *tool.Registry) *PermissionGroups {
	return NewPermissionGroupsForRole(defaultPermissionGroupForSessionRole(role), tools)
}

func NewPermissionGroupsForRole(role DefaultPermissionGroup, tools *tool.Registry) *PermissionGroups {
	groups := &PermissionGroups{allowed: map[PermissionGroup]struct{}{}}
	groups.Allow(PermissionGroupMatcher)
	groups.Allow(PermissionGroupPlan)
	groups.Allow(PermissionGroupLog)
	groups.Allow(PermissionGroupQuota)
	groups.Allow(PermissionGroupDurable)
	switch role {
	case DefaultPermissionGroupSupervisor:
		groups.Allow(PermissionGroupSession)
		groups.Allow(PermissionGroupControl)
	case DefaultPermissionGroupReviewer:
		// reviewer intentionally has no code/session/control permissions.
	default:
		groups.Allow(PermissionGroupCode)
	}
	if tools != nil {
		if _, ok := tools.GetSpec("filesystem"); ok {
			groups.Allow(PermissionGroupFS)
		}
		if _, ok := tools.GetSpec("web"); ok {
			groups.Allow(PermissionGroupWeb)
		}
		if role == DefaultPermissionGroupWorker {
			if _, ok := tools.GetSpec("apply_patch"); ok {
				groups.Allow(PermissionGroupCode)
			}
		}
		if _, ok := tools.GetSpec("terminal"); ok {
			groups.Allow(PermissionGroupTerm)
		}
	}
	return groups
}

func NewPermissionGroupsDefault(tools *tool.Registry) *PermissionGroups {
	return NewPermissionGroupsForRole(DefaultPermissionGroupWorker, tools)
}

func NewPermissionGroupsWorker(tools *tool.Registry) *PermissionGroups {
	return NewPermissionGroupsForRole(DefaultPermissionGroupWorker, tools)
}

func NewPermissionGroupsReviewer(tools *tool.Registry) *PermissionGroups {
	return NewPermissionGroupsForRole(DefaultPermissionGroupReviewer, tools)
}

func NewPermissionGroupsSupervisor(tools *tool.Registry) *PermissionGroups {
	return NewPermissionGroupsForRole(DefaultPermissionGroupSupervisor, tools)
}

func (g *PermissionGroups) RoleDefaultAllowed(group PermissionGroup) bool {
	if g == nil {
		return false
	}
	return g.Allows(group)
}

func (g *PermissionGroups) Allow(group PermissionGroup) {
	if g == nil {
		return
	}
	if g.allowed == nil {
		g.allowed = map[PermissionGroup]struct{}{}
	}
	if strings.TrimSpace(string(group)) == "" {
		return
	}
	g.allowed[group] = struct{}{}
}

func (g *PermissionGroups) Deny(group PermissionGroup) {
	if g == nil || g.allowed == nil {
		return
	}
	delete(g.allowed, group)
}

func (g *PermissionGroups) Allows(group PermissionGroup) bool {
	if g == nil || g.allowed == nil {
		return false
	}
	_, ok := g.allowed[group]
	return ok
}

func (g *PermissionGroups) List() []PermissionGroup {
	if g == nil || g.allowed == nil {
		return nil
	}
	out := make([]PermissionGroup, 0, len(g.allowed))
	for group := range g.allowed {
		out = append(out, group)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i] < out[j]
	})
	return out
}

func permissionGroupForAction(act action.Action) (PermissionGroup, error) {
	switch act.Kind {
	case action.KindScript:
		return "", nil
	case action.KindFilesystem:
		return PermissionGroupFS, nil
	case action.KindWeb:
		return PermissionGroupWeb, nil
	case action.KindTerminal:
		return PermissionGroupTerm, nil
	case action.KindApplyPatch:
		return PermissionGroupCode, nil
	case action.KindSession:
		return PermissionGroupSession, nil
	case action.KindDurable:
		return PermissionGroupDurable, nil
	case action.KindSay, action.KindStop, action.KindInterrupt:
		return PermissionGroupControl, nil
	default:
		return "", fmt.Errorf("unknown action kind: %s", act.Kind)
	}
}

func (g *PermissionGroups) ValidateAction(act action.Action) error {
	if g == nil {
		return fmt.Errorf("permission groups is nil")
	}
	if strings.TrimSpace(string(act.Kind)) == "" {
		return fmt.Errorf("action kind is empty")
	}

	group, err := permissionGroupForAction(act)
	if err != nil {
		return err
	}
	if group != "" && !g.Allows(group) {
		return fmt.Errorf("%s permission not allowed", group)
	}

	switch act.Kind {
	case action.KindScript:
		if act.Script == nil || strings.TrimSpace(act.Script.Source) == "" {
			return fmt.Errorf("script.source is empty")
		}
		return nil
	case action.KindFilesystem:
		if act.Filesystem == nil {
			return fmt.Errorf("filesystem payload is nil")
		}
		if strings.TrimSpace(act.Filesystem.Method) == "" {
			return fmt.Errorf("filesystem.method is empty")
		}
		if strings.TrimSpace(act.Filesystem.Path) == "" {
			return fmt.Errorf("filesystem.path is empty")
		}
		switch strings.TrimSpace(act.Filesystem.Method) {
		case "search":
			if len(act.Filesystem.Contents) == 0 {
				return fmt.Errorf("filesystem.search.content is empty")
			}
		}
		return nil
	case action.KindWeb:
		if act.Web == nil {
			return fmt.Errorf("web payload is nil")
		}
		method := strings.TrimSpace(act.Web.Method)
		if method == "" {
			return fmt.Errorf("web.method is empty")
		}
		switch method {
		case "search":
			if strings.TrimSpace(act.Web.Query) == "" {
				return fmt.Errorf("web.query is empty")
			}
		case "fetch":
			if strings.TrimSpace(act.Web.URL) == "" {
				return fmt.Errorf("web.url is empty")
			}
		default:
			return fmt.Errorf("web.method is invalid")
		}
		return nil
	case action.KindTerminal:
		if act.Terminal == nil {
			return fmt.Errorf("terminal payload is nil")
		}
		if strings.EqualFold(strings.TrimSpace(act.Terminal.Method), "exec") {
			if strings.TrimSpace(act.Terminal.Cmd) == "" {
				return fmt.Errorf("terminal.cmd is empty")
			}
			if strings.TrimSpace(act.Terminal.CWD) == "" {
				return fmt.Errorf("terminal.cwd is empty")
			}
			if act.Terminal.TimeoutMS <= 0 {
				return fmt.Errorf("terminal.timeout_ms must be > 0")
			}
			return nil
		}
		if strings.TrimSpace(act.Terminal.Content) == "" {
			return fmt.Errorf("terminal.content is empty")
		}
		hasPID := act.Terminal.PID > 0
		hasType := strings.TrimSpace(act.Terminal.TerminalType) != ""
		if hasPID == hasType {
			return fmt.Errorf("terminal requires exactly one of pid or terminal_type")
		}
		return nil
	case action.KindApplyPatch:
		if act.ApplyPatch == nil || strings.TrimSpace(act.ApplyPatch.Content) == "" {
			return fmt.Errorf("apply_patch.content is empty")
		}
		return nil
	case action.KindSession:
		if act.Session == nil {
			return fmt.Errorf("session payload is nil")
		}
		switch strings.TrimSpace(act.Session.Method) {
		case "add_child":
			if strings.TrimSpace(act.Session.Summary) == "" {
				return fmt.Errorf("session add_child summary is empty")
			}
		case "delete":
			if act.Session.SessionID == 0 {
				return fmt.Errorf("session %s session_id is 0", strings.TrimSpace(act.Session.Method))
			}
		default:
			return fmt.Errorf("session.method is invalid")
		}
		return nil
	case action.KindDurable:
		if act.Durable == nil {
			return fmt.Errorf("durable payload is nil")
		}
		if strings.TrimSpace(string(act.Durable.Method)) == "" {
			return fmt.Errorf("durable.method is empty")
		}
		return nil
	case action.KindSay:
		if act.Say == nil || strings.TrimSpace(act.Say.Message) == "" {
			return fmt.Errorf("say.message is empty")
		}
		if act.Say.TargetSessionID == 0 {
			return fmt.Errorf("say.target_session_id is 0")
		}
		return nil
	case action.KindStop:
		if act.Stop == nil {
			return fmt.Errorf("stop payload is nil")
		}
		if act.Stop.TargetSessionID == 0 {
			return fmt.Errorf("stop.target_session_id is 0")
		}
		return nil
	case action.KindInterrupt:
		if act.Interrupt == nil {
			return fmt.Errorf("interrupt payload is nil")
		}
		if act.Interrupt.TargetSessionID == 0 {
			return fmt.Errorf("interrupt.target_session_id is 0")
		}
		return nil
	default:
		return fmt.Errorf("unknown action kind: %s", act.Kind)
	}
}
