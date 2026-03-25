package tui

import (
	"context"

	"github.com/nox/internal/nox/task"
)

// Controller is the minimal control surface the TUI needs.
// It lets us keep UI decoupled from runtime.
type Controller interface {
	SayTask(ctx context.Context, tid task.TaskID, message string) error
	ContinueTask(ctx context.Context, tid task.TaskID) error
	CreateSession(ctx context.Context, summary string, role task.Role, providerName string, model string) (task.TaskID, error)
	SyncProviders() error
	PatchTask(ctx context.Context, tid task.TaskID, patch task.Patch) error
	StopTask(ctx context.Context, tid task.TaskID, reason string) error
	KillTask(ctx context.Context, tid task.TaskID, reason string) error
	ApproveUserTool(ctx context.Context, tid task.TaskID, actionID uint64, reason string) error
	RejectUserTool(ctx context.Context, tid task.TaskID, actionID uint64, reason string) error
	CheckTask(ctx context.Context, tid task.TaskID) error
	CompressTask(ctx context.Context, tid task.TaskID, targetTokens int) error
}
