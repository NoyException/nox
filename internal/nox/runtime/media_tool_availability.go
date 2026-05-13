package runtime

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/media"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

type sessionPartDeliveryHint struct {
	Degraded bool
	Summary  string
}

func (r *Runtime) PromptToolAvailability(sid session.ID, base []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	key, _, err := r.materializationKeyForSession(sid)
	if err != nil {
		return cloneToolAvailabilityStatuses(base)
	}
	extras := currentMediaToolAvailability(base, key)
	return mergeToolAvailabilityStatuses(base, extras)
}

func (r *Runtime) DescribeSessionInputParts(_ context.Context, sid session.ID, parts []content.Part) ([]string, error) {
	key, _, err := r.materializationKeyForSession(sid)
	if err != nil {
		return nil, err
	}
	hints := make([]string, 0, len(parts))
	for _, part := range parts {
		hint := describePartDelivery(key, part)
		if !hint.Degraded || strings.TrimSpace(hint.Summary) == "" {
			continue
		}
		hints = append(hints, inputAttachmentHintText(part, hint.Summary))
	}
	if len(hints) == 0 {
		return nil, nil
	}
	return dedupeStrings(hints), nil
}

func (r *Runtime) DescribeSessionPartDelivery(sid session.ID, part content.Part) (string, bool, error) {
	key, _, err := r.materializationKeyForSession(sid)
	if err != nil {
		return "", false, err
	}
	hint := describePartDelivery(key, part)
	return hint.Summary, hint.Degraded, nil
}

func currentMediaToolAvailability(base []promptstate.ToolAvailabilityStatus, key llm.MaterializationKey) []promptstate.ToolAvailabilityStatus {
	extras := make([]promptstate.ToolAvailabilityStatus, 0, 2)
	if summary := degradedLogAttachSummary(key); summary != "" {
		permission, permissionSummary := inheritedToolPermission(base, "log.attach", "log")
		extras = append(extras, promptstate.ToolAvailabilityStatus{
			Name:              "log.attach",
			Tool:              "log",
			Operation:         "attach",
			Permission:        permission,
			PermissionSummary: permissionSummary,
			Runtime:           promptstate.ToolRuntimeDegraded,
			RuntimeSummary:    summary,
		})
	}
	if summary := degradedUserAttachmentSummary(key); summary != "" {
		extras = append(extras, promptstate.ToolAvailabilityStatus{
			Name:           "user_attachments",
			Permission:     promptstate.ToolPermissionAllowed,
			Runtime:        promptstate.ToolRuntimeDegraded,
			RuntimeSummary: summary,
		})
	}
	return extras
}

func degradedLogAttachSummary(key llm.MaterializationKey) string {
	parts := make([]string, 0, 2)
	if !key.Images {
		parts = append(parts, "attached images become text markers for the current model")
	}
	if !(key.Files && key.NativePDF) {
		parts = append(parts, "attached PDFs are delivered as extracted text or text summaries for the current model")
	}
	return strings.Join(parts, "; ")
}

func degradedUserAttachmentSummary(key llm.MaterializationKey) string {
	parts := make([]string, 0, 3)
	if !key.Images {
		parts = append(parts, "pasted or imported images become text markers for the current model")
	}
	if !(key.Files && key.NativePDF) {
		parts = append(parts, "pasted or imported PDFs are delivered as extracted text or text summaries for the current model")
	}
	if !key.Files {
		parts = append(parts, "other pasted or imported files are downgraded to inline text or text summaries for the current model")
	}
	return strings.Join(parts, "; ")
}

