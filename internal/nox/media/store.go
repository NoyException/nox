package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type AssetMeta struct {
	ID           string `json:"id"`
	SHA256       string `json:"sha256"`
	MIMEType     string `json:"mime_type,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	PageCount    int    `json:"page_count,omitempty"`
	OriginalName string `json:"original_name,omitempty"`
}

type Store struct {
	root string
}

type SessionAssetEntry struct {
	Name         string `json:"name"`
	AssetID      string `json:"asset_id"`
	Hidden       bool   `json:"hidden,omitempty"`
	Kind         string `json:"kind,omitempty"`
	MIMEType     string `json:"mime_type,omitempty"`
	OriginalName string `json:"original_name,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	PageCount    int    `json:"page_count,omitempty"`
	SourcePath   string `json:"source_path,omitempty"`
}

type sessionAssetManifest struct {
	SessionID uint64              `json:"session_id"`
	Assets    []SessionAssetEntry `json:"assets,omitempty"`
}

func NewStore(workspaceRoot string) *Store {
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	if workspaceRoot == "" {
		return nil
	}
	return &Store{root: filepath.Join(workspaceRoot, ".nox", "assets")}
}

func (s *Store) Root() string {
	if s == nil {
		return ""
	}
	return s.root
}

func (s *Store) Ensure() error {
	if s == nil || strings.TrimSpace(s.root) == "" {
		return fmt.Errorf("media: store root is empty")
	}
	if err := os.MkdirAll(s.root, 0o755); err != nil {
		return err
	}
	return os.MkdirAll(s.sessionManifestDir(), 0o755)
}

func (s *Store) ImportFile(path string) (AssetMeta, error) {
	if s == nil {
		return AssetMeta{}, fmt.Errorf("media: store is nil")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return AssetMeta{}, err
	}
	return s.ImportBytes(filepath.Base(path), data)
}

func (s *Store) ImportBytes(name string, data []byte) (AssetMeta, error) {
	if s == nil {
		return AssetMeta{}, fmt.Errorf("media: store is nil")
	}
	if err := s.Ensure(); err != nil {
		return AssetMeta{}, err
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	meta := AssetMeta{
		ID:           id,
		SHA256:       id,
		MIMEType:     strings.TrimSpace(http.DetectContentType(data)),
		SizeBytes:    int64(len(data)),
		OriginalName: strings.TrimSpace(name),
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		meta.Width = cfg.Width
		meta.Height = cfg.Height
	}
	if IsPDFMIMEType(meta.MIMEType) {
		if doc, err := ParsePDFTextDocument(data); err == nil {
			meta.PageCount = doc.PageCount
		}
	}
	if err := os.WriteFile(s.assetPath(id), data, 0o644); err != nil {
		return AssetMeta{}, err
	}
	if err := writeMetaFile(s.metaPath(id), meta); err != nil {
		return AssetMeta{}, err
	}
	return meta, nil
}

func (s *Store) Resolve(id string) (string, AssetMeta, error) {
	if s == nil {
		return "", AssetMeta{}, fmt.Errorf("media: store is nil")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", AssetMeta{}, fmt.Errorf("media: asset id is empty")
	}
	meta, err := s.Stat(id)
	if err != nil {
		return "", AssetMeta{}, err
	}
	return s.assetPath(id), meta, nil
}

func (s *Store) Stat(id string) (AssetMeta, error) {
	if s == nil {
		return AssetMeta{}, fmt.Errorf("media: store is nil")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return AssetMeta{}, fmt.Errorf("media: asset id is empty")
	}
	data, err := os.ReadFile(s.metaPath(id))
	if err != nil {
		return AssetMeta{}, err
	}
	var meta AssetMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return AssetMeta{}, err
	}
	if strings.TrimSpace(meta.ID) == "" {
		meta.ID = id
	}
	if strings.TrimSpace(meta.SHA256) == "" {
		meta.SHA256 = id
	}
	return meta, nil
}

func (s *Store) Open(id string) (AssetMeta, io.ReadCloser, error) {
	if s == nil {
		return AssetMeta{}, nil, fmt.Errorf("media: store is nil")
	}
	path, meta, err := s.Resolve(id)
	if err != nil {
		return AssetMeta{}, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return AssetMeta{}, nil, err
	}
	return meta, f, nil
}

