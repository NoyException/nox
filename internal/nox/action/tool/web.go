package tool

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nox/internal/nox/action"
)

const (
	defaultWebSearchURL          = "https://html.duckduckgo.com/html/"
	defaultWebUserAgent          = "nox/0.1"
	defaultWebSearchLimit        = 5
	defaultWebFetchChars         = 12000
	webMaxBodyBytes        int64 = 2 << 20
	webProbeBodyBytes      int64 = 4096
	webProbeAttemptTimeout       = 1500 * time.Millisecond
)

var defaultWebFetchProbeURLs = []string{
	"https://example.com/",
	"https://example.org/",
	"https://example.net/",
}

var (
	webAnchorRegexp     = regexp.MustCompile(`(?is)<a\b([^>]*)>(.*?)</a>`)
	webSnippetRegexp    = regexp.MustCompile(`(?is)<(?:div|span|p|a)\b([^>]*)>(.*?)</(?:div|span|p|a)>`)
	webAttrRegexp       = regexp.MustCompile(`(?is)\b([a-zA-Z_:][a-zA-Z0-9_:\-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	webTitleRegexp      = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	webScriptRegexp     = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	webStyleRegexp      = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	webCommentRegexp    = regexp.MustCompile(`(?is)<!--.*?-->`)
	webBlockTagRegexp   = regexp.MustCompile(`(?is)</?(?:br|p|div|li|tr|td|th|h[1-6]|article|section|header|footer|pre|blockquote|ul|ol|table)[^>]*>`)
	webTagRegexp        = regexp.MustCompile(`(?is)<[^>]+>`)
	webWhitespaceRegexp = regexp.MustCompile(`[ \t\f\v]+`)
	webPunctSpaceRegexp = regexp.MustCompile(`\s+([.,!?;:])`)
	webNewlineRegexp    = regexp.MustCompile(`\n{3,}`)
)

type Web struct {
	Client        *http.Client
	SearchURL     string
	FetchProbeURL string
	UserAgent     string
}

func NewWebForRuntime() Web {
	return Web{}
}

func (w Web) Availability(ctx context.Context) []Availability {
	searchURL := strings.TrimSpace(w.SearchURL)
	if searchURL == "" {
		searchURL = defaultWebSearchURL
	}
	checkedAt := time.Now().UTC()
	probeCtx := ctx
	if probeCtx == nil {
		probeCtx = context.Background()
	}
	if _, ok := probeCtx.Deadline(); !ok {
		var cancel context.CancelFunc
		probeCtx, cancel = context.WithTimeout(probeCtx, 5*time.Second)
		defer cancel()
	}
	searchAvailable := true
	searchSummary := "search endpoint reachable"
	searchBaseURL, err := neturl.Parse(searchURL)
	if err != nil {
		searchAvailable = false
		searchSummary = "invalid search url: " + err.Error()
	} else if probeURL := strings.TrimSpace(searchBaseURL.String()); probeURL == "" {
		searchAvailable = false
		searchSummary = "empty search url"
	} else if err := w.probeRequest(probeCtx, probeURL); err != nil {
		searchAvailable = false
		searchSummary = err.Error()
	}

	fetchAvailable := true
	fetchSummary := "fetch endpoint reachable"
	fetchProbeURLs := defaultWebFetchProbeURLs
	if customProbe := strings.TrimSpace(w.FetchProbeURL); customProbe != "" {
		fetchProbeURLs = []string{customProbe}
	}
	fetchAvailable = false
	if err := w.probeAny(probeCtx, fetchProbeURLs); err == nil {
		fetchAvailable = true
		fetchSummary = "fetch endpoint reachable"
	} else {
		fetchSummary = err.Error()
	}

	return []Availability{
		{Name: "web.search", Tool: "web", Operation: "search", Available: searchAvailable, Summary: searchSummary, CheckedAt: checkedAt.Format(time.RFC3339)},
		{Name: "web.fetch", Tool: "web", Operation: "fetch", Available: fetchAvailable, Summary: fetchSummary, CheckedAt: checkedAt.Format(time.RFC3339)},
	}
}

func (Web) Spec() Spec {
	return Spec{
		Name:        "web",
		Description: "detached web capability for search and page fetch",
		Operations: []OperationSpec{
			{
				Name:        "search",
				Description: "Search the web for current pages.",
				InputSchema: `{"operation":"search","query":"golang context deadline exceeded","limit":5}`,
			},
			{
				Name:        "fetch",
				Description: "Fetch and extract one web page.",
				InputSchema: `{"operation":"fetch","url":"https://go.dev/doc/","max_chars":12000}`,
			},
		},
		Methods: []OperationSpec{
			{
				Name:        "search",
				Description: "Search the web for current pages.",
				InputSchema: `{"operation":"search","query":"golang context deadline exceeded","limit":5}`,
			},
			{
				Name:        "fetch",
				Description: "Fetch and extract one web page.",
				InputSchema: `{"operation":"fetch","url":"https://go.dev/doc/","max_chars":12000}`,
			},
		},
	}
}

func (Web) RequiresNetwork(_ string, _ map[string]any) bool {
	return true
}

func (w Web) Start(ctx context.Context, req StartRequest) (State, error) {
	state := State{
		ActionID: req.ActionID,
		Name:     req.Name,
		Status:   StatusCompleted,
		Snapshot: map[string]any{"input": CloneMap(req.Input)},
	}
	return w.Update(ctx, state, ControlRequest{ActionID: req.ActionID})
}

func (w Web) Cancel(_ context.Context, state State, _ ControlRequest) (State, error) {
	state.Status = StatusCancelled
	state.Summary = "web action cancelled"
	return state, nil
}

func (w Web) Update(ctx context.Context, state State, req ControlRequest) (State, error) {
	input, _ := state.Snapshot["input"].(map[string]any)
	input = CloneMap(input)
	if len(req.Input) > 0 {
		for k, v := range req.Input {
			input[k] = v
		}
	}

	op := strings.ToLower(strings.TrimSpace(firstNonEmptyWebString(input["operation"], input["method"])))
	if op == "" {
		state.Status = StatusErrored
		state.Error = "web.input.operation is required"
		state.Summary = state.Error
		return state, nil
	}

	requestCtx := ctx
	if timeout, ok := webTimeoutFromInput(input); ok {
		var cancel context.CancelFunc
		requestCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var next map[string]any
	var summary string
	var err error
	switch op {
	case "search":
		next, summary, err = w.search(requestCtx, input)
	case "fetch":
		next, summary, err = w.fetch(requestCtx, input)
	default:
		err = fmt.Errorf("unsupported web operation %q", op)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			state.Status = StatusTimedOut
		} else {
			state.Status = StatusErrored
		}
		state.Error = err.Error()
		state.Summary = err.Error()
		state.Snapshot = map[string]any{
			"input":     CloneMap(input),
			"operation": op,
		}
		return state, nil
	}
	state.Status = StatusCompleted
	state.Error = ""
	state.Summary = summary
	state.RenderKey = webRenderKey(op, firstNonEmptyWebString(next["query"], next["url"]))
	state.Snapshot = next
	state.Result = map[string]any{"render_key": state.RenderKey}
	return state, nil
}

func (w Web) Status(ctx context.Context, state State, req ControlRequest) (State, error) {
	return w.Update(ctx, state, req)
}

func (w Web) Render(state State) (action.Rendered, error) {
	output := CloneMap(state.Snapshot)
	display := firstNonEmptyWebString(output["display"])
	if output == nil {
		output = map[string]any{}
	}
	output["display"] = display
	return action.Rendered{
		ActionID:  state.ActionID,
		RenderKey: state.RenderKey,
		Summary:   strings.TrimSpace(state.Summary),
		Display:   display,
		Output:    output,
	}, nil
}

func (w Web) Run(ctx context.Context, req Request, _ func(delta string)) (Result, error) {
	return RunDetached(w, ctx, req)
}

func (w Web) search(ctx context.Context, input map[string]any) (map[string]any, string, error) {
	query := strings.TrimSpace(firstNonEmptyWebString(input["query"]))
	if query == "" {
		return nil, "", fmt.Errorf("web.search requires query")
	}
	limit := defaultWebSearchLimit
	if value, ok := numberToInt(input["limit"]); ok && value > 0 {
		limit = value
	}
	if limit > 10 {
		limit = 10
	}

	searchURL := strings.TrimSpace(w.SearchURL)
	if searchURL == "" {
		searchURL = defaultWebSearchURL
	}
	baseURL, err := neturl.Parse(searchURL)
	if err != nil {
		return nil, "", err
	}
	params := baseURL.Query()
	params.Set("q", query)
	baseURL.RawQuery = params.Encode()

	body, finalURL, _, err := w.doRequest(ctx, baseURL.String())
	if err != nil {
		return nil, "", err
	}
	results := parseWebSearchResults(string(body), finalURL, limit)
	snapshot := map[string]any{
		"input":        CloneMap(input),
		"operation":    "search",
		"query":        query,
		"source_url":   finalURL.String(),
		"result_count": len(results),
		"results":      encodeWebSearchResults(results),
	}
	snapshot["display"] = renderWebSearchDisplay(query, results)
	return snapshot, fmt.Sprintf("web.search %q -> %d result(s)", query, len(results)), nil
}

func (w Web) fetch(ctx context.Context, input map[string]any) (map[string]any, string, error) {
	rawURL := strings.TrimSpace(firstNonEmptyWebString(input["url"]))
	if rawURL == "" {
		return nil, "", fmt.Errorf("web.fetch requires url")
	}
	maxChars := defaultWebFetchChars
	if value, ok := numberToInt(input["max_chars"]); ok && value > 0 {
		maxChars = value
	}

	body, finalURL, resp, err := w.doRequest(ctx, rawURL)
	if err != nil {
		return nil, "", err
	}
	title := extractHTMLTitle(string(body))
	content := clipWebText(cleanHTMLText(string(body)), maxChars)
	page := map[string]any{
		"url":          rawURL,
		"final_url":    finalURL.String(),
		"title":        title,
		"status_code":  resp.StatusCode,
		"content_type": strings.TrimSpace(resp.Header.Get("Content-Type")),
		"content":      content,
	}
	snapshot := map[string]any{
		"input":     CloneMap(input),
		"operation": "fetch",
		"url":       rawURL,
		"page":      page,
	}
	snapshot["display"] = renderWebFetchDisplay(page)
	summaryTitle := title
	if summaryTitle == "" {
		summaryTitle = finalURL.String()
	}
	return snapshot, "web.fetch " + summaryTitle, nil
}

func (w Web) doRequest(ctx context.Context, rawURL string) ([]byte, *neturl.URL, *http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	req.Header.Set("User-Agent", w.userAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := w.httpClient().Do(req)
	if err != nil {
		return nil, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, webMaxBodyBytes))
	if err != nil {
		return nil, nil, nil, err
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, resp.Request.URL, resp, fmt.Errorf("web request failed: %s", resp.Status)
	}
	return body, resp.Request.URL, resp, nil
}

func (w Web) probeRequest(ctx context.Context, rawURL string) error {
	if err := w.probeRequestWithMethod(ctx, rawURL, http.MethodHead); err == nil {
		return nil
	}
	return w.probeRequestWithMethod(ctx, rawURL, http.MethodGet)
}

func (w Web) probeAny(ctx context.Context, candidates []string) error {
	probeURLs := make([]string, 0, len(candidates))
	lastErr := ""
	for _, candidate := range candidates {
		fetchBaseURL, err := neturl.Parse(strings.TrimSpace(candidate))
		if err != nil {
			lastErr = "invalid fetch probe url: " + err.Error()
			continue
		}
		probeURL := strings.TrimSpace(fetchBaseURL.String())
		if probeURL == "" {
			lastErr = "empty fetch probe url"
			continue
		}
		probeURLs = append(probeURLs, probeURL)
	}
	if len(probeURLs) == 0 {
		if lastErr == "" {
			lastErr = "empty fetch probe url"
		}
		return errors.New(lastErr)
	}
	if len(probeURLs) == 1 {
		return w.probeRequest(ctx, probeURLs[0])
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan error, len(probeURLs))
	for _, probeURL := range probeURLs {
		go func(rawURL string) {
			err := w.probeRequest(probeCtx, rawURL)
			if err == nil {
				cancel()
			}
			results <- err
		}(probeURL)
	}

	var finalErr error
	for range probeURLs {
		err := <-results
		if err == nil {
			return nil
		}
		finalErr = err
	}
	if finalErr != nil {
		return finalErr
	}
	return errors.New("fetch probe failed")
}

func webTimeoutFromInput(input map[string]any) (time.Duration, bool) {
	if input == nil {
		return 0, false
	}
	timeoutMS, ok := numberToInt64(input["timeout_ms"])
	if !ok || timeoutMS <= 0 {
		return 0, false
	}
	return time.Duration(timeoutMS) * time.Millisecond, true
}

func numberToInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case int:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case float64:
		return int64(v), true
	default:
		return 0, false
	}
}

func (w Web) httpClient() *http.Client {
	if w.Client != nil {
		return w.Client
	}
	return http.DefaultClient
}

func (w Web) probeHTTPClient() *http.Client {
	base := w.httpClient()
	clone := *base
	if transport := cloneTransport(base.Transport); transport != nil {
		transport.Proxy = http.ProxyFromEnvironment
		transport.DialContext = (&net.Dialer{
			Timeout:   3 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext
		transport.TLSHandshakeTimeout = 3 * time.Second
		transport.ResponseHeaderTimeout = 4 * time.Second
		transport.ExpectContinueTimeout = time.Second
		clone.Transport = transport
	}
	if clone.CheckRedirect == nil {
		clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		}
	}
	return &clone
}

func cloneTransport(base http.RoundTripper) *http.Transport {
	if base == nil {
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			return t.Clone()
		}
		return nil
	}
	if t, ok := base.(*http.Transport); ok {
		return t.Clone()
	}
	return nil
}

func (w Web) probeRequestWithMethod(ctx context.Context, rawURL, method string) error {
	attemptCtx, cancel := withProbeAttemptTimeout(ctx, webProbeAttemptTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(attemptCtx, method, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", w.userAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	if method == http.MethodGet {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", webProbeBodyBytes-1))
	}

	resp, err := w.probeHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if method == http.MethodGet {
		if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, webProbeBodyBytes)); err != nil {
			return err
		}
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("web request failed: %s", resp.Status)
	}
	return nil
}

func withProbeAttemptTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	if timeout <= 0 {
		return context.WithCancel(parent)
	}
	deadline := time.Now().Add(timeout)
	if parentDeadline, ok := parent.Deadline(); ok && parentDeadline.Before(deadline) {
		deadline = parentDeadline
	}
	return context.WithDeadline(parent, deadline)
}

func (w Web) userAgent() string {
	if ua := strings.TrimSpace(w.UserAgent); ua != "" {
		return ua
	}
	return defaultWebUserAgent
}

type webSearchResult struct {
	Rank    int
	Title   string
	URL     string
	Snippet string
}

func parseWebSearchResults(body string, baseURL *neturl.URL, limit int) []webSearchResult {
	if limit <= 0 {
		limit = defaultWebSearchLimit
	}
	matches := webAnchorRegexp.FindAllStringSubmatchIndex(body, -1)
	results := make([]webSearchResult, 0, min(limit, len(matches)))
	for i, match := range matches {
		if len(results) >= limit || len(match) < 6 {
			break
		}
		attrs := body[match[2]:match[3]]
		class := strings.ToLower(strings.TrimSpace(extractHTMLAttr(attrs, "class")))
		href := strings.TrimSpace(extractHTMLAttr(attrs, "href"))
		title := collapseWebWhitespace(cleanHTMLText(body[match[4]:match[5]]))
		if href == "" || title == "" || !looksLikeSearchResultAnchor(class, href) {
			continue
		}
		target := normalizeWebSearchURL(href, baseURL)
		if target == "" {
			continue
		}
		nextStart := len(body)
		if i+1 < len(matches) && len(matches[i+1]) >= 2 {
			nextStart = matches[i+1][0]
		}
		if windowEnd := match[1] + 1500; windowEnd < nextStart {
			nextStart = windowEnd
		}
		snippet := extractSearchSnippet(body[match[1]:nextStart])
		results = append(results, webSearchResult{
			Rank:    len(results) + 1,
			Title:   title,
			URL:     target,
			Snippet: snippet,
		})
	}
	return results
}

func looksLikeSearchResultAnchor(class, href string) bool {
	if strings.Contains(class, "result__a") || strings.Contains(class, "result-link") {
		return true
	}
	parsed, err := neturl.Parse(strings.TrimSpace(href))
	if err != nil {
		return false
	}
	if strings.TrimSpace(parsed.Query().Get("uddg")) != "" {
		return true
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

func normalizeWebSearchURL(raw string, baseURL *neturl.URL) string {
	raw = strings.TrimSpace(html.UnescapeString(raw))
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") && baseURL != nil {
		raw = baseURL.Scheme + ":" + raw
	}
	parsed, err := neturl.Parse(raw)
	if err != nil {
		return ""
	}
	if baseURL != nil {
		parsed = baseURL.ResolveReference(parsed)
	}
	if redirect := strings.TrimSpace(parsed.Query().Get("uddg")); redirect != "" {
		if decoded, err := neturl.QueryUnescape(redirect); err == nil && strings.TrimSpace(decoded) != "" {
			return decoded
		}
		return redirect
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	return parsed.String()
}

func extractSearchSnippet(window string) string {
	matches := webSnippetRegexp.FindAllStringSubmatch(window, -1)
	for _, match := range matches {
		if len(match) < 3 {
			continue
		}
		class := strings.ToLower(strings.TrimSpace(extractHTMLAttr(match[1], "class")))
		if !strings.Contains(class, "snippet") {
			continue
		}
		text := collapseWebWhitespace(cleanHTMLText(match[2]))
		if text != "" {
			return text
		}
	}
	return ""
}

func extractHTMLTitle(body string) string {
	match := webTitleRegexp.FindStringSubmatch(body)
	if len(match) < 2 {
		return ""
	}
	return collapseWebWhitespace(cleanHTMLText(match[1]))
}

func cleanHTMLText(body string) string {
	body = webCommentRegexp.ReplaceAllString(body, " ")
	body = webScriptRegexp.ReplaceAllString(body, " ")
	body = webStyleRegexp.ReplaceAllString(body, " ")
	body = webBlockTagRegexp.ReplaceAllString(body, "\n")
	body = webTagRegexp.ReplaceAllString(body, " ")
	body = html.UnescapeString(body)
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = collapseWebWhitespace(line)
		if line != "" {
			kept = append(kept, line)
		}
	}
	return webNewlineRegexp.ReplaceAllString(strings.Join(kept, "\n"), "\n\n")
}

func collapseWebWhitespace(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	text = webWhitespaceRegexp.ReplaceAllString(text, " ")
	return webPunctSpaceRegexp.ReplaceAllString(text, "$1")
}

func clipWebText(text string, maxChars int) string {
	text = strings.TrimSpace(text)
	if text == "" || maxChars <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= maxChars {
		return text
	}
	if maxChars <= 3 {
		return string(runes[:maxChars])
	}
	return string(runes[:maxChars-3]) + "..."
}

func extractHTMLAttr(raw, name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, match := range webAttrRegexp.FindAllStringSubmatch(raw, -1) {
		if len(match) < 5 || strings.ToLower(strings.TrimSpace(match[1])) != name {
			continue
		}
		for _, value := range match[2:] {
			value = strings.TrimSpace(value)
			if value != "" {
				return html.UnescapeString(value)
			}
		}
	}
	return ""
}

func renderWebSearchDisplay(query string, results []webSearchResult) string {
	if len(results) == 0 {
		return "query: " + query + "\n(no results)"
	}
	lines := []string{"query: " + query}
	for _, result := range results {
		lines = append(lines, fmt.Sprintf("%d. %s", result.Rank, result.Title))
		lines = append(lines, result.URL)
		if result.Snippet != "" {
			lines = append(lines, result.Snippet)
		}
	}
	return strings.Join(lines, "\n")
}

func renderWebFetchDisplay(page map[string]any) string {
	lines := make([]string, 0, 6)
	if title := strings.TrimSpace(firstNonEmptyWebString(page["title"])); title != "" {
		lines = append(lines, "title: "+title)
	}
	if finalURL := strings.TrimSpace(firstNonEmptyWebString(page["final_url"])); finalURL != "" {
		lines = append(lines, "url: "+finalURL)
	}
	if statusCode, ok := numberToInt(page["status_code"]); ok {
		lines = append(lines, fmt.Sprintf("status_code: %d", statusCode))
	}
	if contentType := strings.TrimSpace(firstNonEmptyWebString(page["content_type"])); contentType != "" {
		lines = append(lines, "content_type: "+contentType)
	}
	if content := strings.TrimSpace(firstNonEmptyWebString(page["content"])); content != "" {
		lines = append(lines, "")
		lines = append(lines, content)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func encodeWebSearchResults(results []webSearchResult) []map[string]any {
	if len(results) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(results))
	for _, result := range results {
		out = append(out, map[string]any{
			"rank":    result.Rank,
			"title":   result.Title,
			"url":     result.URL,
			"snippet": result.Snippet,
		})
	}
	return out
}

func webRenderKey(operation, target string) string {
	key := strings.TrimSpace(operation) + "\x00" + strings.TrimSpace(target)
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("web:%s:%x", strings.TrimSpace(operation), sum[:8])
}

func firstNonEmptyWebString(values ...any) string {
	for _, value := range values {
		if text, ok := value.(string); ok {
			text = strings.TrimSpace(text)
			if text != "" {
				return text
			}
		}
	}
	return ""
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func runeCount(text string) int {
	return utf8.RuneCountInString(text)
}
