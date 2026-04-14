package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	openaiapi "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	openairesponses "github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/nox/internal/nox/llm"
)

// Client adapts the official openai-go client to the local llm.Client interface.
// BaseURL is expected to already include any required version prefix, for example
// https://api.openai.com/v1.
type Client struct {
	APIKey    string
	BaseURL   string
	Protocol  string
	HTTP      *http.Client
	UserAgent string
	MapRole   func(role string) string
}

type responsesRequest struct {
	Model          string               `json:"model"`
	Input          []responsesInputItem `json:"input"`
	Temperature    *float64             `json:"temperature,omitempty"`
	TopP           *float64             `json:"top_p,omitempty"`
	MaxTokens      int                  `json:"max_output_tokens,omitempty"`
	PromptCacheKey string               `json:"prompt_cache_key,omitempty"`
	Stream         bool                 `json:"stream,omitempty"`
}

type responsesInputItem struct {
	Role    string                 `json:"role"`
	Content []responsesContentItem `json:"content"`
}

type responsesContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responsesResponse struct {
	ID         string                    `json:"id"`
	Model      string                    `json:"model"`
	Output     []responsesOutputItem     `json:"output"`
	Usage      responsesUsage            `json:"usage"`
	Incomplete responsesIncompleteDetail `json:"incomplete_details"`
}

type responsesOutputItem struct {
	Type    string                  `json:"type"`
	Status  string                  `json:"status"`
	Content []responsesContentBlock `json:"content"`
}

type responsesContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type responsesIncompleteDetail struct {
	Reason string `json:"reason"`
}

func New(apiKey string) *Client {
	return &Client{
		APIKey:    apiKey,
		BaseURL:   "https://api.openai.com/v1",
		Protocol:  "chat.completions",
		HTTP:      http.DefaultClient,
		UserAgent: "codex_cli_rs/0.77.0 (Windows 10.0.26100; x86_64) WindowsTerminal",
	}
}

func (c *Client) ProviderType() llm.ProviderType { return llm.ProviderTypeOpenAI }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	if c.protocol(req) == "responses" {
		return c.completeResponses(ctx, req)
	}
	client := c.buildClient()
	resp, err := client.Chat.Completions.New(ctx, c.newParams(req), c.requestOptions(req)...)
	if err != nil {
		return llm.Response{}, err
	}

	text := ""
	finish := ""
	if len(resp.Choices) > 0 {
		text = resp.Choices[0].Message.Content
		finish = resp.Choices[0].FinishReason
	}

	return llm.Response{
		ID:           req.ID,
		Provider:     c.ProviderType(),
		Model:        resp.Model,
		Text:         text,
		FinishReason: finish,
		Usage: llm.Usage{
			PromptTokens: int(resp.Usage.PromptTokens),
			OutputTokens: int(resp.Usage.CompletionTokens),
			TotalTokens:  int(resp.Usage.TotalTokens),
		},
		Raw: json.RawMessage(resp.RawJSON()),
	}, nil
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	if c.protocol(req) == "responses" {
		client := c.buildClient()
		stream := client.Responses.NewStreaming(ctx, c.newResponsesParams(req), c.requestOptions(req)...)
		return &responsesStream{stream: stream, provider: c.ProviderType(), requestID: req.ID, requestModel: req.Model}, nil
	}
	client := c.buildClient()
	stream := client.Chat.Completions.NewStreaming(ctx, c.newParams(req), c.requestOptions(req)...)
	return &chatCompletionStream{stream: stream}, nil
}