func (s *Store) RegisterSessionAsset(sessionID uint64, name string, meta AssetMeta, sourcePath string) (SessionAssetEntry, error) {
	if s == nil {
		return SessionAssetEntry{}, fmt.Errorf("media: store is nil")
	}
	if sessionID == 0 {
		return SessionAssetEntry{}, fmt.Errorf("media: session id is empty")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return SessionAssetEntry{}, fmt.Errorf("media: asset name is empty")
	}
	if strings.TrimSpace(meta.ID) == "" {
		return SessionAssetEntry{}, fmt.Errorf("media: asset id is empty")
	}
	manifest, err := s.readSessionManifest(sessionID)
	if err != nil {
		return SessionAssetEntry{}, err
	}
	for _, item := range manifest.Assets {
		if strings.EqualFold(strings.TrimSpace(item.Name), name) {
			return SessionAssetEntry{}, fmt.Errorf("media: asset name %q already exists in session %d", name, sessionID)
		}
	}
	entry := SessionAssetEntry{
		Name:         name,
		AssetID:      strings.TrimSpace(meta.ID),
		Hidden:       false,
		Kind:         assetKindFromMeta(meta),
		MIMEType:     strings.TrimSpace(meta.MIMEType),
		OriginalName: strings.TrimSpace(meta.OriginalName),
		SizeBytes:    meta.SizeBytes,
		Width:        meta.Width,
		Height:       meta.Height,
		PageCount:    meta.PageCount,
		SourcePath:   strings.TrimSpace(sourcePath),
	}
	manifest.Assets = append(manifest.Assets, entry)
	sort.Slice(manifest.Assets, func(i, j int) bool {
		return strings.ToLower(manifest.Assets[i].Name) < strings.ToLower(manifest.Assets[j].Name)
	})
	if err := s.writeSessionManifest(manifest); err != nil {
		return SessionAssetEntry{}, err
	}
	return entry, nil
}

func (s *Store) TrackSessionAssetReference(sessionID uint64, meta AssetMeta, sourcePath string) (SessionAssetEntry, error) {
	if s == nil {
		return SessionAssetEntry{}, fmt.Errorf("media: store is nil")
	}
	if sessionID == 0 {
		return SessionAssetEntry{}, fmt.Errorf("media: session id is empty")
	}
	if strings.TrimSpace(meta.ID) == "" {
		return SessionAssetEntry{}, fmt.Errorf("media: asset id is empty")
	}
	manifest, err := s.readSessionManifest(sessionID)
	if err != nil {
		return SessionAssetEntry{}, err
	}
	entry := SessionAssetEntry{
		Name:         nextHiddenSessionAssetName(manifest.Assets, meta),
		AssetID:      strings.TrimSpace(meta.ID),
		Hidden:       true,
		Kind:         assetKindFromMeta(meta),
		MIMEType:     strings.TrimSpace(meta.MIMEType),
		OriginalName: strings.TrimSpace(meta.OriginalName),
		SizeBytes:    meta.SizeBytes,
		Width:        meta.Width,
		Height:       meta.Height,
		PageCount:    meta.PageCount,
		SourcePath:   strings.TrimSpace(sourcePath),
	}
	manifest.Assets = append(manifest.Assets, entry)
	sort.Slice(manifest.Assets, func(i, j int) bool {
		return strings.ToLower(manifest.Assets[i].Name) < strings.ToLower(manifest.Assets[j].Name)
	})
	if err := s.writeSessionManifest(manifest); err != nil {
		return SessionAssetEntry{}, err
	}
	return entry, nil
}

