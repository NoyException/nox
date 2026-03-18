package pathutil

import (
	"fmt"
	"path/filepath"
	"strings"
)

var blockedVCSDirNames = map[string]struct{}{
	".git": {},
	".hg":  {},
	".svn": {},
	".bzr": {},
}

func ResolveScopePath(projectRoot, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty scope path")
	}
	if projectRoot == "" {
		return filepath.Abs(filepath.FromSlash(raw))
	}
	if filepath.IsAbs(raw) {
		return filepath.Abs(raw)
	}
	return filepath.Abs(filepath.Join(projectRoot, filepath.FromSlash(raw)))
}

func PathWithinAny(target string, allowed []string) bool {
	for _, root := range allowed {
		rel, err := filepath.Rel(root, target)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

func PathWithinScope(target, projectRoot string, scopePaths []string) bool {
	if len(scopePaths) == 0 {
		return false
	}
	for _, raw := range scopePaths {
		root := strings.TrimSpace(raw)
		if root == "" {
			continue
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(projectRoot, filepath.FromSlash(raw))
		}
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if PathWithinAny(target, []string{root}) {
			return true
		}
	}
	return false
}

func WorkspaceRelativePath(projectRoot, target string) string {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return filepath.ToSlash(filepath.Clean(target))
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return filepath.ToSlash(filepath.Clean(target))
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

func BlockedVCSPath(raw string) bool {
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(raw)), "/") {
		if _, ok := blockedVCSDirNames[part]; ok {
			return true
		}
	}
	return false
}

func BlockedVCSRoot(target, projectRoot string) (string, bool) {
	rel := WorkspaceRelativePath(projectRoot, target)
	parts := strings.Split(rel, "/")
	if len(parts) == 0 {
		return "", false
	}
	prefix := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "." || part == "" {
			continue
		}
		prefix = append(prefix, part)
		if _, ok := blockedVCSDirNames[part]; ok {
			return strings.Join(prefix, "/"), true
		}
	}
	return "", false
}

func ScopeExplicitlyAllowsVCS(target, projectRoot string, scopePaths []string) bool {
	for _, raw := range scopePaths {
		root := strings.TrimSpace(raw)
		if root == "" {
			continue
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(projectRoot, filepath.FromSlash(root))
		}
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if !PathWithinScope(target, projectRoot, []string{root}) {
			continue
		}
		if _, blocked := BlockedVCSRoot(root, projectRoot); blocked {
			return true
		}
	}
	return false
}

func ScopeExplicitlyAllowsVCSPath(projectRoot string, scopePaths []string, target string) bool {
	for _, raw := range scopePaths {
		resolved, err := ResolveScopePath(projectRoot, raw)
		if err != nil {
			continue
		}
		if !PathWithinAny(target, []string{resolved}) {
			continue
		}
		if BlockedVCSPath(raw) || BlockedVCSPath(resolved) {
			return true
		}
	}
	return false
}
