package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	openaiapi "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	openairesponses "github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/media"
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
	Assets    *media.Store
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
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
	FileData string `json:"file_data,omitempty"`
	Filename string `json:"filename,omitempty"`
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

func (c *Client) SetAssetStore(store *media.Store) {
	if c == nil {
		return
	}
	c.Assets = store
}

func (c *Client) MediaCapabilities(req llm.Request) llm.MediaCapabilities {
	if c == nil {
		return llm.MediaCapabilities{}
	}
	if c.protocol(req) != "responses" {
		return llm.MediaCapabilities{}
	}
	return llm.MediaCapabilities{
		Images:             true,
		Files:              true,
		NativePDF:          modelSupportsNativePDF(req.Model),
		StreamingWithMedia: true,
	}
}

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	normalized, err := c.normalizeMessages(req)
	if err != nil {
		return llm.Response{}, err
	}
	req.Messages = normalized
	if c.protocol(req) == "responses" {
		return c.completeResponses(ctx, req)
	}
	if hasNonTextParts(req.Messages) {
		return llm.Response{}, fmt.Errorf("openai: chat.completions request still has unsupported non-text parts after normalization")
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
	normalized, err := c.normalizeMessages(req)
	if err != nil {
		return nil, err
	}
	req.Messages = normalized
	if c.protocol(req) == "responses" {
		client := c.buildClient()
		params, err := c.newResponsesParams(req)
		if err != nil {
			return nil, err
		}
		stream := client.Responses.NewStreaming(ctx, params, c.requestOptions(req)...)
		return &responsesStream{stream: stream, provider: c.ProviderType(), requestID: req.ID, requestModel: req.Model}, nil
	}
	client := c.buildClient()
	stream := client.Chat.Completions.NewStreaming(ctx, c.newParams(req), c.requestOptions(req)...)
	return &chatCompletionStream{stream: stream}, nil
}

func (c *Client) completeResponses(ctx context.Context, req llm.Request) (llm.Response, error) {
	payload, err := c.newResponsesRequest(req)
	if err != nil {
		return llm.Response{}, err
	}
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

func (c *Client) newResponsesRequest(req llm.Request) (responsesRequest, error) {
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
		items, err := c.responsesContentItems(role, msg.Parts)
		if err != nil {
			return responsesRequest{}, err
		}
		payload.Input = append(payload.Input, responsesInputItem{
			Role:    role,
			Content: items,
		})
	}
	return payload, nil
}

func (c *Client) newResponsesParams(req llm.Request) (openairesponses.ResponseNewParams, error) {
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
	for msgIndex, msg := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if c != nil && c.MapRole != nil {
			role = strings.ToLower(strings.TrimSpace(c.MapRole(role)))
		}
		if role == "assistant" {
			item, err := c.responsesSDKOutputMessageItem(msgIndex, msg.Parts)
			if err != nil {
				return openairesponses.ResponseNewParams{}, err
			}
			params.Input.OfInputItemList = append(params.Input.OfInputItemList, item)
			continue
		}
		contentItems, err := c.responsesSDKContentItems(msg.Parts)
		if err != nil {
			return openairesponses.ResponseNewParams{}, err
		}
		params.Input.OfInputItemList = append(params.Input.OfInputItemList,
			openairesponses.ResponseInputItemParamOfMessage(contentItems, openairesponses.EasyInputMessageRole(role)))
	}
	return params, nil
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
		text := m.PlainText()
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if c != nil && c.MapRole != nil {
			role = strings.ToLower(strings.TrimSpace(c.MapRole(role)))
		}
		switch role {
		case "system":
			out = append(out, openaiapi.SystemMessage(text))
		case "assistant":
			out = append(out, openaiapi.AssistantMessage(text))
		case "developer":
			out = append(out, openaiapi.DeveloperMessage(text))
		default:
			out = append(out, openaiapi.UserMessage(text))
		}
	}
	return out
}

func hasNonTextParts(msgs []llm.Message) bool {
	for _, msg := range msgs {
		if content.HasNonTextParts(msg.Parts) {
			return true
		}
	}
	return false
}

