package human

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"unicode/utf16"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
)

const defaultDialogTitle = "nox human llm"
const defaultAnswerTemplate = `<reply>
<state>
working
</state>
<target>
running smoke test
</target>
<speak>
</speak>
<script lang="starlark">

</script>
</reply>`

type dialogRequest struct {
	Title          string `json:"title"`
	RequestID      string `json:"request_id"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	AnswerTemplate string `json:"answer_template"`
}

type dialogResult struct {
	Mode string `json:"mode"`
	Text string `json:"text"`
}

type runner interface {
	Run(ctx context.Context, req dialogRequest) (dialogResult, error)
}

type Client struct {
	Title  string
	runner runner
}

func New() *Client {
	return &Client{Title: defaultDialogTitle, runner: powershellRunner{}}
}

func (c *Client) ProviderType() llm.ProviderType { return llm.ProviderTypeHuman }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	if c == nil {
		return llm.Response{}, fmt.Errorf("human: nil client")
	}
	if c.runner == nil {
		c.runner = powershellRunner{}
	}
	title := strings.TrimSpace(c.Title)
	if title == "" {
		title = defaultDialogTitle
	}
	result, err := c.runner.Run(ctx, dialogRequest{
		Title:          title,
		RequestID:      req.ID,
		Provider:       string(c.ProviderType()),
		Model:          req.Model,
		Prompt:         normalizeDialogNewlines(renderPrompt(req)),
		AnswerTemplate: normalizeDialogNewlines(defaultAnswerTemplate),
	})
	if err != nil {
		return llm.Response{}, err
	}
	switch strings.TrimSpace(strings.ToLower(result.Mode)) {
	case "submit":
		return llm.Response{
			ID:       req.ID,
			Provider: c.ProviderType(),
			Model:    req.Model,
			Text:     result.Text,
		}, nil
	case "timeout":
		return llm.Response{}, fmt.Errorf("human: simulated network timeout: %w", context.DeadlineExceeded)
	default:
		return llm.Response{}, fmt.Errorf("human: unknown dialog result mode %q", result.Mode)
	}
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	res, err := c.Complete(ctx, req)
	if err != nil {
		return nil, err
	}
	return &singleDeltaStream{text: res.Text}, nil
}

type singleDeltaStream struct {
	text string
	sent bool
}

func (s *singleDeltaStream) Recv(ctx context.Context) (llm.Delta, error) {
	if err := ctx.Err(); err != nil {
		return llm.Delta{}, err
	}
	if s.sent {
		return llm.Delta{}, io.EOF
	}
	s.sent = true
	return llm.Delta{Text: s.text}, nil
}

func (s *singleDeltaStream) Close() error { return nil }

type powershellRunner struct{}

func (powershellRunner) Run(ctx context.Context, req dialogRequest) (dialogResult, error) {
	if runtime.GOOS != "windows" {
		return dialogResult{}, fmt.Errorf("human: popup dialog is only supported on windows")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return dialogResult{}, err
	}
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-STA", "-EncodedCommand", encodeUTF16LE(dialogScript))
	cmd.Stdin = strings.NewReader(string(payload))
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
			return dialogResult{}, ctx.Err()
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			stderr := strings.TrimSpace(string(exitErr.Stderr))
			if stderr != "" {
				return dialogResult{}, fmt.Errorf("human: popup failed: %s", stderr)
			}
		}
		return dialogResult{}, err
	}
	var result dialogResult
	if err := json.Unmarshal(out, &result); err != nil {
		return dialogResult{}, fmt.Errorf("human: invalid popup output: %w", err)
	}
	return result, nil
}

func renderPrompt(req llm.Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "request_id: %s\n", req.ID)
	fmt.Fprintf(&b, "provider: %s\n", req.Provider)
	fmt.Fprintf(&b, "model: %s\n", req.Model)
	if req.Timeout > 0 {
		fmt.Fprintf(&b, "timeout: %s\n", req.Timeout)
	}
	fmt.Fprintf(&b, "temperature: %v\n", req.Temperature)
	if req.TopP != 0 {
		fmt.Fprintf(&b, "top_p: %v\n", req.TopP)
	}
	if req.MaxTokens != 0 {
		fmt.Fprintf(&b, "max_tokens: %d\n", req.MaxTokens)
	}
	if len(req.Metadata) != 0 {
		if raw, err := json.MarshalIndent(req.Metadata, "", "  "); err == nil {
			fmt.Fprintf(&b, "metadata:\n%s\n", string(raw))
		}
	}
	b.WriteString("\nmessages:\n")
	for i, msg := range req.Messages {
		fmt.Fprintf(&b, "[%d] %s\n%s\n\n", i+1, strings.ToUpper(strings.TrimSpace(msg.Role)), renderHumanMessage(msg))
	}
	return strings.TrimSpace(b.String())
}

func renderHumanMessage(msg llm.Message) string {
	if !content.HasUsableParts(msg.Parts) {
		return ""
	}
	textSegments := make([]string, 0, len(msg.Parts))
	attachmentSegments := make([]string, 0, len(msg.Parts))
	for _, part := range msg.Parts {
		switch part.Type {
		case content.PartTypeImage:
			if segment := strings.TrimSpace(renderHumanAttachmentMarker("IMAGE", part)); segment != "" {
				attachmentSegments = append(attachmentSegments, segment)
			}
		case content.PartTypeFile:
			if segment := strings.TrimSpace(renderHumanAttachmentMarker("FILE", part)); segment != "" {
				attachmentSegments = append(attachmentSegments, segment)
			}
		default:
			if segment := strings.TrimSpace(part.Text); segment != "" {
				textSegments = append(textSegments, part.Text)
			}
		}
	}
	sections := make([]string, 0, 2)
	if len(attachmentSegments) > 0 {
		sections = append(sections, strings.Join(attachmentSegments, "\n"))
	}
	if len(textSegments) > 0 {
		sections = append(sections, strings.Join(textSegments, ""))
	}
	return strings.TrimSpace(strings.Join(sections, "\n\n"))
}

func renderHumanAttachmentMarker(kind string, part content.Part) string {
	name := strings.TrimSpace(part.Name)
	if name == "" {
		name = "unnamed"
	}
	mimeType := strings.TrimSpace(part.MIMEType)
	if strings.TrimSpace(part.Detail) != "" {
		return fmt.Sprintf("<<NOX_ATTACHED_%s name=%q mime=%q detail=%q>>", kind, name, mimeType, strings.TrimSpace(part.Detail))
	}
	return fmt.Sprintf("<<NOX_ATTACHED_%s name=%q mime=%q>>", kind, name, mimeType)
}

func normalizeDialogNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

func encodeUTF16LE(s string) string {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, 0, len(u16)*2)
	for _, v := range u16 {
		buf = append(buf, byte(v), byte(v>>8))
	}
	return base64.StdEncoding.EncodeToString(buf)
}

const dialogScript = `
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$raw = [Console]::In.ReadToEnd()
if ([string]::IsNullOrWhiteSpace($raw)) {
  throw 'missing request payload'
}

$req = $raw | ConvertFrom-Json
$script:result = [pscustomobject]@{
  mode = 'timeout'
  text = ''
}

$form = New-Object System.Windows.Forms.Form
$form.Text = if ($req.title) { [string]$req.title } else { 'nox human llm' }
$form.StartPosition = 'CenterScreen'
$form.Width = 1100
$form.Height = 760
$form.MinimumSize = New-Object System.Drawing.Size(900, 640)
$form.TopMost = $true

$meta = New-Object System.Windows.Forms.Label
$meta.AutoSize = $false
$meta.Left = 12
$meta.Top = 12
$meta.Width = 1060
$meta.Height = 48
$meta.Text = "Request: $($req.request_id)" + [Environment]::NewLine + "ProviderType: $($req.provider)    Model: $($req.model)"

$promptLabel = New-Object System.Windows.Forms.Label
$promptLabel.AutoSize = $true
$promptLabel.Left = 12
$promptLabel.Top = 72
$promptLabel.Text = 'Prompt'

$promptBox = New-Object System.Windows.Forms.TextBox
$promptBox.Multiline = $true
$promptBox.ReadOnly = $true
$promptBox.ScrollBars = 'Vertical'
$promptBox.WordWrap = $true
$promptBox.Left = 12
$promptBox.Top = 96
$promptBox.Width = 1060
$promptBox.Height = 360
$promptBox.Font = New-Object System.Drawing.Font('Consolas', 10)
$promptBox.Text = [string]$req.prompt

$answerLabel = New-Object System.Windows.Forms.Label
$answerLabel.AutoSize = $true
$answerLabel.Left = 12
$answerLabel.Top = 468
$answerLabel.Text = 'Answer'

$answerBox = New-Object System.Windows.Forms.TextBox
$answerBox.Multiline = $true
$answerBox.ScrollBars = 'Vertical'
$answerBox.WordWrap = $true
$answerBox.Left = 12
$answerBox.Top = 492
$answerBox.Width = 1060
$answerBox.Height = 180
$answerBox.Font = New-Object System.Drawing.Font('Consolas', 10)
$answerBox.Text = if ($req.answer_template) { [string]$req.answer_template } else { '' }

$submit = New-Object System.Windows.Forms.Button
$submit.Left = 812
$submit.Top = 684
$submit.Width = 120
$submit.Height = 32
$submit.Text = 'Submit'
$submit.Add_Click({
  $script:result = [pscustomobject]@{
    mode = 'submit'
    text = [string]$answerBox.Text
  }
  $form.Close()
})

$timeout = New-Object System.Windows.Forms.Button
$timeout.Left = 952
$timeout.Top = 684
$timeout.Width = 120
$timeout.Height = 32
$timeout.Text = 'Timeout'
$timeout.Add_Click({
  $script:result = [pscustomobject]@{
    mode = 'timeout'
    text = ''
  }
  $form.Close()
})

$hint = New-Object System.Windows.Forms.Label
$hint.AutoSize = $true
$hint.Left = 12
$hint.Top = 692
$hint.Text = 'Submit returns your answer. Timeout simulates a network timeout.'

$form.Controls.Add($meta)
$form.Controls.Add($promptLabel)
$form.Controls.Add($promptBox)
$form.Controls.Add($answerLabel)
$form.Controls.Add($answerBox)
$form.Controls.Add($submit)
$form.Controls.Add($timeout)
$form.Controls.Add($hint)
$form.Add_Shown({ $answerBox.Focus() })

[void]$form.ShowDialog()
$script:result | ConvertTo-Json -Compress
`
