package dispatch

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/pathutil"
	"go.starlark.net/starlark"
)

func (s *scriptExecutor) readText(filePath string) (string, error) {
	abs, err := s.resolveReadPath(filePath)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	decoded, err := tool.DecodeTextBytes(data)
	if err != nil {
		return "", err
	}
	return decoded.Text, nil
}

func (s *scriptExecutor) readDecodedLines(filePath string) ([]starlarkFSLine, error) {
	text, err := s.readText(filePath)
	if err != nil {
		return nil, err
	}
	return starlarkTextToLines(text), nil
}

func (s *scriptExecutor) resolveReadPath(raw string) (string, error) {
	root := strings.TrimSpace(s.projectRoot())
	if root == "" {
		return "", fmt.Errorf("project root is not configured")
	}
	target := raw
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, filepath.FromSlash(raw))
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes project root: %s", raw)
	}
	return target, nil
}

func (s *scriptExecutor) glob(pattern string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be >= 1")
	}
	root := filepath.Clean(s.projectRoot())
	if strings.Contains(pattern, "**") {
		return s.globDoublestar(root, pattern, limit)
	}
	absPattern, err := s.resolveReadPath(pattern)
	if err != nil {
		return nil, err
	}
	matches, err := filepath.Glob(absPattern)
	if err != nil {
		return nil, err
	}
	rel := relativeSorted(root, matches)
	if len(rel) > limit {
		rel = rel[:limit]
	}
	return rel, nil
}

