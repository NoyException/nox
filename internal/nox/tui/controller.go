package tui

import (
	"context"

	"github.com/nox/internal/nox/session"
)

// Controller is the minimal control surface the TUI needs.
// It lets us keep UI decoupled from runtime.
type Controller interface {
	SaySession(ctx context.Context, sid session.ID, message string) error
	ContinueSession(ctx context.Context, sid session.ID) error
	CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error)
	SyncProviders() error
	PatchSession(ctx context.Context, sid session.ID, patch session.Patch) error // TODO: Deprecated
	StopSession(ctx context.Context, sid session.ID, reason string) error
	InterruptSession(ctx context.Context, sid session.ID, reason string) error
	CheckSession(ctx context.Context, sid session.ID) error
	CompressSession(ctx context.Context, sid session.ID, targetTokens int) error
	DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error
	ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error
	RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error
}
