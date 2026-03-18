package dispatch

import (
	"fmt"
	"path/filepath"
	"strings"

	"go.starlark.net/starlark"
)

func starlarkOptionalIntValue(v starlark.Value) (*int, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	var value int
	if err := starlark.AsInt(v, &value); err != nil {
		return nil, fmt.Errorf("expected integer or None")
	}
	if value <= 0 {
		return nil, fmt.Errorf("line number must be > 0")
	}
	return &value, nil
}

func starlarkExcludesFromValue(v starlark.Value) ([]string, error) {
	items, err := starlarkValueToStringsOrScalar(v)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = filepath.ToSlash(strings.Trim(strings.TrimSpace(item), "/"))
		if item != "" {
			out = append(out, item)
		}
	}
	return out, nil
}

func starlarkValueToStringsOrScalar(v starlark.Value) ([]string, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	if text, ok := starlark.AsString(v); ok {
		text = strings.TrimSpace(text)
		if text == "" {
			return nil, nil
		}
		return []string{text}, nil
	}
	return starlarkValueToStrings(v)
}

func starlarkMatchersFromValue(v starlark.Value) ([]*starlarkStringMatcher, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	if matcher, err := starlarkMatcherFromValue(v); err == nil {
		return []*starlarkStringMatcher{matcher}, nil
	}
	it := starlark.Iterate(v)
	if it == nil {
		return nil, fmt.Errorf("expected string, pattern, or iterable")
	}
	defer it.Done()
	var out []*starlarkStringMatcher
	var item starlark.Value
	for it.Next(&item) {
		matcher, err := starlarkMatcherFromValue(item)
		if err != nil {
			return nil, fmt.Errorf("expected string or pattern entries")
		}
		out = append(out, matcher)
	}
	return out, nil
}

func starlarkValueToStrings(v starlark.Value) ([]string, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	iterable, ok := v.(starlark.Iterable)
	if !ok {
		return nil, fmt.Errorf("expected list or tuple")
	}
	it := starlark.Iterate(v)
	defer it.Done()
	var item starlark.Value
	var out []string
	for it.Next(&item) {
		text, ok := starlark.AsString(item)
		if !ok {
			return nil, fmt.Errorf("expected string entries")
		}
		out = append(out, text)
	}
	_ = iterable
	return out, nil
}

func starlarkValueToTaskIDs(v starlark.Value) ([]uint64, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	it := starlark.Iterate(v)
	if it == nil {
		return nil, fmt.Errorf("expected iterable task ids")
	}
	defer it.Done()
	var out []uint64
	var item starlark.Value
	for it.Next(&item) {
		var id uint64
		if err := starlark.AsInt(item, &id); err != nil {
			return nil, fmt.Errorf("expected integer task id")
		}
		out = append(out, id)
	}
	return out, nil
}

func starlarkValueToOptionalBool(v starlark.Value) (*bool, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	b, ok := v.(starlark.Bool)
	if !ok {
		return nil, fmt.Errorf("expected bool")
	}
	value := bool(b)
	return &value, nil
}

func starlarkValueToScope(v starlark.Value) (any, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	dict, ok := v.(*starlark.Dict)
	if !ok {
		return nil, fmt.Errorf("expected dict")
	}
	scope := map[string]any{}
	for _, key := range []string{"paths", "perms", "network"} {
		value, found, err := dict.Get(starlark.String(key))
		if err != nil || !found {
			continue
		}
		switch key {
		case "paths":
			paths, err := starlarkValueToStrings(value)
			if err != nil {
				return nil, fmt.Errorf("scope.paths: %w", err)
			}
			scope["paths"] = paths
		case "perms":
			text, ok := starlark.AsString(value)
			if !ok {
				return nil, fmt.Errorf("scope.perms: expected string")
			}
			scope["perms"] = text
		case "network":
			text, ok := starlark.AsString(value)
			if !ok {
				return nil, fmt.Errorf("scope.network: expected string")
			}
			scope["network"] = text
		}
	}
	return scope, nil
}
