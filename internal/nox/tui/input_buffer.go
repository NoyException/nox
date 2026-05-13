package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/nox/internal/nox/content"
)

const (
	largePasteThreshold = 500
	pastePlaceholderFmt = "[Pasted %d runes]"
	filePlaceholderFmt  = "[Attached %s]"
)

type inputSegmentKind uint8

const (
	inputSegmentKindPlain inputSegmentKind = iota
	inputSegmentKindPastePlaceholder
	inputSegmentKindAttachmentPlaceholder
)

type inputSegment struct {
	text        string
	rawText     string
	placeholder bool
	kind        inputSegmentKind
}

func (s inputSegment) visibleText() string {
	return s.text
}

func (s inputSegment) submitText() string {
	if s.placeholder {
		return s.rawText
	}
	return s.text
}

func (s inputSegment) visibleLen() int {
	return utf8.RuneCountInString(s.text)
}

type inputBuffer struct {
	segments []inputSegment
	cursor   int
}

type inputPlaceholderSpan struct {
	start int
	end   int
}

type inputRenderSegment struct {
	text        string
	placeholder bool
}

type attachmentImportFunc func(path string) (content.Part, string, error)

type attachmentImportError struct {
	path string
	err  error
}

func (e *attachmentImportError) Error() string {
	if e == nil || e.err == nil {
		return "attachment import failed"
	}
	return e.err.Error()
}

func (e *attachmentImportError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func (e *attachmentImportError) Path() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.path)
}

func newInputBuffer() *inputBuffer {
	return &inputBuffer{}
}

func (b *inputBuffer) Len() int {
	if b == nil {
		return 0
	}
	total := 0
	for _, seg := range b.segments {
		total += seg.visibleLen()
	}
	return total
}

func (b *inputBuffer) VisibleText() string {
	if b == nil || len(b.segments) == 0 {
		return ""
	}
	var out strings.Builder
	for _, seg := range b.segments {
		out.WriteString(seg.visibleText())
	}
	return out.String()
}

func (b *inputBuffer) SubmitText() string {
	if b == nil || len(b.segments) == 0 {
		return ""
	}
	var out strings.Builder
	for _, seg := range b.segments {
		out.WriteString(seg.submitText())
	}
	return out.String()
}

func (b *inputBuffer) Clear() {
	if b == nil {
		return
	}
	b.segments = nil
	b.cursor = 0
}

func (b *inputBuffer) HasPlaceholder() bool {
	if b == nil {
		return false
	}
	for _, seg := range b.segments {
		if seg.placeholder {
			return true
		}
	}
	return false
}

func (b *inputBuffer) HasAttachmentPlaceholder() bool {
	if b == nil {
		return false
	}
	for _, seg := range b.segments {
		if seg.kind == inputSegmentKindAttachmentPlaceholder {
			return true
		}
	}
	return false
}

func (b *inputBuffer) SetPlainText(text string) {
	if b == nil {
		return
	}
	if text == "" {
		b.Clear()
		return
	}
	b.segments = []inputSegment{{text: text}}
	b.cursor = utf8.RuneCountInString(text)
}

func (b *inputBuffer) SetCursor(pos int) {
	if b == nil {
		return
	}
	if pos < 0 {
		pos = 0
	}
	if pos > b.Len() {
		pos = b.Len()
	}
	b.cursor = pos
}

func (b *inputBuffer) Cursor() int {
	if b == nil {
		return 0
	}
	if b.cursor < 0 {
		return 0
	}
	if b.cursor > b.Len() {
		return b.Len()
	}
	return b.cursor
}

func (b *inputBuffer) InsertText(text string) {
	if b == nil || text == "" {
		return
	}
	b.insertSegment(inputSegment{text: text})
}

func (b *inputBuffer) InsertPaste(text string) {
	if b == nil || text == "" {
		return
	}
	if seg, ok := attachmentPlaceholderSegment(text); ok {
		b.insertSegment(seg)
		return
	}
	if utf8.RuneCountInString(text) <= largePasteThreshold {
		b.InsertText(text)
		return
	}
	count := utf8.RuneCountInString(text)
	b.insertSegment(inputSegment{
		text:        fmt.Sprintf(pastePlaceholderFmt, count),
		rawText:     text,
		placeholder: true,
		kind:        inputSegmentKindPastePlaceholder,
	})
}

func (b *inputBuffer) InsertAt(pos int, text string) {
	if b == nil {
		return
	}
	b.SetCursor(pos)
	b.InsertText(text)
}

