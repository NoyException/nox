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

type starlarkFSReadRange struct {
	StartLine int
	EndLine   int
}

type starlarkFSReadChunk struct {
	StartLine int
	EndLine   int
	Lines     []starlarkFSLine
}

type starlarkFSMatchContextMatch struct {
	MatchLine int
	Chunk     starlarkFSReadChunk
}

func starlarkFSInfoValue(entry starlarkFSListEntry) (starlark.Value, error) {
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
	return item, nil
}

func starlarkLineTupleSliceValue(lines []starlarkFSLine) starlark.Value {
	values := make([]starlark.Value, 0, len(lines))
	for _, line := range lines {
		values = append(values, starlark.Tuple{
			starlark.MakeInt(line.Line),
			starlark.String(line.Text),
		})
	}
	return starlark.NewList(values)
}

func starlarkReadChunkSliceValue(chunks []starlarkFSReadChunk) (starlark.Value, error) {
	values := make([]starlark.Value, 0, len(chunks))
	for _, chunk := range chunks {
		item := starlark.NewDict(3)
		if err := item.SetKey(starlark.String("start_line"), starlark.MakeInt(chunk.StartLine)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("end_line"), starlark.MakeInt(chunk.EndLine)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("lines"), starlarkLineTupleSliceValue(chunk.Lines)); err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	return starlark.NewList(values), nil
}

func starlarkMatchContextSliceValue(matches []starlarkFSMatchContextMatch) (starlark.Value, error) {
	values := make([]starlark.Value, 0, len(matches))
	for _, match := range matches {
		item := starlark.NewDict(4)
		if err := item.SetKey(starlark.String("match_line"), starlark.MakeInt(match.MatchLine)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("start_line"), starlark.MakeInt(match.Chunk.StartLine)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("end_line"), starlark.MakeInt(match.Chunk.EndLine)); err != nil {
			return nil, err
		}
		if err := item.SetKey(starlark.String("lines"), starlarkLineTupleSliceValue(match.Chunk.Lines)); err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinFSFind(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawPath string
	recurse := false
	limit := starlarkFSListMaxEntries
	var filenameVal starlark.Value = starlark.None
	var excludesVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.find", args, kwargs, "path", &rawPath, "recurse?", &recurse, "filename?", &filenameVal, "excludes?", &excludesVal, "limit?", &limit); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.find"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	entries, err := s.findPaths(rawPath, recurse, filenameVal, excludesVal, limit)
	values := make([]starlark.Value, 0, len(entries))
	for _, entry := range entries {
		item, valueErr := starlarkFSInfoValue(entry)
		if valueErr != nil {
			return nil, valueErr
		}
		values = append(values, item)
	}
	return starlarkValueAndErr(starlark.NewList(values), wrapStarlarkMethodError("fs.find", err))
}

func (s *scriptExecutor) builtinFSStat(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	if err := starlark.UnpackArgs("fs.stat", args, kwargs, "path", &filePath); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.stat"); err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	info, err := s.statPath(filePath)
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), wrapStarlarkMethodError("fs.stat", err))
	}
	value, valueErr := starlarkFSInfoValue(info)
	if valueErr != nil {
		return nil, valueErr
	}
	return starlarkValueAndErr(value, nil)
}

func (s *scriptExecutor) builtinFSGrep(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawPath string
	recurse := true
	maxMatchedFiles := starlarkFSSearchMaxMatchedFiles
	var contentVal starlark.Value = starlark.None
	var filenameVal starlark.Value = starlark.None
	var excludesVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("fs.grep", args, kwargs,
		"path", &rawPath,
		"content", &contentVal,
		"filename?", &filenameVal,
		"recurse?", &recurse,
		"excludes?", &excludesVal,
		"max_matched_files?", &maxMatchedFiles,
	); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.grep"); err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	results, err := s.grepPaths(rawPath, contentVal, filenameVal, recurse, excludesVal, maxMatchedFiles)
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
	return starlarkValueAndErr(value, wrapStarlarkMethodError("fs.grep", err))
}

func (s *scriptExecutor) builtinFSRead(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var rangesVal starlark.Value
	if err := starlark.UnpackArgs("fs.read", args, kwargs, "path", &filePath, "ranges", &rangesVal); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.read"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	ranges, err := starlarkReadRangesFromValue(rangesVal)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), fmt.Errorf("fs.read: invalid ranges: %w", err))
	}
	chunks, err := s.readPathRanges(filePath, ranges)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), wrapStarlarkMethodError("fs.read", err))
	}
	value, valueErr := starlarkReadChunkSliceValue(chunks)
	if valueErr != nil {
		return nil, valueErr
	}
	return starlarkValueAndErr(value, nil)
}

func (s *scriptExecutor) builtinFSMatchContext(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var contentVal starlark.Value
	before := 3
	after := 3
	maxMatches := 20
	if err := starlark.UnpackArgs("fs.match_context", args, kwargs, "path", &filePath, "content", &contentVal, "before?", &before, "after?", &after, "max_matches?", &maxMatches); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("fs.match_context"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	matches, err := s.matchContext(filePath, contentVal, before, after, maxMatches)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), wrapStarlarkMethodError("fs.match_context", err))
	}
	value, valueErr := starlarkMatchContextSliceValue(matches)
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