func (s *Store) ListSessionAssets(sessionID uint64) ([]SessionAssetEntry, error) {
	manifest, err := s.readSessionManifest(sessionID)
	if err != nil {
		return nil, err
	}
	if len(manifest.Assets) == 0 {
		return nil, nil
	}
	out := make([]SessionAssetEntry, 0, len(manifest.Assets))
	for _, item := range manifest.Assets {
		if item.Hidden {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (s *Store) GetSessionAssetByName(sessionID uint64, name string) (SessionAssetEntry, error) {
	manifest, err := s.readSessionManifest(sessionID)
	if err != nil {
		return SessionAssetEntry{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return SessionAssetEntry{}, fmt.Errorf("media: asset name is empty")
	}
	for _, item := range manifest.Assets {
		if strings.EqualFold(strings.TrimSpace(item.Name), name) {
			return item, nil
		}
	}
	return SessionAssetEntry{}, fmt.Errorf("media: asset %q not found in session %d", name, sessionID)
}

func (s *Store) RemoveSessionAsset(sessionID uint64, name string) error {
	if s == nil {
		return fmt.Errorf("media: store is nil")
	}
	manifest, err := s.readSessionManifest(sessionID)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("media: asset name is empty")
	}
	next := make([]SessionAssetEntry, 0, len(manifest.Assets))
	removedAssetID := ""
	removed := false
	for _, item := range manifest.Assets {
		if strings.EqualFold(strings.TrimSpace(item.Name), name) {
			removed = true
			removedAssetID = strings.TrimSpace(item.AssetID)
			continue
		}
		next = append(next, item)
	}
	if !removed {
		return fmt.Errorf("media: asset %q not found in session %d", name, sessionID)
	}
	manifest.Assets = next
	if err := s.writeSessionManifest(manifest); err != nil {
		return err
	}
	return s.deleteBlobIfUnreferenced(removedAssetID)
}

func (s *Store) DeleteSessionAssets(sessionIDs []uint64) error {
	if s == nil || len(sessionIDs) == 0 {
		return nil
	}
	removedAssetIDs := make(map[string]struct{})
	for _, sessionID := range sessionIDs {
		if sessionID == 0 {
			continue
		}
		manifest, err := s.readSessionManifest(sessionID)
		if err != nil {
			return err
		}
		for _, item := range manifest.Assets {
			if id := strings.TrimSpace(item.AssetID); id != "" {
				removedAssetIDs[id] = struct{}{}
			}
		}
		if err := os.Remove(s.sessionManifestPath(sessionID)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	referenced, err := s.collectReferencedAssetIDs()
	if err != nil {
		return err
	}
	for assetID := range removedAssetIDs {
		if _, ok := referenced[assetID]; ok {
			continue
		}
		if err := s.deleteAssetFiles(assetID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) assetPath(id string) string {
	return filepath.Join(s.root, id)
}

func (s *Store) metaPath(id string) string {
	return filepath.Join(s.root, id+".json")
}

func (s *Store) sessionManifestDir() string {
	return filepath.Join(s.root, "sessions")
}

func (s *Store) sessionManifestPath(sessionID uint64) string {
	return filepath.Join(s.sessionManifestDir(), fmt.Sprintf("%d.json", sessionID))
}

func (s *Store) readSessionManifest(sessionID uint64) (sessionAssetManifest, error) {
	if s == nil {
		return sessionAssetManifest{}, fmt.Errorf("media: store is nil")
	}
	if sessionID == 0 {
		return sessionAssetManifest{}, fmt.Errorf("media: session id is empty")
	}
	manifest := sessionAssetManifest{SessionID: sessionID}
	path := s.sessionManifestPath(sessionID)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return manifest, nil
		}
		return sessionAssetManifest{}, err
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return sessionAssetManifest{}, err
	}
	if manifest.SessionID == 0 {
		manifest.SessionID = sessionID
	}
	sort.Slice(manifest.Assets, func(i, j int) bool {
		return strings.ToLower(manifest.Assets[i].Name) < strings.ToLower(manifest.Assets[j].Name)
	})
	return manifest, nil
}

func (s *Store) writeSessionManifest(manifest sessionAssetManifest) error {
	if s == nil {
		return fmt.Errorf("media: store is nil")
	}
	if manifest.SessionID == 0 {
		return fmt.Errorf("media: session id is empty")
	}
	if len(manifest.Assets) == 0 {
		if err := os.Remove(s.sessionManifestPath(manifest.SessionID)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := s.Ensure(); err != nil {
		return err
	}
	return writeMetaFile(s.sessionManifestPath(manifest.SessionID), manifest)
}

func (s *Store) collectReferencedAssetIDs() (map[string]struct{}, error) {
	out := make(map[string]struct{})
	if s == nil {
		return out, fmt.Errorf("media: store is nil")
	}
	entries, err := os.ReadDir(s.sessionManifestDir())
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.sessionManifestDir(), entry.Name()))
		if err != nil {
			return nil, err
		}
		var manifest sessionAssetManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, err
		}
		for _, item := range manifest.Assets {
			if id := strings.TrimSpace(item.AssetID); id != "" {
				out[id] = struct{}{}
			}
		}
	}
	return out, nil
}

func (s *Store) deleteBlobIfUnreferenced(assetID string) error {
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return nil
	}
	referenced, err := s.collectReferencedAssetIDs()
	if err != nil {
		return err
	}
	if _, ok := referenced[assetID]; ok {
		return nil
	}
	return s.deleteAssetFiles(assetID)
}

func (s *Store) deleteAssetFiles(assetID string) error {
	if err := os.Remove(s.assetPath(assetID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(s.metaPath(assetID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func assetKindFromMeta(meta AssetMeta) string {
	mimeType := strings.ToLower(strings.TrimSpace(meta.MIMEType))
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return "image"
	case IsPDFMIMEType(mimeType):
		return "pdf"
	default:
		return "file"
	}
}

func nextHiddenSessionAssetName(entries []SessionAssetEntry, meta AssetMeta) string {
	base := strings.TrimSpace(meta.OriginalName)
	if base == "" {
		base = strings.TrimSpace(meta.ID)
	}
	base = strings.ReplaceAll(base, " ", "-")
	base = strings.ReplaceAll(base, string(filepath.Separator), "-")
	base = strings.ReplaceAll(base, "/", "-")
	base = strings.ReplaceAll(base, "\\", "-")
	if base == "" {
		base = "attachment"
	}
	prefix := "@attachment-" + base
	name := prefix
	index := 2
	for hiddenSessionAssetNameExists(entries, name) {
		name = fmt.Sprintf("%s-%d", prefix, index)
		index++
	}
	return name
}

func hiddenSessionAssetNameExists(entries []SessionAssetEntry, name string) bool {
	for _, entry := range entries {
		if strings.EqualFold(strings.TrimSpace(entry.Name), strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

func writeMetaFile(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
