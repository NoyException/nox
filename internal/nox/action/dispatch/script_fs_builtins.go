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

type starlarkFSSearchMatch struct {
	Path   string
	Line   int
	Text   string
	Before []starlarkFSLine
	After  []starlarkFSLine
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

func (s *scriptExecutor) builtinFSGlob(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern string
	if err := starlark.UnpackArgs("fs.glob", args, kwargs, "pattern", &pattern); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.glob"); err != nil {
		return nil, err
	}
	matches, err := s.glob(pattern)
	if err != nil {
		return nil, err
	}
	values := make([]starlark.Value, 0, len(matches))
	for _, item := range matches {
		values = append(values, starlark.String(item))
	}
	return starlark.NewList(values), nil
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
	if err := s.consumeLibraryQuota("fs", "fs.list"); err != nil {
		return nil, err
	}
	entries, err := s.listPaths(rawPath, recurse, filenameVal, excludesVal, limit)
	if err != nil {
		return nil, err
	}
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
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinFSSearch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawPath string
	recurse := true
	maxMatches := starlarkFSSearchMaxMatches
	before := 0
	after := 0
	var contentVal starlark.Value = starlark.None
	var filenameVal starlark.Value = starlark.None
	var excludesVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.search", args, kwargs,
		"path", &rawPath,
		"content?", &contentVal,
		"filename?", &filenameVal,
		"recurse?", &recurse,
		"excludes?", &excludesVal,
		"max_matches?", &maxMatches,
		"before?", &before,
		"after?", &after,
	); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.search"); err != nil {
		return nil, err
	}
	matches, err := s.searchPaths(rawPath, contentVal, filenameVal, recurse, excludesVal, maxMatches, before, after)
	if err != nil {
		return nil, err
	}
	values := make([]starlark.Value, 0, len(matches))
	for _, match := range matches {
		item := starlark.NewDict(5)
		if err := item.SetKey(starlark.String("path"), starlark.String(match.Path)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("line"), starlark.MakeInt(match.Line)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("text"), starlark.String(match.Text)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("before"), starlarkLineSliceValue(match.Before)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("after"), starlarkLineSliceValue(match.After)); err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinFSReadLines(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var startLineVal starlark.Value = starlark.None
	var endLineVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.read_lines", args, kwargs, "path", &filePath, "start_line?", &startLineVal, "end_line?", &endLineVal); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.read_lines"); err != nil {
		return nil, err
	}
	startLine, err := starlarkOptionalIntValue(startLineVal)
	if err != nil {
		return nil, fmt.Errorf("fs.read_lines: invalid start_line: %w", err)
	}
	endLine, err := starlarkOptionalIntValue(endLineVal)
	if err != nil {
		return nil, fmt.Errorf("fs.read_lines: invalid end_line: %w", err)
	}
	lines, err := s.readLinesSelection(filePath, startLine, endLine)
	if err != nil {
		return nil, err
	}
	return starlarkLineSliceValue(lines), nil
}

func (s *scriptExecutor) builtinFSExists(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	if err := starlark.UnpackArgs("fs.exists", args, kwargs, "path", &filePath); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.exists"); err != nil {
		return nil, err
	}
	abs, err := s.resolveReadPath(filePath)
	if err != nil {
		return nil, err
	}
	_, statErr := os.Stat(abs)
	if statErr == nil {
		return starlark.Bool(true), nil
	}
	if os.IsNotExist(statErr) {
		return starlark.Bool(false), nil
	}
	return nil, statErr
}

func (s *scriptExecutor) builtinFSPin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := s.consumeLibraryQuota("fs", "fs.pin"); err != nil {
		return nil, err
	}
	return s.queueFilesystemAction("fs.pin", "pin", args, kwargs)
}
