package tool

import (
	"context"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"
)

func TestWebSearchParsesResults(t *testing.T) {
	redirectURL := "https://pkg.go.dev/context"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			if got := strings.TrimSpace(r.URL.Query().Get("q")); got != "golang context" {
				t.Fatalf("query=%q", got)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`
				<html><body>
					<div class="results">
						<a class="result__a" href="https://duckduckgo.com/l/?uddg=` + neturl.QueryEscape(redirectURL) + `">Go context package</a>
						<div class="result__snippet">Package context carries deadlines and cancellation signals.</div>
						<a class="result__a" href="https://go.dev/doc/">Go documentation</a>
						<div class="result__snippet">Official Go documentation site.</div>
					</div>
				</body></html>
			`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	web := Web{Client: server.Client(), SearchURL: server.URL + "/search", UserAgent: "nox-test"}
	res, err := web.Run(context.Background(), Request{
		ID:   "web-1",
		Name: "web",
		Input: map[string]any{
			"operation": "search",
			"query":     "golang context",
			"limit":     2,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok result, got %q", res.Error)
	}
	results, ok := res.Output["results"].([]map[string]any)
	if !ok || len(results) != 2 {
		t.Fatalf("results=%#v", res.Output["results"])
	}
	if got := results[0]["url"]; got != redirectURL {
		t.Fatalf("first url=%#v want %q", got, redirectURL)
	}
	if got := results[0]["title"]; got != "Go context package" {
		t.Fatalf("first title=%#v", got)
	}
	if got := results[0]["snippet"]; got != "Package context carries deadlines and cancellation signals." {
		t.Fatalf("first snippet=%#v", got)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "1. Go context package") || !strings.Contains(display, redirectURL) {
		t.Fatalf("display=%q", display)
	}
}

func TestWebFetchExtractsReadablePageContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`
				<html>
					<head>
						<title>Example Page</title>
						<style>.hidden { display:none; }</style>
						<script>console.log("ignore me")</script>
					</head>
					<body>
						<h1>Example Page</h1>
						<p>Hello <strong>world</strong>.</p>
						<div>Current details matter.</div>
					</body>
				</html>
			`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	web := Web{Client: server.Client(), UserAgent: "nox-test"}
	res, err := web.Run(context.Background(), Request{
		ID:   "web-2",
		Name: "web",
		Input: map[string]any{
			"operation": "fetch",
			"url":       server.URL + "/page",
			"max_chars": 80,
		},
	}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected ok result, got %q", res.Error)
	}
	page, ok := res.Output["page"].(map[string]any)
	if !ok {
		t.Fatalf("page=%#v", res.Output["page"])
	}
	if got := page["title"]; got != "Example Page" {
		t.Fatalf("title=%#v", got)
	}
	content, _ := page["content"].(string)
	if !strings.Contains(content, "Hello world.") || !strings.Contains(content, "Current details matter.") {
		t.Fatalf("content=%q", content)
	}
	if strings.Contains(content, "ignore me") {
		t.Fatalf("content should strip scripts, got %q", content)
	}
	display, _ := res.Output["display"].(string)
	if !strings.Contains(display, "status_code: 200") || !strings.Contains(display, "Example Page") {
		t.Fatalf("display=%q", display)
	}
}

func TestWebSearchHonorsInputTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><a class="result__a" href="https://go.dev/">Go</a></body></html>`))
	}))
	defer server.Close()

	web := Web{Client: server.Client(), SearchURL: server.URL, UserAgent: "nox-test"}
	start := time.Now()
	res, err := web.Run(context.Background(), Request{
		ID:   "web-timeout-search",
		Name: "web",
		Input: map[string]any{
			"operation":  "search",
			"query":      "golang",
			"timeout_ms": int64(40),
		},
	}, nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.OK {
		t.Fatalf("expected timeout result, got ok output=%#v", res.Output)
	}
	if !strings.Contains(res.Error, context.DeadlineExceeded.Error()) {
		t.Fatalf("expected deadline exceeded, got err=%q", res.Error)
	}
	if elapsed >= 100*time.Millisecond {
		t.Fatalf("expected timeout before handler completed, elapsed=%v", elapsed)
	}
}
