package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/media"
)

func TestComplete_UsesRequestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"object":"chat.completion",
			"created":1741680000,
			"model":"gpt-4o-mini",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()

	start := time.Now()
	_, err := c.Complete(context.Background(), llm.Request{
		ID:       "test",
		Model:    "gpt-4o-mini",
		Messages: []llm.Message{content.NewTextMessage("user", "hello")},
		Timeout:  50 * time.Millisecond,
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	if elapsed >= 150*time.Millisecond {
		t.Fatalf("elapsed = %s, want request timeout to abort before server responds", elapsed)
	}
}

func TestComplete_SendsExplicitZeroTemperature(t *testing.T) {
	var captured struct {
		Temperature *float64 `json:"temperature"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"object":"chat.completion",
			"created":1741680000,
			"model":"gpt-4o-mini",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()

	_, err := c.Complete(context.Background(), llm.Request{
		ID:          "test",
		Model:       "gpt-4o-mini",
		Messages:    []llm.Message{content.NewTextMessage("user", "hello")},
		Temperature: 0,
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if captured.Temperature == nil || *captured.Temperature != 0 {
		t.Fatalf("temperature = %#v, want explicit 0", captured.Temperature)
	}
}

func TestComplete_ResponsesProtocolUsesResponsesEndpoint(t *testing.T) {
	var (
		requestPath string
		captured    struct {
			Model           string `json:"model"`
			MaxOutputTokens int    `json:"max_output_tokens"`
			PromptCacheKey  string `json:"prompt_cache_key"`
			Metadata        any    `json:"metadata"`
			Input           []struct {
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath = r.URL.Path
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp_test",
			"model":"gpt-4.1-mini",
			"output":[{"type":"message","status":"completed","content":[{"type":"output_text","text":"hello from responses"}]}],
			"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}
		}`))
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.Protocol = "responses"

	resp, err := c.Complete(context.Background(), llm.Request{
		ID:        "test",
		Model:     "gpt-4.1-mini",
		Protocol:  "responses",
		MaxTokens: 128,
		Metadata: map[string]any{
			"session_id": 42,
		},
		Messages: []llm.Message{
			content.NewTextMessage("developer", "follow the runtime protocol"),
			content.NewTextMessage("assistant", "previous assistant context"),
			content.NewTextMessage("user", "hello"),
		},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if requestPath != "/responses" {
		t.Fatalf("path = %q, want /responses", requestPath)
	}
	if captured.Model != "gpt-4.1-mini" || captured.MaxOutputTokens != 128 {
		t.Fatalf("unexpected request payload: %#v", captured)
	}
	if captured.PromptCacheKey != "session:42" {
		t.Fatalf("prompt_cache_key = %q, want session:42", captured.PromptCacheKey)
	}
	if captured.Metadata != nil {
		t.Fatalf("responses request should omit metadata for gateway compatibility, got %#v", captured.Metadata)
	}
	if len(captured.Input) != 3 || captured.Input[0].Role != "developer" || captured.Input[1].Role != "assistant" || captured.Input[2].Role != "user" {
		t.Fatalf("unexpected input roles: %#v", captured.Input)
	}
	if len(captured.Input[1].Content) != 1 || captured.Input[1].Content[0].Type != "output_text" || captured.Input[1].Content[0].Text != "previous assistant context" {
		t.Fatalf("unexpected assistant content: %#v", captured.Input)
	}
	if len(captured.Input[2].Content) != 1 || captured.Input[2].Content[0].Type != "input_text" || captured.Input[2].Content[0].Text != "hello" {
		t.Fatalf("unexpected input content: %#v", captured.Input)
	}
	if resp.Text != "hello from responses" {
		t.Fatalf("text = %q, want hello from responses", resp.Text)
	}
	if resp.FinishReason != "completed" {
		t.Fatalf("finish reason = %q, want completed", resp.FinishReason)
	}
	if resp.Usage.PromptTokens != 3 || resp.Usage.OutputTokens != 4 || resp.Usage.TotalTokens != 7 {
		t.Fatalf("unexpected usage: %#v", resp.Usage)
	}
}

func TestStream_ResponsesProtocolUsesResponsesStreamingEndpoint(t *testing.T) {
	var (
		requestPath string
		requestBody map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath = r.URL.Path
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Join([]string{
			"event: response.output_text.delta",
			`data: {"type":"response.output_text.delta","sequence_number":1,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"hello "}`,
			"",
			"event: response.output_text.delta",
			`data: {"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"world"}`,
			"",
			"event: response.completed",
			`data: {"type":"response.completed","sequence_number":3,"response":{"id":"resp_123","model":"gpt-5.4","status":"completed","output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"hello world","annotations":[]}]}],"usage":{"input_tokens":3,"input_tokens_details":{"cached_tokens":0},"output_tokens":2,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":5}}}`,
			"",
		}, "\n")))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.Protocol = "responses"

	stream, err := c.Stream(context.Background(), llm.Request{
		ID:       "test-stream",
		Model:    "gpt-5.4",
		Protocol: "responses",
		Metadata: map[string]any{
			"session_id": 99,
		},
		Messages: []llm.Message{
			content.NewTextMessage("developer", "follow the runtime protocol"),
			content.NewTextMessage("assistant", "previous assistant context"),
			content.NewTextMessage("user", "hello"),
		},
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()

	delta1, err := stream.Recv(context.Background())
	if err != nil {
		t.Fatalf("Recv() first delta error = %v", err)
	}
	if delta1.Text != "hello " {
		t.Fatalf("first delta = %q, want hello ", delta1.Text)
	}

	delta2, err := stream.Recv(context.Background())
	if err != nil {
		t.Fatalf("Recv() second delta error = %v", err)
	}
	if delta2.Text != "world" {
		t.Fatalf("second delta = %q, want world", delta2.Text)
	}

	if _, err := stream.Recv(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv() final error = %v, want EOF", err)
	}

	finaler, ok := stream.(llm.StreamFinalResponse)
	if !ok {
		t.Fatal("stream does not expose final response")
	}
	final, ok := finaler.FinalResponse()
	if !ok {
		t.Fatal("FinalResponse() = not available")
	}
	if final.ID == "" || final.Model != "gpt-5.4" || final.Text != "hello world" {
		t.Fatalf("unexpected final response: %#v", final)
	}
	if requestPath != "/responses" {
		t.Fatalf("path = %q, want /responses", requestPath)
	}
	if _, ok := requestBody["metadata"]; ok {
		t.Fatalf("responses streaming request should omit metadata for gateway compatibility, got %#v", requestBody["metadata"])
	}
	if got, ok := requestBody["prompt_cache_key"].(string); !ok || got != "session:99" {
		t.Fatalf("prompt_cache_key = %#v, want session:99", requestBody["prompt_cache_key"])
	}
	if streamValue, ok := requestBody["stream"].(bool); !ok || !streamValue {
		t.Fatalf("stream flag = %#v, want true", requestBody["stream"])
	}
	input, ok := requestBody["input"].([]any)
	if !ok || len(input) != 3 {
		t.Fatalf("input = %#v, want three messages", requestBody["input"])
	}
	assistantMsg, ok := input[1].(map[string]any)
	if !ok {
		t.Fatalf("assistant message = %#v", input[1])
	}
	assistantContent, ok := assistantMsg["content"].([]any)
	if !ok || len(assistantContent) != 1 {
		t.Fatalf("assistant content = %#v", assistantMsg["content"])
	}
	assistantText, ok := assistantContent[0].(map[string]any)
	if !ok || assistantText["type"] != "output_text" || assistantText["text"] != "previous assistant context" {
		t.Fatalf("assistant text content = %#v", assistantContent[0])
	}
	userMsg, ok := input[2].(map[string]any)
	if !ok {
		t.Fatalf("user message = %#v", input[2])
	}
	userContent, ok := userMsg["content"].([]any)
	if !ok || len(userContent) != 1 {
		t.Fatalf("user content = %#v", userMsg["content"])
	}
	userText, ok := userContent[0].(map[string]any)
	if !ok || userText["type"] != "input_text" || userText["text"] != "hello" {
		t.Fatalf("user text content = %#v", userContent[0])
	}
}

func TestResponsesPromptCacheKey_PrefersExplicitMetadataKey(t *testing.T) {
	c := New("test-key")
	got := c.responsesPromptCacheKey(llm.Request{
		Metadata: map[string]any{
			"prompt_cache_key": "stable-user-7",
			"session_id":       42,
		},
	})
	if got != "stable-user-7" {
		t.Fatalf("responsesPromptCacheKey() = %q, want stable-user-7", got)
	}
}

func TestComplete_ResponsesProtocolUsesInputFileForPDF(t *testing.T) {
	var captured struct {
		Input []struct {
			Role    string `json:"role"`
			Content []struct {
				Type     string `json:"type"`
				FileData string `json:"file_data"`
				Filename string `json:"filename"`
			} `json:"content"`
		} `json:"input"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp_test",
			"model":"gpt-4o-mini",
			"output":[{"type":"message","status":"completed","content":[{"type":"output_text","text":"ok"}]}],
			"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}
		}`))
	}))
	defer srv.Close()

	workspace := t.TempDir()
	store := media.NewStore(workspace)
	if store == nil {
		t.Fatal("expected media store")
	}
	meta, err := store.ImportBytes("spec.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"))
	if err != nil {
		t.Fatalf("ImportBytes() error = %v", err)
	}

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.Protocol = "responses"
	c.SetAssetStore(store)

	_, err = c.Complete(context.Background(), llm.Request{
		ID:       "test",
		Model:    "gpt-4o-mini",
		Protocol: "responses",
		Messages: []llm.Message{{
			Role: "user",
			Parts: []content.Part{
				content.FilePart(meta.ID, "application/pdf", "spec.pdf"),
			},
		}},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if len(captured.Input) != 1 || len(captured.Input[0].Content) != 1 {
		t.Fatalf("unexpected input payload: %#v", captured.Input)
	}
	item := captured.Input[0].Content[0]
	if item.Type != "input_file" {
		t.Fatalf("content type = %q, want input_file", item.Type)
	}
	if item.Filename != "spec.pdf" {
		t.Fatalf("filename = %q, want spec.pdf", item.Filename)
	}
	if !strings.HasPrefix(item.FileData, "data:application/pdf;base64,") {
		t.Fatalf("file_data = %q, want data URL prefix", item.FileData)
	}
}

func TestComplete_ChatCompletionsRejectsNonTextPartsWithoutMaterialization(t *testing.T) {
	workspace := t.TempDir()
	store := media.NewStore(workspace)
	if store == nil {
		t.Fatal("expected media store")
	}
	imageMeta, err := store.ImportBytes("chart.png", []byte("not-a-real-png-but-ok-for-detect"))
	if err != nil {
		t.Fatalf("ImportBytes(image) error = %v", err)
	}
	fileMeta, err := store.ImportBytes("notes.txt", []byte("hello from attachment\nsecond line"))
	if err != nil {
		t.Fatalf("ImportBytes(file) error = %v", err)
	}

	c := New("test-key")
	c.Protocol = "chat.completions"
	c.SetAssetStore(store)

	_, err = c.Complete(context.Background(), llm.Request{
		ID:    "test",
		Model: "gpt-4o-mini",
		Messages: []llm.Message{{
			Role: "user",
			Parts: []content.Part{
				content.TextPart("please inspect these attachments"),
				content.ImagePart(imageMeta.ID, imageMeta.MIMEType, "auto", "chart.png"),
				content.FilePart(fileMeta.ID, fileMeta.MIMEType, "notes.txt"),
			},
		}},
	})
	if err == nil {
		t.Fatal("expected error for non-text chat.completions input")
	}
	if !strings.Contains(err.Error(), "unsupported image part") {
		t.Fatalf("error = %v, want unsupported image part", err)
	}
}

func TestMediaCapabilities_ResponsesProtocolSupportsFilesAndNativePDFByModel(t *testing.T) {
	workspace := t.TempDir()
	store := media.NewStore(workspace)
	if store == nil {
		t.Fatal("expected media store")
	}
	if err := store.Ensure(); err != nil {
		t.Fatalf("Ensure() error = %v", err)
	}

	c := New("test-key")
	c.SetAssetStore(store)
	c.Protocol = "responses"

	got := c.MediaCapabilities(llm.Request{Model: "gpt-4o-mini", Protocol: "responses"})
	if !got.Images || !got.Files || !got.NativePDF || !got.StreamingWithMedia {
		t.Fatalf("unexpected capabilities for gpt-4o-mini responses: %#v", got)
	}

	got = c.MediaCapabilities(llm.Request{Model: "legacy-text-only", Protocol: "chat.completions"})
	if got.Images || got.Files || got.NativePDF || got.StreamingWithMedia {
		t.Fatalf("unexpected capabilities for chat.completions: %#v", got)
	}
}

func TestComplete_ChatCompletionsRejectsPDFWithoutMaterialization(t *testing.T) {
	workspace := t.TempDir()
	store := media.NewStore(workspace)
	if store == nil {
		t.Fatal("expected media store")
	}
	meta, err := store.ImportBytes("sample.pdf", []byte(minimalTestPDF("Hello PDF fallback")))
	if err != nil {
		t.Fatalf("ImportBytes(pdf) error = %v", err)
	}

	c := New("test-key")
	c.Protocol = "chat.completions"
	c.SetAssetStore(store)

	_, err = c.Complete(context.Background(), llm.Request{
		ID:    "test",
		Model: "gpt-4o-mini",
		Messages: []llm.Message{{
			Role: "user",
			Parts: []content.Part{
				content.FilePart(meta.ID, "application/pdf", "sample.pdf"),
			},
		}},
	})
	if err == nil {
		t.Fatal("expected error for raw PDF chat.completions input")
	}
	if !strings.Contains(err.Error(), "unsupported file part") {
		t.Fatalf("error = %v, want unsupported file part", err)
	}
}

func TestComplete_ChatCompletionsRejectsDetailedPDFWithoutMaterialization(t *testing.T) {
	workspace := t.TempDir()
	store := media.NewStore(workspace)
	if store == nil {
		t.Fatal("expected media store")
	}
	meta, err := store.ImportBytes("sample.pdf", []byte(minimalTestPDFPages(
		strings.Repeat("Page one text ", 220),
		strings.Repeat("Page two text ", 220),
		strings.Repeat("Page three text ", 220),
		strings.Repeat("Page four text ", 220),
		strings.Repeat("Page five text ", 220),
	)))
	if err != nil {
		t.Fatalf("ImportBytes(pdf) error = %v", err)
	}

	c := New("test-key")
	c.Protocol = "chat.completions"
	c.SetAssetStore(store)

	_, err = c.Complete(context.Background(), llm.Request{
		ID:    "test",
		Model: "gpt-4o-mini",
		Messages: []llm.Message{{
			Role: "user",
			Parts: []content.Part{
				{
					Type:     content.PartTypeFile,
					AssetID:  meta.ID,
					MIMEType: "application/pdf",
					Name:     "sample.pdf",
					Detail:   "low",
				},
			},
		}},
	})
	if err == nil {
		t.Fatal("expected error for detailed PDF chat.completions input")
	}
	if !strings.Contains(err.Error(), "unsupported file part") {
		t.Fatalf("error = %v, want unsupported file part", err)
	}
}

func TestStream_ResponsesProtocolSendsMediaContentParts(t *testing.T) {
	var captured struct {
		Input []struct {
			Role    string `json:"role"`
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL string `json:"image_url"`
				Detail   string `json:"detail"`
				FileData string `json:"file_data"`
				Filename string `json:"filename"`
			} `json:"content"`
		} `json:"input"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Join([]string{
			"event: response.completed",
			`data: {"type":"response.completed","sequence_number":1,"response":{"id":"resp_123","model":"gpt-5.4","status":"completed","output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"ok","annotations":[]}]}],"usage":{"input_tokens":3,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":4}}}`,
			"",
		}, "\n")))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	store := media.NewStore(workspace)
	if store == nil {
		t.Fatal("expected media store")
	}
	imageMeta, err := store.ImportBytes("chart.png", []byte("not-a-real-png-but-ok-for-detect"))
	if err != nil {
		t.Fatalf("ImportBytes(image) error = %v", err)
	}
	fileMeta, err := store.ImportBytes("spec.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"))
	if err != nil {
		t.Fatalf("ImportBytes(file) error = %v", err)
	}

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.Protocol = "responses"
	c.SetAssetStore(store)

	stream, err := c.Stream(context.Background(), llm.Request{
		ID:       "test-stream-media",
		Model:    "gpt-5.4",
		Protocol: "responses",
		Stream:   true,
		Messages: []llm.Message{{
			Role: "user",
			Parts: []content.Part{
				content.TextPart("inspect"),
				content.ImagePart(imageMeta.ID, imageMeta.MIMEType, "auto", "chart.png"),
				content.FilePart(fileMeta.ID, "application/pdf", "spec.pdf"),
			},
		}, {
			Role: "assistant",
			Parts: []content.Part{
				content.TextPart("previous assistant context"),
			},
		}},
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()
	if _, err := stream.Recv(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv() error = %v, want EOF after completed event", err)
	}
	if len(captured.Input) != 2 || len(captured.Input[0].Content) != 3 || len(captured.Input[1].Content) != 1 {
		t.Fatalf("unexpected input payload: %#v", captured.Input)
	}
	if captured.Input[0].Content[0].Type != "input_text" || captured.Input[0].Content[0].Text != "inspect" {
		t.Fatalf("unexpected text content: %#v", captured.Input[0].Content[0])
	}
	image := captured.Input[0].Content[1]
	if image.Type != "input_image" || image.Detail != "auto" || !strings.HasPrefix(image.ImageURL, "data:") {
		t.Fatalf("unexpected image content: %#v", image)
	}
	file := captured.Input[0].Content[2]
	if file.Type != "input_file" || file.Filename != "spec.pdf" || !strings.HasPrefix(file.FileData, "data:application/pdf;base64,") {
		t.Fatalf("unexpected file content: %#v", file)
	}
	assistant := captured.Input[1].Content[0]
	if captured.Input[1].Role != "assistant" || assistant.Type != "output_text" || assistant.Text != "previous assistant context" {
		t.Fatalf("unexpected assistant content: %#v", captured.Input[1])
	}
}

func minimalTestPDF(text string) string {
	return minimalTestPDFPages(text)
}

func minimalTestPDFPages(pages ...string) string {
	if len(pages) == 0 {
		pages = []string{""}
	}
	fontObjectNumber := 3 + len(pages)*2
	objects := make([]string, 0, fontObjectNumber)
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", pageKidsList(len(pages)), len(pages)),
	)
	for i, pageText := range pages {
		pageObjectNumber := 3 + i*2
		contentObjectNumber := pageObjectNumber + 1
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 144] /Contents %d 0 R /Resources << /Font << /F1 %d 0 R >> >> >>", contentObjectNumber, fontObjectNumber),
			pdfContentStreamObject(pageText),
		)
	}
	objects = append(objects, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefOffset := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n", len(objects)+1)
	b.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Root 1 0 R /Size %d >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return b.String()
}

func pageKidsList(pageCount int) string {
	kids := make([]string, 0, pageCount)
	for i := 0; i < pageCount; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 3+i*2))
	}
	return strings.Join(kids, " ")
}

func pdfContentStreamObject(text string) string {
	escaped := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(text)
	stream := "BT\n/F1 24 Tf\n72 72 Td\n(" + escaped + ") Tj\nET\n"
	return fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)
}
