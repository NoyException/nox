package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/media"
)

type MaterializationKey struct {
	Provider           string `json:"provider,omitempty"`
	Model              string `json:"model,omitempty"`
	Protocol           string `json:"protocol,omitempty"`
	Stream             bool   `json:"stream,omitempty"`
	Images             bool   `json:"images,omitempty"`
	Files              bool   `json:"files,omitempty"`
	NativePDF          bool   `json:"native_pdf,omitempty"`
	StreamingWithMedia bool   `json:"streaming_with_media,omitempty"`
}

func NewMaterializationKey(provider, model, protocol string, stream bool, caps MediaCapabilities) MaterializationKey {
	caps = EffectiveMediaCapabilities(caps, stream)
	return MaterializationKey{
		Provider:           strings.TrimSpace(provider),
		Model:              strings.TrimSpace(model),
		Protocol:           strings.TrimSpace(protocol),
		Stream:             stream,
		Images:             caps.Images,
		Files:              caps.Files,
		NativePDF:          caps.NativePDF,
		StreamingWithMedia: caps.StreamingWithMedia,
	}
}

func (k MaterializationKey) CacheKey() string {
	raw, err := json.Marshal(k)
	if err != nil {
		return fmt.Sprintf("%s|%s|%s|%t|%t|%t|%t|%t",
			strings.TrimSpace(k.Provider),
			strings.TrimSpace(k.Model),
			strings.TrimSpace(k.Protocol),
			k.Stream,
			k.Images,
			k.Files,
			k.NativePDF,
			k.StreamingWithMedia,
		)
	}
	return string(raw)
}

type MaterializationTransform struct {
	MessageIndex int              `json:"message_index,omitempty"`
	PartIndex    int              `json:"part_index,omitempty"`
	FromType     content.PartType `json:"from_type,omitempty"`
	ToParts      []content.Part   `json:"to_parts,omitempty"`
	Reason       string           `json:"reason,omitempty"`
}

type MaterializationResult struct {
	Key               MaterializationKey         `json:"key,omitempty"`
	CanonicalMessages []Message                  `json:"canonical_messages,omitempty"`
	EffectiveMessages []Message                  `json:"effective_messages,omitempty"`
	Transforms        []MaterializationTransform `json:"transforms,omitempty"`
}

func EffectiveMediaCapabilities(caps MediaCapabilities, stream bool) MediaCapabilities {
	if stream && !caps.StreamingWithMedia {
		caps.Images = false
		caps.Files = false
		caps.NativePDF = false
	}
	return caps
}

func ValidateMessagesForCapabilities(caps MediaCapabilities, messages []Message) error {
	caps = EffectiveMediaCapabilities(caps, false)
	for msgIndex, msg := range messages {
		for partIndex, part := range msg.Parts {
			switch normalizedPartType(part.Type) {
			case content.PartTypeText:
				continue
			case content.PartTypeImage:
				if !caps.Images {
					return fmt.Errorf("llm: unsupported image part at message %d part %d", msgIndex, partIndex)
				}
			case content.PartTypeFile:
				if !caps.Files {
					return fmt.Errorf("llm: unsupported file part at message %d part %d", msgIndex, partIndex)
				}
				if isPDFMIMEType(part.MIMEType) && !caps.NativePDF {
					return fmt.Errorf("llm: unsupported native PDF part at message %d part %d", msgIndex, partIndex)
				}
			default:
				return fmt.Errorf("llm: unsupported part type %q at message %d part %d", part.Type, msgIndex, partIndex)
			}
		}
	}
	return nil
}

func MaterializeMessage(key MaterializationKey, store *media.Store, msg Message) (Message, []MaterializationTransform, error) {
	effectiveCaps := EffectiveMediaCapabilities(MediaCapabilities{
		Images:             key.Images,
		Files:              key.Files,
		NativePDF:          key.NativePDF,
		StreamingWithMedia: key.StreamingWithMedia,
	}, key.Stream)
	parts, transforms, err := materializePartsForCapabilities(effectiveCaps, store, msg.Parts)
	if err != nil {
		return Message{}, nil, err
	}
	if !content.HasUsableParts(parts) {
		return Message{}, nil, nil
	}
	return Message{
		Role:  strings.TrimSpace(msg.Role),
		Parts: parts,
	}, transforms, nil
}

