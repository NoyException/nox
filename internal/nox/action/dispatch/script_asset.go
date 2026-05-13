package dispatch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/media"
	"go.starlark.net/starlark"
)

func (s *scriptExecutor) assetModule() starlark.StringDict {
	return starlark.StringDict{
		"import_image": starlark.NewBuiltin("asset.import_image", s.builtinAssetImportImage),
		"import_pdf":   starlark.NewBuiltin("asset.import_pdf", s.builtinAssetImportPDF),
		"list":         starlark.NewBuiltin("asset.list", s.builtinAssetList),
		"remove":       starlark.NewBuiltin("asset.remove", s.builtinAssetRemove),
	}
}

func (s *scriptExecutor) builtinAssetImportImage(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	entry, err := s.importAssetByPath("asset.import_image", args, kwargs)
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	mimeType := strings.ToLower(strings.TrimSpace(entry.MIMEType))
	if !strings.HasPrefix(mimeType, "image/") {
		return starlarkValueAndErr(starlark.NewDict(0), fmt.Errorf("asset.import_image: %q is not an image (detected MIME %q)", entry.OriginalName, entry.MIMEType))
	}
	value, err := starlarkSessionAssetValue(entry)
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	return starlarkValueAndErr(value, nil)
}

func (s *scriptExecutor) builtinAssetImportPDF(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	entry, err := s.importAssetByPath("asset.import_pdf", args, kwargs)
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	if !media.IsPDFMIMEType(entry.MIMEType) {
		return starlarkValueAndErr(starlark.NewDict(0), fmt.Errorf("asset.import_pdf: %q is not a PDF (detected MIME %q)", entry.OriginalName, entry.MIMEType))
	}
	value, err := starlarkSessionAssetValue(entry)
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	return starlarkValueAndErr(value, nil)
}

func (s *scriptExecutor) builtinAssetList(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if err := s.requireMethodPermission("asset.list"); err != nil {
		return nil, err
	}
	store := s.mediaStore()
	if store == nil {
		return starlark.NewList(nil), nil
	}
	entries, err := store.ListSessionAssets(s.scriptSessionID())
	if err != nil {
		return nil, err
	}
	values := make([]starlark.Value, 0, len(entries))
	for _, entry := range entries {
		value, err := starlarkSessionAssetValue(entry)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinAssetRemove(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackArgs("asset.remove", args, kwargs, "name", &name); err != nil {
		return nil, err
	}
	if err := s.requireMethodPermission("asset.remove"); err != nil {
		return starlarkErrOnly(err)
	}
	store := s.mediaStore()
	if store == nil {
		return starlarkErrOnly(fmt.Errorf("asset.remove: media store is not configured"))
	}
	if err := store.RemoveSessionAsset(s.scriptSessionID(), name); err != nil {
		return starlarkErrOnly(wrapStarlarkMethodError("asset.remove", err))
	}
	return starlarkErrOnly(nil)
}

func (s *scriptExecutor) importAssetByPath(method string, args starlark.Tuple, kwargs []starlark.Tuple) (media.SessionAssetEntry, error) {
	var rawPath string
	var name string
	if err := starlark.UnpackArgs(method, args, kwargs, "path", &rawPath, "name", &name); err != nil {
		return media.SessionAssetEntry{}, err
	}
	if err := s.consumeMethodQuota(method); err != nil {
		return media.SessionAssetEntry{}, err
	}
	store := s.mediaStore()
	if store == nil {
		return media.SessionAssetEntry{}, fmt.Errorf("%s: media store is not configured", method)
	}
	abs, err := s.resolveReadPath(rawPath)
	if err != nil {
		return media.SessionAssetEntry{}, wrapStarlarkMethodError(method, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return media.SessionAssetEntry{}, wrapStarlarkMethodError(method, err)
	}
	meta, err := store.ImportBytes(filepath.Base(abs), data)
	if err != nil {
		return media.SessionAssetEntry{}, wrapStarlarkMethodError(method, err)
	}
	entry, err := store.RegisterSessionAsset(s.scriptSessionID(), name, meta, rawPath)
	if err != nil {
		return media.SessionAssetEntry{}, wrapStarlarkMethodError(method, err)
	}
	return entry, nil
}

func starlarkSessionAssetValue(entry media.SessionAssetEntry) (starlark.Value, error) {
	item := starlark.NewDict(7)
	if err := item.SetKey(starlark.String("name"), starlark.String(strings.TrimSpace(entry.Name))); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("kind"), starlark.String(strings.TrimSpace(entry.Kind))); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("mime_type"), starlark.String(strings.TrimSpace(entry.MIMEType))); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("original_name"), starlark.String(strings.TrimSpace(entry.OriginalName))); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("size_bytes"), starlark.MakeInt64(entry.SizeBytes)); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("width"), starlark.MakeInt(entry.Width)); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("height"), starlark.MakeInt(entry.Height)); err != nil {
		return nil, err
	}
	if err := item.SetKey(starlark.String("page_count"), starlark.MakeInt(entry.PageCount)); err != nil {
		return nil, err
	}
	return item, nil
}

func (s *scriptExecutor) mediaStore() *media.Store {
	if s == nil || s.engine == nil || s.engine.rt == nil {
		return nil
	}
	return s.engine.rt.MediaStore()
}

func (s *scriptExecutor) scriptSessionID() uint64 {
	if s == nil {
		return 0
	}
	return uint64(s.inv.SessionID)
}

func (s *scriptExecutor) appendPart(part content.Part) {
	if !content.HasUsableParts([]content.Part{part}) {
		return
	}
	s.parts = append(s.parts, part)
}

func (s *scriptExecutor) nonTextParts() []content.Part {
	if len(s.parts) == 0 {
		return nil
	}
	out := make([]content.Part, 0, len(s.parts))
	for _, part := range s.parts {
		if part.Type == content.PartTypeImage || part.Type == content.PartTypeFile {
			out = append(out, part)
		}
	}
	return out
}

func (s *scriptExecutor) outputMap() map[string]any {
	out := map[string]any{
		"language": "starlark",
		"logs":     s.logsOutput(),
	}
	if content.HasUsableParts(s.parts) {
		out["parts"] = content.CloneParts(s.parts)
	}
	return out
}