func (c *Client) normalizeMessages(req llm.Request) ([]llm.Message, error) {
	if len(req.Messages) == 0 {
		return nil, nil
	}
	out := make([]llm.Message, 0, len(req.Messages))
	caps := llm.EffectiveMediaCapabilities(c.mediaCapabilities(req), req.Stream)
	for _, msg := range req.Messages {
		parts := make([]content.Part, 0, len(msg.Parts))
		for _, part := range msg.Parts {
			switch strings.ToLower(strings.TrimSpace(string(part.Type))) {
			case "", string(content.PartTypeText):
				text := strings.TrimSpace(part.Text)
				if text == "" {
					continue
				}
				parts = append(parts, content.TextPart(text))
			case string(content.PartTypeImage):
				part.Type = content.PartTypeImage
				part.Detail = normalizedImageDetail(part.Detail)
				part.AssetID = strings.TrimSpace(part.AssetID)
				part.MIMEType = strings.TrimSpace(part.MIMEType)
				part.Name = strings.TrimSpace(part.Name)
				parts = append(parts, part)
			case string(content.PartTypeFile):
				part.Type = content.PartTypeFile
				part.AssetID = strings.TrimSpace(part.AssetID)
				part.MIMEType = strings.TrimSpace(part.MIMEType)
				part.Name = strings.TrimSpace(part.Name)
				parts = append(parts, part)
			default:
				return nil, fmt.Errorf("openai: unsupported part type %q", part.Type)
			}
		}
		if !content.HasUsableParts(parts) {
			continue
		}
		out = append(out, llm.Message{
			Role:  strings.TrimSpace(msg.Role),
			Parts: parts,
		})
	}
	if err := llm.ValidateMessagesForCapabilities(caps, out); err != nil {
		return nil, err
	}
	return out, nil
}

func normalizedImageDetail(detail string) string {
	switch strings.ToLower(strings.TrimSpace(detail)) {
	case "low", "high":
		return strings.ToLower(strings.TrimSpace(detail))
	default:
		return "auto"
	}
}

func (c *Client) mediaCapabilities(req llm.Request) llm.MediaCapabilities {
	if provider, ok := any(c).(llm.MediaCapabilityProvider); ok {
		return provider.MediaCapabilities(req)
	}
	return llm.MediaCapabilities{}
}