func materializePartsForCapabilities(caps MediaCapabilities, store *media.Store, parts []content.Part) ([]content.Part, []MaterializationTransform, error) {
	out := make([]content.Part, 0, len(parts))
	transforms := make([]MaterializationTransform, 0)
	for partIndex, part := range parts {
		switch normalizedPartType(part.Type) {
		case content.PartTypeText:
			text := strings.TrimSpace(part.Text)
			if text == "" {
				continue
			}
			out = append(out, content.TextPart(text))
		case content.PartTypeImage:
			if caps.Images {
				out = append(out, normalizeImagePart(part))
				continue
			}
			reason := "provider/protocol does not support image inputs"
			fallback := content.TextPart(imageFallbackText(part, reason))
			out = append(out, fallback)
			transforms = append(transforms, MaterializationTransform{
				PartIndex: partIndex,
				FromType:  content.PartTypeImage,
				ToParts:   []content.Part{fallback},
				Reason:    reason,
			})
		case content.PartTypeFile:
			fileParts, reason, err := materializeFilePart(caps, store, part)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, fileParts...)
			if reason != "" {
				transforms = append(transforms, MaterializationTransform{
					PartIndex: partIndex,
					FromType:  content.PartTypeFile,
					ToParts:   content.CloneParts(fileParts),
					Reason:    reason,
				})
			}
		default:
			fallback := content.TextPart(content.PartsSummary([]content.Part{part}))
			out = append(out, fallback)
			transforms = append(transforms, MaterializationTransform{
				PartIndex: partIndex,
				FromType:  part.Type,
				ToParts:   []content.Part{fallback},
				Reason:    "unsupported part type",
			})
		}
	}
	return out, transforms, nil
}

func normalizeImagePart(part content.Part) content.Part {
	part.Type = content.PartTypeImage
	part.AssetID = strings.TrimSpace(part.AssetID)
	part.MIMEType = strings.TrimSpace(part.MIMEType)
	part.Detail = normalizedImageDetail(part.Detail)
	part.Name = strings.TrimSpace(part.Name)
	return part
}

func materializeFilePart(caps MediaCapabilities, store *media.Store, part content.Part) ([]content.Part, string, error) {
	mimeType, meta, data, err := filePayload(store, part)
	if err != nil {
		fallback := content.TextPart(fileFallbackSummary(part, "", "attachment could not be resolved"))
		return []content.Part{fallback}, "attachment could not be resolved", nil
	}
	if caps.Files && (!isPDFMIMEType(mimeType) || caps.NativePDF) {
		normalized := part
		normalized.Type = content.PartTypeFile
		if strings.TrimSpace(normalized.MIMEType) == "" {
			normalized.MIMEType = mimeType
		}
		if strings.TrimSpace(normalized.Name) == "" {
			normalized.Name = strings.TrimSpace(meta.OriginalName)
		}
		return []content.Part{normalized}, "", nil
	}
	reason := "provider/protocol does not support file inputs"
	if isPDFMIMEType(mimeType) {
		reason = "provider/model does not support native PDF inputs"
	}
	if text, ok := inlinePDFFallback(part, mimeType, data, reason); ok {
		return []content.Part{content.TextPart(text)}, reason, nil
	}
	if text, ok := inlineTextFileFallback(part, mimeType, meta, data, reason); ok {
		return []content.Part{content.TextPart(text)}, reason, nil
	}
	return []content.Part{content.TextPart(fileFallbackSummary(part, mimeType, reason))}, reason, nil
}

func assetPayload(store *media.Store, part content.Part) (string, media.AssetMeta, []byte, error) {
	if store == nil {
		return "", media.AssetMeta{}, nil, fmt.Errorf("llm: asset store is not configured")
	}
	meta, reader, err := store.Open(part.AssetID)
	if err != nil {
		return "", media.AssetMeta{}, nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return "", media.AssetMeta{}, nil, err
	}
	mimeType := strings.TrimSpace(part.MIMEType)
	if mimeType == "" {
		mimeType = strings.TrimSpace(meta.MIMEType)
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return mimeType, meta, data, nil
}

func filePayload(store *media.Store, part content.Part) (string, media.AssetMeta, []byte, error) {
	return assetPayload(store, part)
}

func imageFallbackText(part content.Part, reason string) string {
	label := content.PartsSummary([]content.Part{part})
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return label
	}
	return label + "\nThis image attachment was downgraded to text because " + reason + "."
}

func fileFallbackSummary(part content.Part, mimeType string, reason string) string {
	label := content.PartsSummary([]content.Part{part})
	extra := strings.TrimSpace(mimeType)
	reason = strings.TrimSpace(reason)
	if extra != "" {
		label += "\nMIME type: " + extra
	}
	if reason != "" {
		label += "\nThis file attachment was downgraded to text because " + reason + "."
	}
	return label
}

