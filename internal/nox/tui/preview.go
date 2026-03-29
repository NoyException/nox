package tui

import "strings"

func buildCmdLogPreviewTabs(entry CmdLogEntry) []cmdLogPreviewTab {
	tabs := make([]cmdLogPreviewTab, 0, 3)
	if body := strings.TrimSpace(cmdLogPreviewBody(entry)); body != "" {
		tabs = append(tabs, cmdLogPreviewTab{
			name:    "Text",
			display: tuiEscape(body),
			copy:    body,
		})
	}
	if detail := strings.TrimSpace(entry.Detail); detail != "" {
		name := "Detail"
		if entry.Kind == CmdLogLLM {
			name = "Meta"
		}
		tabs = append(tabs, cmdLogPreviewTab{
			name:    name,
			display: tuiEscape(detail),
			copy:    detail,
		})
	}
	if prompt := strings.TrimSpace(entry.Prompt); prompt != "" {
		tabs = append(tabs, cmdLogPreviewTab{
			name:    "Prompt",
			display: tuiEscape(prompt),
			copy:    prompt,
		})
	}
	if reply := strings.TrimSpace(entry.Reply); reply != "" {
		display := renderMarkdownForTUIView(reply)
		if entry.Kind == CmdLogLLM {
			display = tuiEscape(reply)
		}
		tabs = append(tabs, cmdLogPreviewTab{
			name:    "Reply",
			display: display,
			copy:    reply,
		})
	}
	return tabs
}

func cmdLogPreviewBody(entry CmdLogEntry) string {
	if body := strings.TrimSpace(entry.Body); body != "" {
		return body
	}
	body := strings.TrimSpace(entry.Text)
	switch entry.Kind {
	case CmdLogInput, CmdLogPending, CmdLogDelivered, CmdLogDiscarded:
		if strings.HasPrefix(body, "User:") {
			return strings.TrimSpace(strings.TrimPrefix(body, "User:"))
		}
	case CmdLogReply:
		if strings.HasPrefix(body, "Agent:") {
			return strings.TrimSpace(strings.TrimPrefix(body, "Agent:"))
		}
		if strings.HasPrefix(body, "User:") {
			return strings.TrimSpace(strings.TrimPrefix(body, "User:"))
		}
	}
	return body
}
