package dispatch

import (
	"fmt"
	"os"

	"go.starlark.net/starlark"
)

type starlarkFSListEntry struct {
	Path string
	Kind string
	Size int64
	Ext  string
}

type starlarkFSLine struct {
	Line int
	Text string
}

type starlarkFSSearchResult struct {
	Path  string
	Lines []int
}

func starlarkLineSliceValue(lines []starlarkFSLine) starlark.Value {
	values := make([]starlark.Value, 0, len(lines))
	for _, line := range lines {
		item := starlark.NewDict(2)
		_ = item.SetKey(starlark.String("line"), starlark.MakeInt(line.Line))
		_ = item.SetKey(starlark.String("text"), starlark.String(line.Text))
		values = append(values, item)
	}
	return starlark.NewList(values)
}

func starlarkSearchContextValue(matches []starlarkFSSearchContextMatch) (starlark.Value, error) {
	values := make([]starlark.Value, 0, len(matches))
	for _, match := range matches {
		contextValues := make([]starlark.Value, 0, len(match.Context))
		for _, line := range match.Context {
			contextValues = append(contextValues, starlark.Tuple{
				starlark.MakeInt(line.Line),
				starlark.String(line.Text),
			})
		}
		values = append(values, starlark.Tuple{
			starlark.MakeInt(match.Line),
			starlark.NewList(contextValues),
		})
	}
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinFSGlob(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern string
	limit := starlarkFSGlobMaxEntries
	if err := starlark.UnpackArgs("fs.glob", args, kwargs, "pattern", &pattern, "limit", &limit); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.glob"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	matches, err := s.glob(pattern, limit)
	values := make([]starlark.Value, 0, len(matches))
	for _, item := range matches {
		values = append(values, starlark.String(item))
	}
	return starlarkValueAndErr(starlark.NewList(values), wrapStarlarkMethodError("fs.glob", err))
}

func (s *scriptExecutor) builtinFSList(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawPath string
	recurse := false
	limit := starlarkFSListMaxEntries
	var filenameVal starlark.Value = starlark.None
	var excludesVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.list", args, kwargs, "path", &rawPath, "recurse?", &recurse, "filename?", &filenameVal, "excludes?", &excludesVal, "limit?", &limit); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.list"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	entries, err := s.listPaths(rawPath, recurse, filenameVal, excludesVal, limit)
	values := make([]starlark.Value, 0, len(entries))
	for _, entry := range entries {
		item := starlark.NewDict(4)
		if err := item.SetKey(starlark.String("path"), starlark.String(entry.Path)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("kind"), starlark.String(entry.Kind)); err != nil {
			return nil, err
		}
		if entry.Size >= 0 {
			if err := item.SetKey(starlark.String("size"), starlark.MakeInt64(entry.Size)); err != nil {
				return nil, err
			}
		} else if err := item.SetKey(starlark.String("size"), starlark.None); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("ext"), starlark.String(entry.Ext)); err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	return starlarkValueAndErr(starlark.NewList(values), wrapStarlarkMethodError("fs.list", err))
}

func (s *scriptExecutor) builtinFSSearch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawPath string
	recurse := true
	maxMatchedFiles := starlarkFSSearchMaxMatchedFiles
	var contentVal starlark.Value = starlark.None
	var filenameVal starlark.Value = starlark.None
	var excludesVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.search", args, kwargs,
		"path", &rawPath,
		"content?", &contentVal,
		"filename?", &filenameVal,
		"recurse?", &recurse,
		"excludes?", &excludesVal,
		"max_matched_files?", &maxMatchedFiles,
	); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.search"); err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	results, err := s.searchPaths(rawPath, contentVal, filenameVal, recurse, excludesVal, maxMatchedFiles)
	value := starlark.NewDict(len(results))
	for _, result := range results {
		lineValues := make([]starlark.Value, 0, len(result.Lines))
		for _, line := range result.Lines {
			lineValues = append(lineValues, starlark.MakeInt(line))
		}
		if err := value.SetKey(starlark.String(result.Path), starlark.NewList(lineValues)); err != nil {
			return nil, err
		}
	}
	return starlarkValueAndErr(value, wrapStarlarkMethodError("fs.search", err))
}

func (s *scriptExecutor) builtinFSReadLines(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var startLineVal starlark.Value = starlark.None
	var endLineVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.read_lines", args, kwargs, "path", &filePath, "start_line?", &startLineVal, "end_line?", &endLineVal); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.read_lines"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	startLine, err := starlarkOptionalIntValue(startLineVal)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), fmt.Errorf("fs.read_lines: invalid start_line: %w", err))
	}
	endLine, err := starlarkOptionalIntValue(endLineVal)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), fmt.Errorf("fs.read_lines: invalid end_line: %w", err))
	}
	lines, err := s.readLinesSelection(filePath, startLine, endLine)
	return starlarkValueAndErr(starlarkLineSliceValue(lines), wrapStarlarkMethodError("fs.read_lines", err))
}

func (s *scriptExecutor) builtinFSSearchContext(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var contentVal starlark.Value
	before := 0
	after := 0
	if err := starlark.UnpackArgs("fs.search_context", args, kwargs, "path", &filePath, "content", &contentVal, "before", &before, "after", &after); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.search_context"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	matches, err := s.searchContext(filePath, contentVal, before, after)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), wrapStarlarkMethodError("fs.search_context", err))
	}
	value, valueErr := starlarkSearchContextValue(matches)
	if valueErr != nil {
		return nil, valueErr
	}
	return starlarkValueAndErr(value, nil)
}

func (s *scriptExecutor) builtinFSExists(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	if err := starlark.UnpackArgs("fs.exists", args, kwargs, "path", &filePath); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.exists"); err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	abs, err := s.resolveReadPath(filePath)
	if err != nil {
		return starlarkValueAndErr(starlark.Bool(false), wrapStarlarkMethodError("fs.exists", err))
	}
	_, statErr := os.Stat(abs)
	if statErr == nil {
		return starlarkValueAndErr(starlark.Bool(true), nil)
	}
	if os.IsNotExist(statErr) {
		return starlarkValueAndErr(starlark.Bool(false), nil)
	}
	return starlarkValueAndErr(starlark.Bool(false), wrapStarlarkMethodError("fs.exists", statErr))
}