func (b *inputBuffer) InsertPasteAt(pos int, text string) {
	if b == nil {
		return
	}
	b.SetCursor(pos)
	b.InsertPaste(text)
}

func (b *inputBuffer) DeleteBackward() bool {
	if b == nil || b.cursor <= 0 {
		return false
	}
	index, start, end := b.segmentAt(b.cursor - 1)
	if index < 0 {
		return false
	}
	if b.segments[index].placeholder {
		b.deletePlaceholderSegment(index, start, true)
		return true
	}
	seg := b.segments[index]
	local := b.cursor - start
	seg.text = removeRune(seg.text, local-1)
	if seg.text == "" {
		b.deleteSegment(index)
	} else {
		b.segments[index] = seg
	}
	b.cursor--
	_ = end
	return true
}

func (b *inputBuffer) DeleteForward() bool {
	if b == nil || b.cursor >= b.Len() {
		return false
	}
	index, start, _ := b.segmentAt(b.cursor)
	if index < 0 {
		return false
	}
	if b.segments[index].placeholder {
		b.deletePlaceholderSegment(index, start, false)
		return true
	}
	seg := b.segments[index]
	local := b.cursor - start
	seg.text = removeRune(seg.text, local)
	if seg.text == "" {
		b.deleteSegment(index)
	} else {
		b.segments[index] = seg
	}
	return true
}

func (b *inputBuffer) DeleteBackwardAt(pos int) bool {
	if b == nil {
		return false
	}
	b.SetCursor(pos)
	return b.DeleteBackward()
}

func (b *inputBuffer) DeleteForwardAt(pos int) bool {
	if b == nil {
		return false
	}
	b.SetCursor(pos)
	return b.DeleteForward()
}

func (b *inputBuffer) ReplaceRange(start, end int, text string) {
	if b == nil {
		return
	}
	b.deleteRange(start, end)
	b.SetCursor(start)
	b.InsertText(text)
}

func (b *inputBuffer) ReplaceRangeWithPaste(start, end int, text string) {
	if b == nil {
		return
	}
	b.deleteRange(start, end)
	b.SetCursor(start)
	b.InsertPaste(text)
}

func (b *inputBuffer) PlaceholderSpans() []inputPlaceholderSpan {
	if b == nil || len(b.segments) == 0 {
		return nil
	}
	var spans []inputPlaceholderSpan
	offset := 0
	for _, seg := range b.segments {
		next := offset + seg.visibleLen()
		if seg.placeholder {
			spans = append(spans, inputPlaceholderSpan{start: offset, end: next})
		}
		offset = next
	}
	return spans
}

func (b *inputBuffer) RenderSegments() []inputRenderSegment {
	if b == nil || len(b.segments) == 0 {
		return nil
	}
	out := make([]inputRenderSegment, 0, len(b.segments))
	for _, seg := range b.segments {
		out = append(out, inputRenderSegment{
			text:        seg.visibleText(),
			placeholder: seg.placeholder,
		})
	}
	return out
}

func (b *inputBuffer) BuildParts(importAttachment attachmentImportFunc) ([]content.Part, []string, error) {
	if b == nil || len(b.segments) == 0 {
		return nil, nil, nil
	}
	var (
		parts    []content.Part
		refs     []string
		textBuf  strings.Builder
		flushBuf = func() {
			if textBuf.Len() == 0 {
				return
			}
			parts = append(parts, content.TextPart(textBuf.String()))
			textBuf.Reset()
		}
	)
	for _, seg := range b.segments {
		if seg.kind == inputSegmentKindAttachmentPlaceholder {
			if importAttachment == nil {
				return nil, refs, fmt.Errorf("attachment importer is nil")
			}
			flushBuf()
			part, ref, err := importAttachment(seg.rawText)
			if err != nil {
				return nil, refs, &attachmentImportError{path: seg.rawText, err: err}
			}
			parts = append(parts, part)
			if strings.TrimSpace(ref) != "" {
				refs = append(refs, strings.TrimSpace(ref))
			}
			continue
		}
		textBuf.WriteString(seg.submitText())
	}
	flushBuf()
	return parts, refs, nil
}

func (b *inputBuffer) NormalizeCursor(pos int, preferRight bool) int {
	if b == nil {
		return 0
	}
	pos = b.clampCursor(pos)
	for _, span := range b.PlaceholderSpans() {
		if pos > span.start && pos < span.end {
			if preferRight {
				return span.end
			}
			return span.start
		}
	}
	return pos
}