func inlineTextFileFallback(part content.Part, mimeType string, meta media.AssetMeta, data []byte, reason string) (string, bool) {
	if isPDFMIMEType(mimeType) || !isTextLikeAttachment(part, mimeType, data) {
		return "", false
	}
	name := strings.TrimSpace(part.Name)
	if name == "" {
		name = strings.TrimSpace(meta.OriginalName)
	}
	if name == "" {
		name = fallbackAssetName(mimeType)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return fileFallbackSummary(part, mimeType, reason), true
	}
	const maxInlineChars = 12000
	truncated := false
	if len(text) > maxInlineChars {
		text = text[:maxInlineChars]
		truncated = true
	}
	var b strings.Builder
	b.WriteString(content.PartsSummary([]content.Part{part}))
	if mimeType != "" {
		b.WriteString("\nMIME type: ")
		b.WriteString(mimeType)
	}
	if reason != "" {
		b.WriteString("\nThis file attachment was downgraded to inline text because ")
		b.WriteString(reason)
		b.WriteString(".")
	}
	b.WriteString("\n\n```")
	if lang := fencedCodeLanguage(name, mimeType); lang != "" {
		b.WriteString(lang)
	}
	b.WriteString("\n")
	b.WriteString(text)
	if truncated {
		if !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("[truncated]\n")
	}
	b.WriteString("```")
	return b.String(), true
}

func inlinePDFFallback(part content.Part, mimeType string, data []byte, reason string) (string, bool) {
	if !isPDFMIMEType(mimeType) {
		return "", false
	}
	doc, err := media.ParsePDFTextDocument(data)
	if err != nil {
		return "", false
	}
	return renderPDFFallbackText(part, mimeType, reason, doc, part.Detail)
}

func isPDFMIMEType(mimeType string) bool {
	return media.IsPDFMIMEType(mimeType)
}

func isTextLikeAttachment(part content.Part, mimeType string, data []byte) bool {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if strings.HasPrefix(mimeType, "text/") {
		return true
	}
	for _, marker := range []string{"json", "xml", "yaml", "csv", "javascript"} {
		if strings.Contains(mimeType, marker) {
			return true
		}
	}
	name := strings.ToLower(strings.TrimSpace(part.Name))
	switch filepath.Ext(name) {
	case ".txt", ".md", ".markdown", ".json", ".yaml", ".yml", ".xml", ".csv", ".ts", ".tsx", ".js", ".jsx", ".go", ".py", ".java", ".rb", ".rs", ".c", ".cc", ".cpp", ".h", ".hpp", ".sh", ".toml", ".ini", ".sql":
		return true
	}
	return utf8.Valid(data)
}

func fencedCodeLanguage(name string, mimeType string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".md", ".markdown":
		return "markdown"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".xml":
		return "xml"
	case ".csv":
		return "csv"
	case ".ts":
		return "ts"
	case ".tsx":
		return "tsx"
	case ".js":
		return "js"
	case ".jsx":
		return "jsx"
	case ".go":
		return "go"
	case ".py":
		return "python"
	case ".java":
		return "java"
	case ".rs":
		return "rust"
	case ".sh":
		return "sh"
	case ".sql":
		return "sql"
	case ".toml":
		return "toml"
	}
	if strings.Contains(strings.ToLower(strings.TrimSpace(mimeType)), "json") {
		return "json"
	}
	if strings.Contains(strings.ToLower(strings.TrimSpace(mimeType)), "xml") {
		return "xml"
	}
	return "text"
}

func fallbackAssetName(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "application/pdf":
		return "attachment.pdf"
	default:
		return "attachment"
	}
}

type pdfFallbackBudget struct {
	MaxPages          int
	MaxTotalChars     int
	MaxCharsPerPage   int
	PreferBoundarySet []int
}

