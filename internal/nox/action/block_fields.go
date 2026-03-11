package action

import (
	"fmt"
	"regexp"
	"strings"
)

type fieldValue struct {
	Text  string
	Block bool
}

type fieldMap map[string][]fieldValue

var fieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func parseFieldMap(text string) (fieldMap, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return fieldMap{}, nil
	}

	lines := strings.Split(text, "\n")
	out := fieldMap{}
	for i := 0; i < len(lines); {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			i++
			continue
		}
		if strings.HasPrefix(line, "  ") {
			return nil, fmt.Errorf("unexpected indented line %q", line)
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid field line %q", line)
		}
		key := strings.TrimSpace(parts[0])
		if !fieldKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("invalid field key %q", key)
		}
		raw := parts[1]
		if strings.TrimSpace(raw) == "|" {
			i++
			blockLines := make([]string, 0)
			for i < len(lines) {
				next := lines[i]
				if strings.HasPrefix(next, "|") {
					blockLines = append(blockLines, next[1:])
					i++
					continue
				}
				if strings.TrimSpace(next) == "" {
					break
				}
				parts := strings.SplitN(next, ":", 2)
				if len(parts) == 2 && fieldKeyPattern.MatchString(strings.TrimSpace(parts[0])) {
					break
				}
				return nil, fmt.Errorf("invalid literal block line %q", next)
			}
			out[key] = append(out[key], fieldValue{Text: strings.Join(blockLines, "\n"), Block: true})
			continue
		}
		out[key] = append(out[key], fieldValue{Text: strings.TrimSpace(raw)})
		i++
	}
	return out, nil
}

func rejectUnknownFields(fields fieldMap, allowed ...string) error {
	allow := map[string]struct{}{}
	for _, key := range allowed {
		allow[key] = struct{}{}
	}
	for key := range fields {
		if _, ok := allow[key]; !ok {
			return fmt.Errorf("unsupported field %q", key)
		}
	}
	return nil
}

func singleField(fields fieldMap, key string) (string, bool, error) {
	values := fields[key]
	if len(values) == 0 {
		return "", false, nil
	}
	if len(values) > 1 {
		return "", false, fmt.Errorf("duplicate field %q", key)
	}
	return values[0].Text, true, nil
}

func repeatedFields(fields fieldMap, key string) []string {
	values := fields[key]
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, v.Text)
	}
	return out
}

func nonEmptyRepeatedFields(fields fieldMap, key string) []string {
	values := repeatedFields(fields, key)
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}
