package tool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const codeMoveWorkspaceRootInputKey = "__workspace_root"

type CodeMove struct{}

func NewCodeMoveForRuntime() CodeMove {
	return CodeMove{}
}

func (CodeMove) Spec() Spec {
	return Spec{
		Name:        "code_move",
		Description: "Move or rename a file through the runtime",
		Operations: []OperationSpec{
			{Name: "move", Description: "Move or rename a file"},
		},
	}
}

func (CodeMove) ApprovalFor(operation string, input map[string]any, _ *State) ApprovalSpec {
	if strings.TrimSpace(operation) != "move" {
		return ApprovalSpec{}
	}
	workspaceRoot := strings.TrimSpace(firstNonEmptyString(input[codeMoveWorkspaceRootInputKey]))
	fromPath := strings.TrimSpace(firstNonEmptyString(input["from_path"]))
	toPath := strings.TrimSpace(firstNonEmptyString(input["to_path"]))
	if workspaceRoot == "" {
		return ApprovalSpec{
			Required: true,
			Target:   "code.move",
			Reason:   "workspace root is not configured",
		}
	}
	fromAbs, fromErr := resolveCodeMovePath(workspaceRoot, fromPath)
	toAbs, toErr := resolveCodeMovePath(workspaceRoot, toPath)
	if fromErr != nil || toErr != nil {
		parts := make([]string, 0, 2)
		if fromErr != nil {
			parts = append(parts, fromErr.Error())
		}
		if toErr != nil {
			parts = append(parts, toErr.Error())
		}
		return ApprovalSpec{
			Required: true,
			Target:   "code.move",
			Reason:   strings.Join(parts, "; "),
		}
	}
	if pathWithinBase(workspaceRoot, fromAbs) && pathWithinBase(workspaceRoot, toAbs) {
		return ApprovalSpec{}
	}
	return ApprovalSpec{
		Required: true,
		Target:   "code.move",
		Reason:   fmt.Sprintf("move crosses workspace boundary:\nfrom: %s\nto: %s", fromAbs, toAbs),
	}
}

func (CodeMove) Run(_ context.Context, req Request, _ func(delta string)) (Result, error) {
	fromPath := strings.TrimSpace(firstNonEmptyString(req.Input["from_path"]))
	toPath := strings.TrimSpace(firstNonEmptyString(req.Input["to_path"]))
	workspaceRoot := strings.TrimSpace(firstNonEmptyString(req.Input[codeMoveWorkspaceRootInputKey]))
	fromAbs, err := resolveCodeMovePath(workspaceRoot, fromPath)
	if err != nil {
		return Result{Summary: err.Error(), Error: err.Error()}, nil
	}
	toAbs, err := resolveCodeMovePath(workspaceRoot, toPath)
	if err != nil {
		return Result{Summary: err.Error(), Error: err.Error()}, nil
	}
	if info, statErr := os.Stat(toAbs); statErr == nil {
		summary := fmt.Sprintf("code.move: destination already exists: %s", toAbs)
		if info.IsDir() {
			summary = fmt.Sprintf("code.move: destination directory already exists: %s", toAbs)
		}
		return Result{Summary: summary, Error: summary}, nil
	} else if !os.IsNotExist(statErr) {
		return Result{Summary: statErr.Error(), Error: statErr.Error()}, nil
	}
	if err := os.MkdirAll(filepath.Dir(toAbs), 0o755); err != nil {
		return Result{Summary: err.Error(), Error: err.Error()}, nil
	}
	if err := os.Rename(fromAbs, toAbs); err != nil {
		return Result{Summary: err.Error(), Error: err.Error()}, nil
	}
	return Result{
		OK:      true,
		Summary: fmt.Sprintf("code.move %s -> %s", fromPath, toPath),
		Output: map[string]any{
			"from_path":     fromPath,
			"to_path":       toPath,
			"from_path_abs": fromAbs,
			"to_path_abs":   toAbs,
			"display":       fmt.Sprintf("from:\n%s\n\nto:\n%s", fromAbs, toAbs),
		},
	}, nil
}

func resolveCodeMovePath(workspaceRoot, rawPath string) (string, error) {
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	if workspaceRoot == "" {
		return "", fmt.Errorf("code.move: workspace root is not configured")
	}
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", fmt.Errorf("code.move: path is required")
	}
	target := rawPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(workspaceRoot, target)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func pathWithinBase(base, target string) bool {
	base = filepath.Clean(strings.TrimSpace(base))
	target = filepath.Clean(strings.TrimSpace(target))
	if base == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	rel = filepath.Clean(rel)
	return rel == "." || (!strings.HasPrefix(rel, "..") && rel != "..")
}
