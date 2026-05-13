package tui

import (
	"context"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/session"
)

// Controller is the minimal control surface the TUI needs.
// It lets us keep UI decoupled from runtime.
type Controller interface {
	SafeExit(ctx context.Context, reason string) ([]session.ID, error)
	ForceExit(ctx context.Context, reason string) ([]session.ID, error)
	SaySession(ctx context.Context, sid session.ID, message string) error
	SaySessionParts(ctx context.Context, sid session.ID, parts []content.Part) error
	ImportSessionAttachment(ctx context.Context, sid session.ID, path string) (content.Part, string, error)
	DiscardSessionAttachment(ctx context.Context, sid session.ID, refName string) error
	ContinueSession(ctx context.Context, sid session.ID) error
	CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error)
	SetSessionProvider(ctx context.Context, sid session.ID, providerName string, model string) error
	SyncProviders() error
	StopSession(ctx context.Context, sid session.ID, reason string) error
	InterruptSession(ctx context.Context, sid session.ID, reason string) error
	CheckSession(ctx context.Context, sid session.ID) error
	CompressSession(ctx context.Context, sid session.ID, targetTokens int) error
	DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error
	ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error
	RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error
}