func (c *Client) completeResponses(ctx context.Context, req llm.Request) (llm.Response, error) {
	payload := c.newResponsesRequest(req)
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.Response{}, fmt.Errorf("openai: marshal responses request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")+"/responses", strings.NewReader(string(body)))
	if err != nil {
		return llm.Response{}, fmt.Errorf("openai: build responses request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(c.APIKey) != "" {
		httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.APIKey))
	}
	if strings.TrimSpace(c.UserAgent) != "" {
		httpReq.Header.Set("User-Agent", strings.TrimSpace(c.UserAgent))
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(httpReq.Context(), req.Timeout)
		defer cancel()
		httpReq = httpReq.Clone(ctx)
	}

	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		return llm.Response{}, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		data, _ := io.ReadAll(httpResp.Body)
		return llm.Response{}, fmt.Errorf("openai: responses request failed: status %d: %s", httpResp.StatusCode, strings.TrimSpace(string(data)))
	}

	data, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return llm.Response{}, fmt.Errorf("openai: read responses body: %w", err)
	}
	var resp responsesResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return llm.Response{}, fmt.Errorf("openai: decode responses body: %w", err)
	}

	return llm.Response{
		ID:           req.ID,
		Provider:     c.ProviderType(),
		Model:        firstNonEmpty(resp.Model, req.Model),
		Text:         flattenResponsesText(resp.Output),
		FinishReason: firstNonEmpty(resp.Incomplete.Reason, responsesFinishReason(resp.Output)),
		Usage: llm.Usage{
			PromptTokens: resp.Usage.InputTokens,
			OutputTokens: resp.Usage.OutputTokens,
			TotalTokens:  resp.Usage.TotalTokens,
		},
		Raw: json.RawMessage(data),
	}, nil
}

func (c *Client) protocol(req llm.Request) string {
	if strings.TrimSpace(req.Protocol) != "" {
		return strings.ToLower(strings.TrimSpace(req.Protocol))
	}
	if c != nil && strings.TrimSpace(c.Protocol) != "" {
		return strings.ToLower(strings.TrimSpace(c.Protocol))
	}
	return "chat.completions"
}

func (c *Client) newResponsesRequest(req llm.Request) responsesRequest {
	payload := responsesRequest{
		Model:          req.Model,
		Input:          make([]responsesInputItem, 0, len(req.Messages)),
		MaxTokens:      req.MaxTokens,
		PromptCacheKey: c.responsesPromptCacheKey(req),
		Stream:         false,
	}
	payload.Temperature = floatPointer(req.Temperature)
	if req.TopP != 0 {
		payload.TopP = floatPointer(req.TopP)
	}
	for _, msg := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if c != nil && c.MapRole != nil {
			role = strings.ToLower(strings.TrimSpace(c.MapRole(role)))
		}
		payload.Input = append(payload.Input, responsesInputItem{
			Role: role,
			Content: []responsesContentItem{{
				Type: "input_text",
				Text: msg.Content,
			}},
		})
	}
	return payload
}

func (c *Client) newResponsesParams(req llm.Request) openairesponses.ResponseNewParams {
	params := openairesponses.ResponseNewParams{
		Model: shared.ResponsesModel(req.Model),
		Input: openairesponses.ResponseNewParamsInputUnion{
			OfInputItemList: make(openairesponses.ResponseInputParam, 0, len(req.Messages)),
		},
	}
	if promptCacheKey := c.responsesPromptCacheKey(req); promptCacheKey != "" {
		params.PromptCacheKey = openaiapi.String(promptCacheKey)
	}
	params.Temperature = openaiapi.Float(req.Temperature)
	if req.TopP != 0 {
		params.TopP = openaiapi.Float(req.TopP)
	}
	if req.MaxTokens != 0 {
		params.MaxOutputTokens = openaiapi.Int(int64(req.MaxTokens))
	}
	for _, msg := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if c != nil && c.MapRole != nil {
			role = strings.ToLower(strings.TrimSpace(c.MapRole(role)))
		}
		params.Input.OfInputItemList = append(params.Input.OfInputItemList,
			openairesponses.ResponseInputItemParamOfMessage(msg.Content, openairesponses.EasyInputMessageRole(role)))
	}
	return params
}

