package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/media"
	"github.com/nox/internal/nox/session"
)

func (r *Runtime) ImportSessionAttachment(ctx context.Context, sid session.ID, rawPath string) (content.Part, string, error) {
	release, err := r.beginExternalMutation()
	if err != nil {
		return content.Part{}, "", err
	}
	defer release()
	return r.importSessionAttachment(ctx, sid, rawPath)
}

func (r *Runtime) importSessionAttachment(_ context.Context, sid session.ID, rawPath string) (content.Part, string, error) {
	if sid == 0 {
		return content.Part{}, "", fmt.Errorf("session id is 0")
	}
	if r == nil || r.media == nil {
		return content.Part{}, "", fmt.Errorf("media store is not configured")
	}
	if _, ok := r.store.Graph.Get(sid); !ok {
		return content.Part{}, "", fmt.Errorf("session %d not found", sid)
	}
	absPath, err := r.resolveUserAttachmentPath(rawPath)
	if err != nil {
		return content.Part{}, "", err
	}
	meta, err := r.media.ImportFile(absPath)
	if err != nil {
		return content.Part{}, "", err
	}
	entry, err := r.media.TrackSessionAssetReference(uint64(sid), meta, rawPath)
	if err != nil {
		return content.Part{}, "", err
	}
	return sessionAttachmentPart(entry), entry.Name, nil
}

func (r *Runtime) DiscardSessionAttachment(ctx context.Context, sid session.ID, refName string) error {
	release, err := r.beginExternalMutation()
	if err != nil {
		return err
	}
	defer release()
	_ = ctx
	if sid == 0 {
		return fmt.Errorf("session id is 0")
	}
	if r == nil || r.media == nil {
		return fmt.Errorf("media store is not configured")
	}
	if _, ok := r.store.Graph.Get(sid); !ok {
		return fmt.Errorf("session %d not found", sid)
	}
	return r.media.RemoveSessionAsset(uint64(sid), refName)
}

func (r *Runtime) resolveUserAttachmentPath(rawPath string) (string, error) {
	candidate := strings.TrimSpace(rawPath)
	if candidate == "" {
		return "", fmt.Errorf("attachment path is empty")
	}
	if len(candidate) >= 2 {
		if (candidate[0] == '"' && candidate[len(candidate)-1] == '"') || (candidate[0] == '\'' && candidate[len(candidate)-1] == '\'') {
			candidate = strings.TrimSpace(candidate[1 : len(candidate)-1])
		}
	}
	candidate = strings.TrimPrefix(candidate, "file://")
	candidate = strings.TrimPrefix(candidate, "FILE://")
	if len(candidate) >= 3 && candidate[0] == '/' && candidate[2] == ':' {
		candidate = candidate[1:]
	}
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return "", fmt.Errorf("attachment path is empty")
	}
	if strings.ContainsAny(candidate, "\r\n") {
		return "", fmt.Errorf("attachment path must point to a single file")
	}
	if filepath.IsAbs(candidate) {
		return validateAttachmentPath(candidate, rawPath)
	}
	base := strings.TrimSpace(r.agentConfig.WorkspaceRoot)
	if base == "" {
		base = "."
	}
	return validateAttachmentPath(filepath.Join(base, candidate), rawPath)
}

func validateAttachmentPath(path string, rawPath string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a file", strings.TrimSpace(rawPath))
	}
	return abs, nil
}

func sessionAttachmentPart(entry media.SessionAssetEntry) content.Part {
	mimeType := strings.TrimSpace(entry.MIMEType)
	if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
		return content.ImagePart(entry.AssetID, mimeType, "auto", entry.OriginalName)
	}
	return content.FilePart(entry.AssetID, mimeType, entry.OriginalName)
}