func (b *inputBuffer) NormalizeCursorNearest(pos int, preferRight bool) int {
	if b == nil {
		return 0
	}
	pos = b.clampCursor(pos)
	for _, span := range b.PlaceholderSpans() {
		if pos > span.start && pos < span.end {
			leftDist := pos - span.start
			rightDist := span.end - pos
			switch {
			case leftDist < rightDist:
				return span.start
			case rightDist < leftDist:
				return span.end
			case preferRight:
				return span.end
			default:
				return span.start
			}
		}
	}
	return pos
}

func (b *inputBuffer) MoveCursorLeft(pos int) int {
	if b == nil || pos <= 0 {
		return 0
	}
	return b.NormalizeCursor(pos-1, false)
}

func (b *inputBuffer) MoveCursorRight(pos int) int {
	if b == nil {
		return 0
	}
	if pos >= b.Len() {
		return b.Len()
	}
	return b.NormalizeCursor(pos+1, true)
}

func (b *inputBuffer) clampCursor(pos int) int {
	if b == nil {
		return 0
	}
	if pos < 0 {
		pos = 0
	}
	if pos > b.Len() {
		pos = b.Len()
	}
	return pos
}

func (b *inputBuffer) insertSegment(seg inputSegment) {
	if seg.text == "" {
		return
	}
	if b.cursor < 0 {
		b.cursor = 0
	}
	if b.cursor > b.Len() {
		b.cursor = b.Len()
	}
	index, start, _ := b.segmentAtBoundaryAware(b.cursor)
	switch {
	case index < 0:
		b.segments = append(b.segments, seg)
	case !b.segments[index].placeholder:
		current := b.segments[index]
		local := b.cursor - start
		left, right := splitAtRune(current.text, local)
		replacement := make([]inputSegment, 0, 3)
		if left != "" {
			replacement = append(replacement, inputSegment{text: left})
		}
		replacement = append(replacement, seg)
		if right != "" {
			replacement = append(replacement, inputSegment{text: right})
		}
		b.replaceSegment(index, replacement)
	default:
		insertAt := index
		if b.cursor > start {
			insertAt = index + 1
		}
		b.insertSegmentsAt(insertAt, []inputSegment{seg})
	}
	b.cursor += seg.visibleLen()
	b.compact()
}

func (b *inputBuffer) deletePlaceholderSegment(index, start int, backward bool) {
	if b == nil || index < 0 || index >= len(b.segments) {
		return
	}
	seg := b.segments[index]
	if seg.kind != inputSegmentKindAttachmentPlaceholder {
		b.deleteSegment(index)
		b.cursor = start
		return
	}
	replacement := inputSegment{text: seg.rawText, rawText: seg.rawText, kind: inputSegmentKindPlain}
	b.segments[index] = replacement
	if backward {
		b.cursor = start + replacement.visibleLen()
		return
	}
	b.cursor = start
}

func (b *inputBuffer) segmentAt(pos int) (index, start, end int) {
	if b == nil || pos < 0 {
		return -1, 0, 0
	}
	offset := 0
	for i, seg := range b.segments {
		next := offset + seg.visibleLen()
		if pos < next {
			return i, offset, next
		}
		offset = next
	}
	return -1, offset, offset
}

func (b *inputBuffer) segmentAtBoundaryAware(pos int) (index, start, end int) {
	if b == nil || len(b.segments) == 0 {
		return -1, 0, 0
	}
	if pos <= 0 {
		return 0, 0, b.segments[0].visibleLen()
	}
	offset := 0
	for i, seg := range b.segments {
		next := offset + seg.visibleLen()
		if pos < next {
			return i, offset, next
		}
		if pos == next {
			if i+1 < len(b.segments) {
				return i + 1, next, next + b.segments[i+1].visibleLen()
			}
			return -1, next, next
		}
		offset = next
	}
	return -1, offset, offset
}

func (b *inputBuffer) replaceSegment(index int, replacement []inputSegment) {
	segments := make([]inputSegment, 0, len(b.segments)-1+len(replacement))
	segments = append(segments, b.segments[:index]...)
	segments = append(segments, replacement...)
	segments = append(segments, b.segments[index+1:]...)
	b.segments = segments
}

func (b *inputBuffer) insertSegmentsAt(index int, replacement []inputSegment) {
	if index < 0 {
		index = 0
	}
	if index > len(b.segments) {
		index = len(b.segments)
	}
	segments := make([]inputSegment, 0, len(b.segments)+len(replacement))
	segments = append(segments, b.segments[:index]...)
	segments = append(segments, replacement...)
	segments = append(segments, b.segments[index:]...)
	b.segments = segments
}