func (c *Client) responsesContentItems(role string, parts []content.Part) ([]responsesContentItem, error) {
	items := make([]responsesContentItem, 0, len(parts))
	for _, part := range parts {
		switch strings.ToLower(strings.TrimSpace(string(part.Type))) {
		case "", string(content.PartTypeText):
			text := strings.TrimSpace(part.Text)
			if text == "" {
				continue
			}
			partType := "input_text"
			if role == "assistant" {
				partType = "output_text"
			}
			items = append(items, responsesContentItem{Type: partType, Text: text})
		case string(content.PartTypeImage):
			if role == "assistant" {
				return nil, fmt.Errorf("openai: assistant messages do not support image parts")
			}
			dataURL, detail, err := c.imageDataURL(part)
			if err != nil {
				return nil, err
			}
			items = append(items, responsesContentItem{
				Type:     "input_image",
				ImageURL: dataURL,
				Detail:   detail,
			})
		case string(content.PartTypeFile):
			if role == "assistant" {
				return nil, fmt.Errorf("openai: assistant messages do not support file parts")
			}
			fileData, fileName, err := c.fileDataURL(part)
			if err != nil {
				return nil, err
			}
			items = append(items, responsesContentItem{
				Type:     "input_file",
				FileData: fileData,
				Filename: fileName,
			})
		default:
			return nil, fmt.Errorf("openai: unsupported part type %q", part.Type)
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("openai: message has no usable content parts")
	}
	return items, nil
}

func (c *Client) responsesSDKOutputMessageItem(messageIndex int, parts []content.Part) (openairesponses.ResponseInputItemUnionParam, error) {
	items := make([]openairesponses.ResponseOutputMessageContentUnionParam, 0, len(parts))
	for _, part := range parts {
		switch strings.ToLower(strings.TrimSpace(string(part.Type))) {
		case "", string(content.PartTypeText):
			text := strings.TrimSpace(part.Text)
			if text == "" {
				continue
			}
			items = append(items, openairesponses.ResponseOutputMessageContentUnionParam{
				OfOutputText: &openairesponses.ResponseOutputTextParam{Text: text},
			})
		case string(content.PartTypeImage):
			return openairesponses.ResponseInputItemUnionParam{}, fmt.Errorf("openai: assistant messages do not support image parts")
		case string(content.PartTypeFile):
			return openairesponses.ResponseInputItemUnionParam{}, fmt.Errorf("openai: assistant messages do not support file parts")
		default:
			return openairesponses.ResponseInputItemUnionParam{}, fmt.Errorf("openai: unsupported part type %q", part.Type)
		}
	}
	if len(items) == 0 {
		return openairesponses.ResponseInputItemUnionParam{}, fmt.Errorf("openai: message has no usable content parts")
	}
	return openairesponses.ResponseInputItemParamOfOutputMessage(items, fmt.Sprintf("msg_%d", messageIndex), openairesponses.ResponseOutputMessageStatusCompleted), nil
}

func (c *Client) responsesSDKContentItems(parts []content.Part) (openairesponses.ResponseInputMessageContentListParam, error) {
	items := make(openairesponses.ResponseInputMessageContentListParam, 0, len(parts))
	for _, part := range parts {
		switch strings.ToLower(strings.TrimSpace(string(part.Type))) {
		case "", string(content.PartTypeText):
			text := strings.TrimSpace(part.Text)
			if text == "" {
				continue
			}
			items = append(items, openairesponses.ResponseInputContentParamOfInputText(text))
		case string(content.PartTypeImage):
			dataURL, detail, err := c.imageDataURL(part)
			if err != nil {
				return nil, err
			}
			items = append(items, openairesponses.ResponseInputContentUnionParam{
				OfInputImage: &openairesponses.ResponseInputImageParam{
					Detail:   openairesponses.ResponseInputImageDetail(detail),
					ImageURL: openaiapi.String(dataURL),
				},
			})
		case string(content.PartTypeFile):
			fileData, fileName, err := c.fileDataURL(part)
			if err != nil {
				return nil, err
			}
			items = append(items, openairesponses.ResponseInputContentUnionParam{
				OfInputFile: &openairesponses.ResponseInputFileParam{
					FileData: openaiapi.String(fileData),
					Filename: openaiapi.String(fileName),
				},
			})
		default:
			return nil, fmt.Errorf("openai: unsupported part type %q", part.Type)
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("openai: message has no usable content parts")
	}
	return items, nil
}

func (c *Client) imageDataURL(part content.Part) (string, string, error) {
	mimeType, _, data, err := c.assetPayload(part)
	if err != nil {
		return "", "", err
	}
	detail := strings.ToLower(strings.TrimSpace(part.Detail))
	switch detail {
	case "low", "high":
	default:
		detail = "auto"
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), detail, nil
}

func (c *Client) fileDataURL(part content.Part) (string, string, error) {
	mimeType, meta, data, err := c.filePayload(part)
	if err != nil {
		return "", "", err
	}
	name := strings.TrimSpace(part.Name)
	if name == "" {
		name = strings.TrimSpace(meta.OriginalName)
	}
	if name == "" {
		name = fallbackAssetName(mimeType)
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), name, nil
}

func (c *Client) assetPayload(part content.Part) (string, media.AssetMeta, []byte, error) {
	if c == nil || c.Assets == nil {
		return "", media.AssetMeta{}, nil, fmt.Errorf("openai: asset store is not configured")
	}
	meta, reader, err := c.Assets.Open(part.AssetID)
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

func (c *Client) filePayload(part content.Part) (string, media.AssetMeta, []byte, error) {
	return c.assetPayload(part)
}

func (c *Client) imageFallbackText(part content.Part, reason string) string {
	label := content.PartsSummary([]content.Part{part})
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return label
	}
	return label + "\nThis image attachment was downgraded to text because " + reason + "."
}

func (c *Client) fileFallbackSummary(part content.Part, mimeType string, reason string) string {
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

func (c *Client) inlineTextFileFallback(part content.Part, mimeType string, meta media.AssetMeta, data []byte, reason string) (string, bool) {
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
		return c.fileFallbackSummary(part, mimeType, reason), true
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

func (c *Client) inlinePDFFallback(part content.Part, mimeType string, data []byte, reason string) (string, bool) {
	if !isPDFMIMEType(mimeType) {
		return "", false
	}
	doc, err := media.ParsePDFTextDocument(data)
	if err != nil {
		return "", false
	}
	rendered, ok := renderPDFFallbackText(part, mimeType, reason, doc, part.Detail)
	if !ok {
		return "", false
	}
	var b strings.Builder
	b.WriteString(rendered)
	return b.String(), true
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
		if idx < 0 || idx >= totalPages {
			return
		}
		if len(indexes) >= maxPages {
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

func modelSupportsNativePDF(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return false
	}
	for _, prefix := range []string{"gpt-4o", "gpt-4.1", "gpt-5", "o1", "o3", "o4"} {
		if strings.HasPrefix(model, prefix) {
			return true
		}
	}
	return false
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