func describePartDelivery(key llm.MaterializationKey, part content.Part) sessionPartDeliveryHint {
	switch normalizedPartType(part.Type) {
	case content.PartTypeImage:
		if key.Images {
			return sessionPartDeliveryHint{}
		}
		return sessionPartDeliveryHint{
			Degraded: true,
			Summary:  "current model will receive only a text marker",
		}
	case content.PartTypeFile:
		if isPDFPart(part) {
			if key.Files && key.NativePDF {
				return sessionPartDeliveryHint{}
			}
			return sessionPartDeliveryHint{
				Degraded: true,
				Summary:  "current model will receive extracted text or a text summary",
			}
		}
		if key.Files {
			return sessionPartDeliveryHint{}
		}
		if looksTextLikeFile(part) {
			return sessionPartDeliveryHint{
				Degraded: true,
				Summary:  "current model will receive inline file text",
			}
		}
		return sessionPartDeliveryHint{
			Degraded: true,
			Summary:  "current model will receive only a text summary",
		}
	default:
		return sessionPartDeliveryHint{}
	}
}

func inputAttachmentHintText(part content.Part, deliverySummary string) string {
	label := "Attached file"
	switch normalizedPartType(part.Type) {
	case content.PartTypeImage:
		label = "Attached image"
	case content.PartTypeFile:
		if isPDFPart(part) {
			label = "Attached PDF"
		}
	}
	return label + "; " + strings.TrimSpace(deliverySummary) + "."
}

func inheritedToolPermission(base []promptstate.ToolAvailabilityStatus, exactName string, fallbackNames ...string) (promptstate.ToolPermissionState, string) {
	for _, item := range base {
		if strings.EqualFold(strings.TrimSpace(item.Name), strings.TrimSpace(exactName)) {
			return item.Permission, item.PermissionSummary
		}
	}
	for _, fallback := range fallbackNames {
		fallback = strings.TrimSpace(fallback)
		if fallback == "" {
			continue
		}
		for _, item := range base {
			if strings.EqualFold(strings.TrimSpace(item.Name), fallback) || strings.EqualFold(strings.TrimSpace(item.Tool), fallback) {
				return item.Permission, item.PermissionSummary
			}
		}
	}
	return promptstate.ToolPermissionAllowed, ""
}

func mergeToolAvailabilityStatuses(base []promptstate.ToolAvailabilityStatus, extras []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	if len(extras) == 0 {
		return cloneToolAvailabilityStatuses(base)
	}
	out := cloneToolAvailabilityStatuses(base)
	indexByName := make(map[string]int, len(out))
	for i, item := range out {
		name := strings.TrimSpace(strings.ToLower(item.Name))
		if name == "" {
			continue
		}
		indexByName[name] = i
	}
	pending := make([]promptstate.ToolAvailabilityStatus, 0, len(extras))
	for _, item := range extras {
		name := strings.TrimSpace(strings.ToLower(item.Name))
		if name == "" {
			continue
		}
		if idx, ok := indexByName[name]; ok {
			out[idx] = item
			continue
		}
		pending = append(pending, item)
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].Name < pending[j].Name
	})
	return append(out, pending...)
}

func cloneToolAvailabilityStatuses(in []promptstate.ToolAvailabilityStatus) []promptstate.ToolAvailabilityStatus {
	if len(in) == 0 {
		return nil
	}
	out := make([]promptstate.ToolAvailabilityStatus, len(in))
	copy(out, in)
	return out
}

func dedupeStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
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

func isPDFPart(part content.Part) bool {
	return media.IsPDFMIMEType(strings.TrimSpace(part.MIMEType))
}

func looksTextLikeFile(part content.Part) bool {
	mimeType := strings.ToLower(strings.TrimSpace(part.MIMEType))
	if strings.HasPrefix(mimeType, "text/") {
		return true
	}
	for _, marker := range []string{"json", "xml", "yaml", "csv", "javascript"} {
		if strings.Contains(mimeType, marker) {
			return true
		}
	}
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(part.Name))) {
	case ".txt", ".md", ".markdown", ".json", ".yaml", ".yml", ".xml", ".csv", ".ts", ".tsx", ".js", ".jsx", ".go", ".py", ".java", ".rb", ".rs", ".c", ".cc", ".cpp", ".h", ".hpp", ".sh", ".toml", ".ini", ".sql":
		return true
	default:
		return false
	}
}