func renderPDFFallbackText(part content.Part, mimeType, reason string, doc media.PDFTextDocument, detail string) (string, bool) {
	pages := doc.NonEmptyPages()
	if len(pages) == 0 {
		return "", false
	}
	budget := pdfFallbackBudgetForDetail(detail)
	selected, omittedPages, truncated := selectPDFPagesForFallback(pages, budget)
	if len(selected) == 0 {
		return "", false
	}
	var b strings.Builder
	b.WriteString(content.PartsSummary([]content.Part{part}))
	b.WriteString("\nMIME type: ")
	b.WriteString(mimeType)
	if doc.PageCount > 0 {
		b.WriteString("\nPage count: ")
		b.WriteString(fmt.Sprintf("%d", doc.PageCount))
	}
	if reason != "" {
		b.WriteString("\nThis PDF attachment was downgraded to extracted text because ")
		b.WriteString(reason)
		b.WriteString(".")
	}
	if len(selected) > 0 {
		b.WriteString("\nIncluded pages: ")
		b.WriteString(formatPageNumbers(selected))
	}
	if omittedPages > 0 {
		b.WriteString("\nOmitted pages: ")
		b.WriteString(fmt.Sprintf("%d", omittedPages))
	}
	b.WriteString("\n")
	for _, page := range selected {
		b.WriteString("\n## Page ")
		b.WriteString(fmt.Sprintf("%d", page.PageNumber))
		b.WriteString("\n\n```text\n")
		b.WriteString(page.Text)
		if !strings.HasSuffix(page.Text, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("```\n")
	}
	if truncated {
		b.WriteString("\n[additional PDF text omitted]\n")
	}
	return strings.TrimSpace(b.String()), true
}

func pdfFallbackBudgetForDetail(detail string) pdfFallbackBudget {
	switch strings.ToLower(strings.TrimSpace(detail)) {
	case "low":
		return pdfFallbackBudget{MaxPages: 2, MaxTotalChars: 4000, MaxCharsPerPage: 1800, PreferBoundarySet: []int{1}}
	case "high":
		return pdfFallbackBudget{MaxPages: 8, MaxTotalChars: 24000, MaxCharsPerPage: 4000, PreferBoundarySet: []int{1, 2}}
	default:
		return pdfFallbackBudget{MaxPages: 4, MaxTotalChars: 12000, MaxCharsPerPage: 3000, PreferBoundarySet: []int{1}}
	}
}

func selectPDFPagesForFallback(pages []media.PDFPageText, budget pdfFallbackBudget) ([]media.PDFPageText, int, bool) {
	if len(pages) == 0 || budget.MaxPages <= 0 || budget.MaxTotalChars <= 0 || budget.MaxCharsPerPage <= 0 {
		return nil, len(pages), false
	}
	selectedIndexes := selectPDFPageIndexes(len(pages), budget.MaxPages, budget.PreferBoundarySet)
	selected := make([]media.PDFPageText, 0, len(selectedIndexes))
	totalChars := 0
	truncated := false
	for _, idx := range selectedIndexes {
		page := pages[idx]
		text := strings.TrimSpace(page.Text)
		if text == "" {
			continue
		}
		remaining := budget.MaxTotalChars - totalChars
		if remaining <= 0 {
			truncated = true
			break
		}
		limit := budget.MaxCharsPerPage
		if remaining < limit {
			limit = remaining
		}
		pageText, pageTruncated := truncatePDFPageText(text, limit)
		if strings.TrimSpace(pageText) == "" {
			truncated = truncated || pageTruncated
			continue
		}
		page.Text = pageText
		selected = append(selected, page)
		totalChars += len(pageText)
		truncated = truncated || pageTruncated
	}
	omittedPages := len(pages) - len(selected)
	if len(pages) > len(selectedIndexes) {
		truncated = true
	}
	return selected, omittedPages, truncated
}

func selectPDFPageIndexes(totalPages, maxPages int, preferred []int) []int {
	if totalPages <= 0 || maxPages <= 0 {
		return nil
	}
	seen := make(map[int]struct{}, maxPages)
	indexes := make([]int, 0, maxPages)
	add := func(idx int) {
		if idx < 0 || idx >= totalPages || len(indexes) >= maxPages {
			return
		}
		if _, ok := seen[idx]; ok {
			return
		}
		seen[idx] = struct{}{}
		indexes = append(indexes, idx)
	}
	for _, pageNumber := range preferred {
		add(pageNumber - 1)
	}
	add(totalPages - 1)
	for idx := 0; len(indexes) < maxPages && idx < totalPages; idx++ {
		add(idx)
	}
	sort.Ints(indexes)
	return indexes
}

func truncatePDFPageText(text string, limit int) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" || limit <= 0 {
		return "", text != ""
	}
	if len(text) <= limit {
		return text, false
	}
	candidate := strings.TrimSpace(text[:limit])
	lastBoundary := strings.LastIndexAny(candidate, "\n .,!?:;)")
	if lastBoundary >= limit/2 {
		candidate = strings.TrimSpace(candidate[:lastBoundary])
	}
	if candidate == "" {
		candidate = strings.TrimSpace(text[:limit])
	}
	if candidate == "" {
		return "", true
	}
	if !strings.HasSuffix(candidate, "[truncated]") {
		candidate += "\n[truncated]"
	}
	return candidate, true
}

func formatPageNumbers(pages []media.PDFPageText) string {
	if len(pages) == 0 {
		return ""
	}
	nums := make([]string, 0, len(pages))
	for _, page := range pages {
		nums = append(nums, fmt.Sprintf("%d", page.PageNumber))
	}
	return strings.Join(nums, ", ")
}

func normalizedImageDetail(detail string) string {
	switch strings.ToLower(strings.TrimSpace(detail)) {
	case "low", "high":
		return strings.ToLower(strings.TrimSpace(detail))
	default:
		return "auto"
	}
}

func normalizedPartType(partType content.PartType) content.PartType {
	switch content.PartType(strings.ToLower(strings.TrimSpace(string(partType)))) {
	case content.PartTypeImage:
		return content.PartTypeImage
	case content.PartTypeFile:
		return content.PartTypeFile
	default:
		return content.PartTypeText
	}
}