func (s *scriptExecutor) globDoublestar(root, pattern string, limit int) ([]string, error) {
	re, err := doublestarPatternToRegexp(filepath.ToSlash(filepath.Clean(pattern)))
	if err != nil {
		return nil, err
	}
	var matches []string
	err = filepath.WalkDir(root, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if re.MatchString(rel) {
			matches = append(matches, rel)
			if len(matches) >= limit {
				return io.EOF
			}
		}
		return nil
	})
	if err != nil && err != io.EOF {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

func starlarkTextToLines(text string) []starlarkFSLine {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	parts := strings.Split(normalized, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	lines := make([]starlarkFSLine, 0, len(parts))
	for i, part := range parts {
		lines = append(lines, starlarkFSLine{Line: i + 1, Text: part})
	}
	return lines
}

func starlarkShouldSkipRelPath(rel string, excludes []string) bool {
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	if rel == "" {
		return false
	}
	for _, exclude := range excludes {
		if rel == exclude || strings.HasPrefix(rel, exclude+"/") {
			return true
		}
	}
	return false
}

func starlarkShouldSkipDir(baseName, rel string, excludes []string) bool {
	if _, ignored := starlarkFSIgnoredDirNames[baseName]; ignored {
		return true
	}
	return starlarkShouldSkipRelPath(rel, excludes)
}

func (s *scriptExecutor) listPaths(rawPath string, recurse bool, filenameVal, excludesVal starlark.Value, limit int) ([]starlarkFSListEntry, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("fs.list: limit must be > 0")
	}
	if limit > starlarkFSListMaxEntries {
		limit = starlarkFSListMaxEntries
	}
	target, err := s.resolveReadPath(rawPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	excludes, err := starlarkExcludesFromValue(excludesVal)
	if err != nil {
		return nil, fmt.Errorf("fs.list: %w", err)
	}
	filenameMatchers, err := starlarkMatchersFromValue(filenameVal)
	if err != nil {
		return nil, fmt.Errorf("fs.list: invalid filename: %w", err)
	}
	root := s.projectRoot()
	if !info.IsDir() {
		rel := pathutil.WorkspaceRelativePath(root, target)
		if starlarkShouldSkipRelPath(rel, excludes) || !starlarkAnyMatcherMatches(filepath.Base(rel), filenameMatchers) {
			return nil, nil
		}
		return []starlarkFSListEntry{{Path: rel, Kind: "file", Size: info.Size(), Ext: filepath.Ext(rel)}}, nil
	}
	var entries []starlarkFSListEntry
	err = filepath.WalkDir(target, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == target {
			return nil
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if starlarkShouldSkipDir(d.Name(), rel, excludes) {
				return filepath.SkipDir
			}
		} else if starlarkShouldSkipRelPath(rel, excludes) {
			return nil
		}
		if !starlarkAnyMatcherMatches(d.Name(), filenameMatchers) {
			return nil
		}
		size := int64(-1)
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				size = info.Size()
			}
		}
		kind := "file"
		ext := filepath.Ext(rel)
		if d.IsDir() {
			kind = "dir"
			ext = ""
		}
		entries = append(entries, starlarkFSListEntry{Path: rel, Kind: kind, Size: size, Ext: ext})
		if len(entries) >= limit {
			return io.EOF
		}
		if d.IsDir() && !recurse {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil && err != io.EOF {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func (s *scriptExecutor) readLinesSelection(filePath string, startLine, endLine *int) ([]starlarkFSLine, error) {
	lines, err := s.readDecodedLines(filePath)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, nil
	}
	firstLine := 1
	lastLine := len(lines)
	if startLine != nil {
		firstLine = *startLine
	}
	if endLine != nil {
		lastLine = *endLine
	}
	if lastLine < firstLine {
		return nil, fmt.Errorf("fs.read_lines: end_line must be >= start_line")
	}
	if firstLine > len(lines) {
		return nil, nil
	}
	if lastLine > len(lines) {
		lastLine = len(lines)
	}
	if lastLine-firstLine+1 > starlarkFSReadLinesMaxLines {
		lastLine = firstLine + starlarkFSReadLinesMaxLines - 1
		if lastLine > len(lines) {
			lastLine = len(lines)
		}
	}
	startIdx := firstLine - 1
	return append([]starlarkFSLine(nil), lines[startIdx:lastLine]...), nil
}

func (s *scriptExecutor) searchPaths(rawPath string, contentVal, filenameVal starlark.Value, recurse bool, excludesVal starlark.Value, maxMatches, before, after int) ([]starlarkFSSearchMatch, error) {
	if maxMatches <= 0 {
		return nil, fmt.Errorf("fs.search: max_matches must be > 0")
	}
	if maxMatches > starlarkFSSearchMaxMatches {
		maxMatches = starlarkFSSearchMaxMatches
	}
	if before < 0 || after < 0 {
		return nil, fmt.Errorf("fs.search: before and after must be >= 0")
	}
	if before > starlarkFSSearchMaxContextLines {
		before = starlarkFSSearchMaxContextLines
	}
	if after > starlarkFSSearchMaxContextLines {
		after = starlarkFSSearchMaxContextLines
	}
	contentMatchers, err := starlarkMatchersFromValue(contentVal)
	if err != nil {
		return nil, fmt.Errorf("fs.search: invalid content: %w", err)
	}
	if len(contentMatchers) == 0 {
		return nil, fmt.Errorf("fs.search: content is required")
	}
	filenameMatchers, err := starlarkMatchersFromValue(filenameVal)
	if err != nil {
		return nil, fmt.Errorf("fs.search: invalid filename: %w", err)
	}
	excludes, err := starlarkExcludesFromValue(excludesVal)
	if err != nil {
		return nil, fmt.Errorf("fs.search: %w", err)
	}
	target, err := s.resolveReadPath(rawPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	root := s.projectRoot()
	var matches []starlarkFSSearchMatch
	addMatches := func(absPath string, info os.FileInfo) error {
		if info.IsDir() {
			return nil
		}
		if info.Size() > starlarkFSSearchMaxFileSizeBytes {
			return nil
		}
		rel := pathutil.WorkspaceRelativePath(root, absPath)
		if starlarkShouldSkipRelPath(rel, excludes) {
			return nil
		}
		if !starlarkAnyMatcherMatches(filepath.Base(rel), filenameMatchers) {
			return nil
		}
		lines, err := s.readDecodedLines(rel)
		if err != nil {
			return nil
		}
		for idx, line := range lines {
			if !starlarkAnyMatcherMatches(line.Text, contentMatchers) {
				continue
			}
			match := starlarkFSSearchMatch{Path: rel, Line: line.Line, Text: line.Text}
			if before > 0 {
				start := idx - before
				if start < 0 {
					start = 0
				}
				match.Before = append([]starlarkFSLine(nil), lines[start:idx]...)
			}
			if after > 0 {
				end := idx + 1 + after
				if end > len(lines) {
					end = len(lines)
				}
				match.After = append([]starlarkFSLine(nil), lines[idx+1:end]...)
			}
			matches = append(matches, match)
			if len(matches) >= maxMatches {
				return io.EOF
			}
		}
		return nil
	}
	if !info.IsDir() {
		if err := addMatches(target, info); err != nil && err != io.EOF {
			return nil, err
		}
		return matches, nil
	}
	err = filepath.Walk(target, func(current string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == target {
			return nil
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			if !recurse {
				return filepath.SkipDir
			}
			if starlarkShouldSkipDir(info.Name(), rel, excludes) {
				return filepath.SkipDir
			}
			return nil
		}
		return addMatches(current, info)
	})
	if err != nil && err != io.EOF {
		return nil, err
	}
	return matches, nil
}

func starlarkAnyMatcherMatches(text string, matchers []*starlarkStringMatcher) bool {
	if len(matchers) == 0 {
		return true
	}
	for _, matcher := range matchers {
		if matcher != nil && matcher.Match(text) {
			return true
		}
	}
	return false
}

func relativeSorted(root string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, item := range paths {
		rel, err := filepath.Rel(root, item)
		if err != nil {
			continue
		}
		out = append(out, filepath.ToSlash(rel))
	}
	sort.Strings(out)
	return out
}

func doublestarPatternToRegexp(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if ch == '*' {
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				b.WriteString(".*")
				i++
				continue
			}
			b.WriteString("[^/]*")
			continue
		}
		if ch == '?' {
			b.WriteString("[^/]")
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(ch)))
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}
