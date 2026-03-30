package dispatch

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"go.starlark.net/starlark"
)

const defaultWebTimeout = "20s"
const defaultWebSearchLimit = 5
const defaultWebFetchMaxChars = 12000

func (s *scriptExecutor) builtinWebSearch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var query string
	limit := defaultWebSearchLimit
	timeoutText := defaultWebTimeout
	if err := starlark.UnpackArgs("web.search", args, kwargs, "query", &query, "limit?", &limit, "timeout?", &timeoutText); err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return starlarkValueAndErr(starlark.NewList(nil), fmt.Errorf("web.search: query is required"))
	}
	timeout, err := parseWebTimeout("web.search", timeoutText)
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	if err := s.consumeMethodQuota("web.search"); err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	outcome, err := s.executeActionNow(action.NewWebAction(action.WebPayload{
		Method:    "search",
		Query:     query,
		Limit:     limit,
		TimeoutMS: int64(timeout / time.Millisecond),
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), err)
	}
	results, err := starlarkWebResultsValue(outcome.outputValue("results"))
	if err != nil {
		return starlarkValueAndErr(starlark.NewList(nil), fmt.Errorf("web.search: invalid results: %w", err))
	}
	return starlarkValueAndErr(results, errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinWebFetch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawURL string
	timeoutText := defaultWebTimeout
	maxChars := defaultWebFetchMaxChars
	if err := starlark.UnpackArgs("web.fetch", args, kwargs, "url", &rawURL, "timeout?", &timeoutText, "max_chars?", &maxChars); err != nil {
		return nil, err
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return starlarkValueAndErr(starlark.NewDict(0), fmt.Errorf("web.fetch: url is required"))
	}
	timeout, err := parseWebTimeout("web.fetch", timeoutText)
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	if err := s.consumeMethodQuota("web.fetch"); err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	outcome, err := s.executeActionNow(action.NewWebAction(action.WebPayload{
		Method:    "fetch",
		URL:       rawURL,
		MaxChars:  maxChars,
		TimeoutMS: int64(timeout / time.Millisecond),
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), err)
	}
	page, err := starlarkWebPageValue(outcome.outputValue("page"))
	if err != nil {
		return starlarkValueAndErr(starlark.NewDict(0), fmt.Errorf("web.fetch: invalid page: %w", err))
	}
	return starlarkValueAndErr(page, errStringAsError(outcome.errString()))
}

func parseWebTimeout(method, value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = defaultWebTimeout
	}
	timeout, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid timeout %q: %w", method, value, err)
	}
	if timeout <= 0 {
		return 0, fmt.Errorf("%s: timeout must be > 0", method)
	}
	return timeout, nil
}

func starlarkWebResultsValue(raw any) (starlark.Value, error) {
	items, err := mapSliceFromAny(raw)
	if err != nil {
		return nil, err
	}
	values := make([]starlark.Value, 0, len(items))
	for _, item := range items {
		dict, err := starlarkWebDict(item)
		if err != nil {
			return nil, err
		}
		values = append(values, dict)
	}
	return starlark.NewList(values), nil
}

func starlarkWebPageValue(raw any) (starlark.Value, error) {
	item, err := mapFromAny(raw)
	if err != nil {
		return nil, err
	}
	return starlarkWebDict(item)
}

func starlarkWebDict(item map[string]any) (*starlark.Dict, error) {
	dict := starlark.NewDict(len(item))
	for _, key := range sortedMapKeys(item) {
		value, err := starlarkValueFromAny(item[key])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if err := dict.SetKey(starlark.String(key), value); err != nil {
			return nil, err
		}
	}
	return dict, nil
}

func mapSliceFromAny(raw any) ([]map[string]any, error) {
	switch value := raw.(type) {
	case []map[string]any:
		return append([]map[string]any(nil), value...), nil
	case []any:
		out := make([]map[string]any, 0, len(value))
		for _, item := range value {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("expected map items")
			}
			out = append(out, m)
		}
		return out, nil
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("expected list")
	}
}

func mapFromAny(raw any) (map[string]any, error) {
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected map")
	}
	return m, nil
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func starlarkValueFromAny(raw any) (starlark.Value, error) {
	switch value := raw.(type) {
	case nil:
		return starlark.None, nil
	case string:
		return starlark.String(value), nil
	case bool:
		return starlark.Bool(value), nil
	case int:
		return starlark.MakeInt(value), nil
	case int32:
		return starlark.MakeInt(int(value)), nil
	case int64:
		return starlark.MakeInt64(value), nil
	case float64:
		return starlark.Float(value), nil
	case []string:
		items := make([]starlark.Value, 0, len(value))
		for _, item := range value {
			items = append(items, starlark.String(item))
		}
		return starlark.NewList(items), nil
	case []any:
		items := make([]starlark.Value, 0, len(value))
		for _, item := range value {
			converted, err := starlarkValueFromAny(item)
			if err != nil {
				return nil, err
			}
			items = append(items, converted)
		}
		return starlark.NewList(items), nil
	case map[string]any:
		return starlarkWebDict(value)
	default:
		return nil, fmt.Errorf("unsupported value type %T", raw)
	}
}
