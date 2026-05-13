package content

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type PartType string

const (
	PartTypeText  PartType = "text"
	PartTypeImage PartType = "image"
	PartTypeFile  PartType = "file"
)

const (
	approxPromptTokensPerImage = 1200
	approxPromptTokensPerFile  = 2400
)

type Part struct {
	Type     PartType `json:"type"`
	Text     string   `json:"text,omitempty"`
	AssetID  string   `json:"asset_id,omitempty"`
	MIMEType string   `json:"mime_type,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Name     string   `json:"name,omitempty"`
}

type Message struct {
	Role  string `json:"role"`
	Parts []Part `json:"parts,omitempty"`
}

func TextPart(text string) Part {
	return Part{Type: PartTypeText, Text: text}
}

func ImagePart(assetID, mimeType, detail, name string) Part {
	return Part{
		Type:     PartTypeImage,
		AssetID:  strings.TrimSpace(assetID),
		MIMEType: strings.TrimSpace(mimeType),
		Detail:   strings.TrimSpace(detail),
		Name:     strings.TrimSpace(name),
	}
}

func FilePart(assetID, mimeType, name string) Part {
	return Part{
		Type:     PartTypeFile,
		AssetID:  strings.TrimSpace(assetID),
		MIMEType: strings.TrimSpace(mimeType),
		Name:     strings.TrimSpace(name),
	}
}

func NewTextMessage(role, text string) Message {
	return Message{
		Role:  strings.TrimSpace(role),
		Parts: []Part{TextPart(text)},
	}
}

func CloneParts(in []Part) []Part {
	if len(in) == 0 {
		return nil
	}
	out := make([]Part, len(in))
	copy(out, in)
	return out
}

func HasUsableParts(parts []Part) bool {
	for _, part := range parts {
		switch normalizePartType(part.Type) {
		case PartTypeText:
			if strings.TrimSpace(part.Text) != "" {
				return true
			}
		case PartTypeImage, PartTypeFile:
			if strings.TrimSpace(part.AssetID) != "" {
				return true
			}
		}
	}
	return false
}

func HasNonTextParts(parts []Part) bool {
	for _, part := range parts {
		switch normalizePartType(part.Type) {
		case PartTypeImage, PartTypeFile:
			if strings.TrimSpace(part.AssetID) != "" {
				return true
			}
		}
	}
	return false
}

func PartsPlainText(parts []Part) string {
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		if normalizePartType(part.Type) != PartTypeText {
			continue
		}
		text := strings.TrimSpace(part.Text)
		if text == "" {
			continue
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "\n")
}

func PartsSummary(parts []Part) string {
	var out strings.Builder
	for _, part := range parts {
		segment := ""
		switch normalizePartType(part.Type) {
		case PartTypeText:
			text := part.Text
			if strings.TrimSpace(text) == "" {
				continue
			}
			segment = text
		case PartTypeImage:
			segment = nonTextSummary("image", part)
		case PartTypeFile:
			segment = nonTextSummary("file", part)
		}
		if segment == "" {
			continue
		}
		appendSummarySegment(&out, segment)
	}
	return strings.TrimSpace(out.String())
}

func ApproxCharCount(parts []Part) int {
	total := 0
	for _, part := range parts {
		switch normalizePartType(part.Type) {
		case PartTypeText:
			total += len(strings.TrimSpace(part.Text))
		case PartTypeImage:
			total += len(nonTextSummary("image", part))
		case PartTypeFile:
			total += len(nonTextSummary("file", part))
		}
	}
	return total
}

func ApproxPromptTokenCost(parts []Part) int {
	total := 0
	for _, part := range parts {
		switch normalizePartType(part.Type) {
		case PartTypeText:
			text := strings.TrimSpace(part.Text)
			if text == "" {
				continue
			}
			total += len(text) / 4
			if len(text)%4 != 0 {
				total++
			}
		case PartTypeImage:
			total += approxPromptTokensPerImage
		case PartTypeFile:
			total += approxPromptTokensPerFile
		}
	}
	return total
}

func (m Message) HasUsableContent() bool {
	return strings.TrimSpace(m.Role) != "" && HasUsableParts(m.Parts)
}

func (m Message) PlainText() string {
	return PartsPlainText(m.Parts)
}

func (m Message) Summary() string {
	return PartsSummary(m.Parts)
}

func (m Message) ApproxCharCount() int {
	return len(strings.TrimSpace(m.Role)) + ApproxCharCount(m.Parts)
}

func (m Message) ApproxPromptTokenCost() int {
	total := ApproxPromptTokenCost(m.Parts)
	role := strings.TrimSpace(m.Role)
	if role != "" {
		total += len(role)/4 + 1
	}
	return total
}

func normalizePartType(partType PartType) PartType {
	switch PartType(strings.ToLower(strings.TrimSpace(string(partType)))) {
	case PartTypeImage:
		return PartTypeImage
	case PartTypeFile:
		return PartTypeFile
	default:
		return PartTypeText
	}
}

func nonTextSummary(kind string, part Part) string {
	label := strings.TrimSpace(part.Name)
	if label == "" {
		label = strings.TrimSpace(part.AssetID)
	}
	if label == "" {
		return "[" + kind + "]"
	}
	return "[" + kind + ":" + label + "]"
}

func appendSummarySegment(out *strings.Builder, segment string) {
	if out == nil || segment == "" {
		return
	}
	if out.Len() == 0 {
		out.WriteString(segment)
		return
	}
	prev, okPrev := lastRuneInBuilder(out)
	next, okNext := firstRune(segment)
	if okPrev && okNext && needsInlineSummarySpace(prev, next) {
		out.WriteByte(' ')
	}
	out.WriteString(segment)
}

func lastRuneInBuilder(out *strings.Builder) (rune, bool) {
	if out == nil {
		return 0, false
	}
	text := out.String()
	if text == "" {
		return 0, false
	}
	r, _ := utf8.DecodeLastRuneInString(text)
	if r == utf8.RuneError && len(text) == 0 {
		return 0, false
	}
	return r, true
}

func firstRune(text string) (rune, bool) {
	if text == "" {
		return 0, false
	}
	r, _ := utf8.DecodeRuneInString(text)
	if r == utf8.RuneError && len(text) == 0 {
		return 0, false
	}
	return r, true
}

func needsInlineSummarySpace(prev rune, next rune) bool {
	if unicode.IsSpace(prev) || unicode.IsSpace(next) {
		return false
	}
	return true
}