func (c *Client) responsesPromptCacheKey(req llm.Request) string {
	if req.Metadata == nil {
		return ""
	}
	if key := strings.TrimSpace(metadataString(req.Metadata, "prompt_cache_key")); key != "" {
		return key
	}
	sessionID := strings.TrimSpace(metadataString(req.Metadata, "session_id"))
	if sessionID == "" {
		return ""
	}
	return "session:" + sessionID
}

func metadataString(metadata map[string]any, key string) string {
	if metadata == nil {
		return ""
	}
	value, ok := metadata[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case fmt.Stringer:
		return strings.TrimSpace(v.String())
	case json.Number:
		return strings.TrimSpace(v.String())
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func floatPointer(v float64) *float64 { return &v }

func flattenResponsesText(items []responsesOutputItem) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		for _, block := range item.Content {
			if strings.TrimSpace(block.Text) == "" {
				continue
			}
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "")
}

func responsesFinishReason(items []responsesOutputItem) string {
	for _, item := range items {
		if strings.TrimSpace(item.Status) != "" {
			return item.Status
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (c *Client) newParams(req llm.Request) openaiapi.ChatCompletionNewParams {
	params := openaiapi.ChatCompletionNewParams{
		Model:    shared.ChatModel(req.Model),
		Messages: c.toMessages(req.Messages),
	}
	params.Temperature = openaiapi.Float(req.Temperature)
	if req.TopP != 0 {
		params.TopP = openaiapi.Float(req.TopP)
	}
	if req.MaxTokens != 0 {
		params.MaxTokens = openaiapi.Int(int64(req.MaxTokens))
	}
	return params
}

func (c *Client) buildClient() openaiapi.Client {
	opts := make([]option.RequestOption, 0, 4)
	if strings.TrimSpace(c.APIKey) != "" {
		opts = append(opts, option.WithAPIKey(strings.TrimSpace(c.APIKey)))
	}
	if strings.TrimSpace(c.BaseURL) != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")))
	}
	if strings.TrimSpace(c.UserAgent) != "" {
		opts = append(opts, option.WithHeader("User-Agent", strings.TrimSpace(c.UserAgent)))
	}
	if c.HTTP != nil {
		opts = append(opts, option.WithHTTPClient(c.HTTP))
	}
	return openaiapi.NewClient(opts...)
}

func (c *Client) requestOptions(req llm.Request) []option.RequestOption {
	opts := make([]option.RequestOption, 0, 1)
	if req.Timeout > 0 {
		opts = append(opts, option.WithRequestTimeout(req.Timeout))
	}
	return opts
}

func (c *Client) toMessages(ms []llm.Message) []openaiapi.ChatCompletionMessageParamUnion {
	out := make([]openaiapi.ChatCompletionMessageParamUnion, 0, len(ms))
	for _, m := range ms {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if c != nil && c.MapRole != nil {
			role = strings.ToLower(strings.TrimSpace(c.MapRole(role)))
		}
		switch role {
		case "system":
			out = append(out, openaiapi.SystemMessage(m.Content))
		case "assistant":
			out = append(out, openaiapi.AssistantMessage(m.Content))
		case "developer":
			out = append(out, openaiapi.DeveloperMessage(m.Content))
		default:
			out = append(out, openaiapi.UserMessage(m.Content))
		}
	}
	return out
}

type chatCompletionStream struct {
	stream *ssestream.Stream[openaiapi.ChatCompletionChunk]
}

func (s *chatCompletionStream) Recv(ctx context.Context) (llm.Delta, error) {
	_ = ctx
	if s == nil || s.stream == nil {
		return llm.Delta{}, io.EOF
	}
	for s.stream.Next() {
		chunk := s.stream.Current()
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta.Content
		if delta == "" {
			continue
		}
		return llm.Delta{Text: delta}, nil
	}
	if err := s.stream.Err(); err != nil {
		return llm.Delta{}, err
	}
	return llm.Delta{}, io.EOF
}

func (s *chatCompletionStream) Close() error {
	if s == nil || s.stream == nil {
		return nil
	}
	s.stream.Close()
	return nil
}

type responsesStream struct {
	stream       *ssestream.Stream[openairesponses.ResponseStreamEventUnion]
	provider     llm.ProviderType
	requestID    string
	requestModel string
	text         strings.Builder
	final        llm.Response
	hasFinal     bool
}

func (s *responsesStream) Recv(ctx context.Context) (llm.Delta, error) {
	_ = ctx
	if s == nil || s.stream == nil {
		return llm.Delta{}, io.EOF
	}
	for s.stream.Next() {
		ev := s.stream.Current()
		switch ev.Type {
		case "response.output_text.delta":
			if ev.Delta == "" {
				continue
			}
			s.text.WriteString(ev.Delta)
			return llm.Delta{Text: ev.Delta}, nil
		case "response.output_text.done":
			if s.text.Len() == 0 && ev.Text != "" {
				s.text.WriteString(ev.Text)
			}
		case "response.completed":
			s.setFinalResponse(ev.AsResponseCompleted().Response)
		case "response.incomplete":
			s.setFinalResponse(ev.AsResponseIncomplete().Response)
		case "response.failed":
			resp := ev.AsResponseFailed().Response
			s.setFinalResponse(resp)
			reason := strings.TrimSpace(resp.Error.Message)
			if reason == "" {
				reason = "response.failed"
			}
			return llm.Delta{}, fmt.Errorf("openai: responses stream failed: %s", reason)
		case "error":
			errEvent := ev.AsError()
			msg := strings.TrimSpace(errEvent.Message)
			if code := strings.TrimSpace(errEvent.Code); code != "" {
				if msg != "" {
					msg = code + ": " + msg
				} else {
					msg = code
				}
			}
			if msg == "" {
				msg = "unknown stream error"
			}
			return llm.Delta{}, fmt.Errorf("openai: responses stream error: %s", msg)
		}
	}
	if err := s.stream.Err(); err != nil {
		return llm.Delta{}, err
	}
	return llm.Delta{}, io.EOF
}

func (s *responsesStream) Close() error {
	if s == nil || s.stream == nil {
		return nil
	}
	s.stream.Close()
	return nil
}

func (s *responsesStream) FinalResponse() (llm.Response, bool) {
	if s == nil {
		return llm.Response{}, false
	}
	if !s.hasFinal {
		if s.text.Len() == 0 {
			return llm.Response{}, false
		}
		return llm.Response{
			ID:       s.requestID,
			Provider: s.provider,
			Model:    strings.TrimSpace(s.requestModel),
			Text:     s.text.String(),
		}, true
	}
	if s.final.Text == "" && s.text.Len() > 0 {
		s.final.Text = s.text.String()
	}
	return s.final, true
}

func (s *responsesStream) setFinalResponse(resp openairesponses.Response) {
	s.final = llmResponseFromSDK(s.provider, s.requestID, s.requestModel, resp)
	s.hasFinal = true
}

func llmResponseFromSDK(provider llm.ProviderType, requestID, requestModel string, resp openairesponses.Response) llm.Response {
	raw := json.RawMessage(resp.RawJSON())
	text := resp.OutputText()
	return llm.Response{
		ID:           firstNonEmpty(resp.ID, requestID),
		Provider:     provider,
		Model:        firstNonEmpty(string(resp.Model), requestModel),
		Text:         text,
		FinishReason: firstNonEmpty(strings.TrimSpace(resp.IncompleteDetails.Reason), strings.TrimSpace(string(resp.Status))),
		Usage: llm.Usage{
			PromptTokens: int(resp.Usage.InputTokens),
			OutputTokens: int(resp.Usage.OutputTokens),
			TotalTokens:  int(resp.Usage.TotalTokens),
		},
		Raw: raw,
	}
}
