package runtime_test

import "strings"

func reply(body string) string {
	state := legacyReplyBlock(body, "state")
	target := legacyReplyBlock(body, "target")
	if strings.TrimSpace(target) == "" {
		target = legacyReplyBlock(body, "summary")
	}
	speech := legacyReplyBlock(body, "speech")
	script := legacyReplyScript(body)

	var lines []string
	lines = append(lines, "<reply>")
	lines = append(lines, "<state>")
	lines = append(lines, state)
	lines = append(lines, "</state>")
	lines = append(lines, "<target>")
	lines = append(lines, target)
	lines = append(lines, "</target>")
	if strings.TrimSpace(speech) != "" {
		lines = append(lines, "<speak>")
		lines = append(lines, strings.TrimSpace(speech))
		lines = append(lines, "</speak>")
	}
	if strings.TrimSpace(script) != "" {
		lines = append(lines, "<script>")
		lines = append(lines, strings.TrimSpace(script))
		lines = append(lines, "</script>")
	}
	lines = append(lines, "</reply>")
	return strings.Join(lines, "\n")
}

func legacyReplyBlock(body, tag string) string {
	startTag := "<" + tag + ">"
	endTag := "</" + tag + ">"
	start := strings.Index(body, startTag)
	end := strings.Index(body, endTag)
	if start < 0 || end < 0 || end < start {
		return ""
	}
	start += len(startTag)
	return strings.TrimSpace(body[start:end])
}

func legacyReplyScript(body string) string {
	end := strings.Index(body, "</cancel>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(body[end+len("</cancel>"):])
}