func (b *inputBuffer) deleteSegment(index int) {
	copy(b.segments[index:], b.segments[index+1:])
	b.segments = b.segments[:len(b.segments)-1]
}

func (b *inputBuffer) deleteRange(start, end int) {
	if b == nil {
		return
	}
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > b.Len() {
		end = b.Len()
	}
	if start == end {
		b.cursor = start
		return
	}
	offset := 0
	segments := make([]inputSegment, 0, len(b.segments))
	for _, seg := range b.segments {
		next := offset + seg.visibleLen()
		if end <= offset || start >= next {
			segments = append(segments, seg)
			offset = next
			continue
		}
		if seg.placeholder {
			offset = next
			continue
		}
		leftKeep := 0
		if start > offset {
			leftKeep = start - offset
		}
		rightKeep := seg.visibleLen()
		if end > offset {
			rightKeep = end - offset
		} else {
			rightKeep = 0
		}
		left, rest := splitAtRune(seg.text, leftKeep)
		_, right := splitAtRune(rest, rightKeep-leftKeep)
		if left != "" {
			segments = append(segments, inputSegment{text: left})
		}
		if right != "" {
			segments = append(segments, inputSegment{text: right})
		}
		offset = next
	}
	b.segments = segments
	b.cursor = start
	b.compact()
}

func (b *inputBuffer) compact() {
	if b == nil || len(b.segments) < 2 {
		return
	}
	merged := make([]inputSegment, 0, len(b.segments))
	for _, seg := range b.segments {
		if seg.text == "" {
			continue
		}
		last := len(merged) - 1
		if last >= 0 && !merged[last].placeholder && !seg.placeholder {
			merged[last].text += seg.text
			continue
		}
		merged = append(merged, seg)
	}
	b.segments = merged
}

func splitAtRune(text string, pos int) (string, string) {
	if pos <= 0 {
		return "", text
	}
	if pos >= utf8.RuneCountInString(text) {
		return text, ""
	}
	index := runeIndexToByte(text, pos)
	return text[:index], text[index:]
}

func removeRune(text string, pos int) string {
	if pos < 0 {
		return text
	}
	start := runeIndexToByte(text, pos)
	if start >= len(text) {
		return text
	}
	_, size := utf8.DecodeRuneInString(text[start:])
	if size <= 0 {
		return text
	}
	return text[:start] + text[start+size:]
}

func runeIndexToByte(text string, pos int) int {
	if pos <= 0 {
		return 0
	}
	byteIndex := 0
	for i := 0; i < pos && byteIndex < len(text); i++ {
		_, size := utf8.DecodeRuneInString(text[byteIndex:])
		if size <= 0 {
			break
		}
		byteIndex += size
	}
	return byteIndex
}

func byteIndexToRune(text string, pos int) int {
	if pos <= 0 {
		return 0
	}
	if pos >= len(text) {
		return utf8.RuneCountInString(text)
	}
	runes := 0
	byteIndex := 0
	for byteIndex < len(text) && byteIndex < pos {
		_, size := utf8.DecodeRuneInString(text[byteIndex:])
		if size <= 0 {
			break
		}
		byteIndex += size
		if byteIndex <= pos {
			runes++
		}
	}
	return runes
}

func attachmentPlaceholderSegment(text string) (inputSegment, bool) {
	raw := text
	path, ok := detectAttachmentPath(text)
	if !ok {
		return inputSegment{}, false
	}
	label := filepath.Base(path)
	if strings.TrimSpace(label) == "" {
		label = path
	}
	return inputSegment{
		text:        fmt.Sprintf(filePlaceholderFmt, label),
		rawText:     raw,
		placeholder: true,
		kind:        inputSegmentKindAttachmentPlaceholder,
	}, true
}

func detectAttachmentPath(text string) (string, bool) {
	candidate := normalizedAttachmentPathCandidate(text)
	if candidate == "" {
		return "", false
	}
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", false
	}
	return candidate, true
}

func normalizedAttachmentPathCandidate(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return ""
	}
	if len(trimmed) >= 2 {
		if (trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"') || (trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'') {
			trimmed = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		}
	}
	trimmed = strings.TrimPrefix(trimmed, "file://")
	trimmed = strings.TrimPrefix(trimmed, "FILE://")
	if len(trimmed) >= 3 && trimmed[0] == '/' && trimmed[2] == ':' {
		trimmed = trimmed[1:]
	}
	trimmed = strings.TrimSpace(trimmed)
	return trimmed
}
