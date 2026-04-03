package llmreply

import (
	"strings"
	"testing"
)

func TestParseLLMReply_ParsesWorkingReplyWithScript(t *testing.T) {
	reply := mustParseReply(t, replyEnvelope("", "working", "inspecting current file state", "", "", "", "text = fs.read_text(\"go.mod\")\nprint(text)"))
	if reply.Status.State != StateWorking {
		t.Fatalf("state=%q", reply.Status.State)
	}
	if !strings.Contains(reply.Script, "fs.read_text(\"go.mod\")") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestParseLLMReply_RequiresSpeakForNonWorkingStates(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "<reply>\n<state>\nidle\n</state>\n<target>\nwaiting for input\n</target>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "speak") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsScriptForNonWorkingStates(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "<reply>\n<state>\nidle\n</state>\n<target>\nwaiting\n</target>\n<speak>\nwaiting\n</speak>\n<script>\nprint(\"nope\")\n</script>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "script blocks") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsUnexpectedTrailingContent(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "<reply>\n<state>\nworking\n</state>\n<target>\nok\n</target>\n<extra>nope</extra>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "unexpected trailing content") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_AcceptsLeadingPreambleAndIgnoresTrailingTail(t *testing.T) {
	reply := mustParseReply(t, "preamble\n<reply>\n<state>\nidle\n</state>\n<target>\nwaiting\n</target>\n<speak>\nwaiting on user\n</speak>\n</reply>\nthis tail should be ignored")
	if reply.Status.State != StateIdle {
		t.Fatalf("state=%q", reply.Status.State)
	}
	if reply.Status.Target != "waiting" {
		t.Fatalf("target=%q", reply.Status.Target)
	}
	if reply.Status.Speech != "waiting on user" {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
}

func TestParseLLMReply_FoldsMultilineTargetIntoSingleLine(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>\nworking\n</state>\n<target>\ninspect current\nfile state\n</target>\n</reply>")
	if reply.Status.Target != "inspect current file state" {
		t.Fatalf("target=%q", reply.Status.Target)
	}
}

func TestParseLLMReply_ParsesMultilineSpeakAndScriptContainingLiteralClosingTagText(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>\nworking\n</state>\n<target>\nupdating parser\n</target>\n<speak>\nline one\nline two\n</speak>\n<script>\ntext = \"<\" + \"/script>\"\nprint(text)\n</script>\n</reply>")
	if reply.Status.Speech != "line one\nline two" {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
	if !strings.Contains(reply.Script, "\"<\" + \"/script>\"") || !strings.Contains(reply.Script, "print(text)") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestParseLLMReply_StripsDirectLeadingNewlinesFromSpeak(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>\nidle\n</state>\n<target>\nwaiting\n</target>\n<speak>\n\nfirst line\nsecond line\n</speak>\n</reply>")
	if reply.Status.Speech != "first line\nsecond line" {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
}

func TestParseLLMReply_ScriptCloseTagMustStartAtColumnZero(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>\nworking\n</state>\n<target>\nupdating parser\n</target>\n<script>\nif True:\n    print(\"still inside\")\n    </script>\nprint(\"after prefixed close tag\")\n</script>\n</reply>")
	if !strings.Contains(reply.Script, "    </script>") {
		t.Fatalf("script=%q", reply.Script)
	}
	if !strings.Contains(reply.Script, "print(\"after prefixed close tag\")") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestParseLLMReply_SpeakCloseTagMustStartAtColumnZero(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>\nidle\n</state>\n<target>\nwaiting\n</target>\n<speak>\nstatus text\n`</speak>`\n prefixed close tag should stay literal\n</speak>\n</reply>")
	if !strings.Contains(reply.Status.Speech, "`</speak>`") {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
	if !strings.Contains(reply.Status.Speech, " prefixed close tag should stay literal") {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
}

func TestParseLLMReply_RejectsLegacyFormat(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "state: working\ntarget: reading\n[starlark_begin]\nprint(\"legacy\")")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "<reply>") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsLegacyDynamicScriptTag(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "<reply>\n<state>\nworking\n</state>\n<target>\nreading\n</target>\n<script_cd34>\nprint(\"legacy\")\n</script_cd34>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "invalid `<script>` opening tag") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestAcceptedReplyText_TruncatesAtFirstClosingReply(t *testing.T) {
	accepted, err := AcceptedReplyText(ProtocolXMLReply, "prefix\n<reply>\n<state>\nworking\n</state>\n<target>\nok\n</target>\n</reply>\n<reply>\nignored\n</reply>")
	if err != nil {
		t.Fatalf("AcceptedReplyText: %v", err)
	}
	if accepted != "<reply>\n<state>\nworking\n</state>\n<target>\nok\n</target>\n</reply>" {
		t.Fatalf("accepted=%q", accepted)
	}
}

func TestAcceptedReplyText_IgnoresLiteralReplyCloseTagInsideScript(t *testing.T) {
	accepted, err := AcceptedReplyText(ProtocolXMLReply, "prefix\n<reply>\n<state>\nworking\n</state>\n<target>\nupdating parser\n</target>\n<script>\ntext = \"</reply>\"\nprint(text)\n</script>\n</reply>\ntail")
	if err != nil {
		t.Fatalf("AcceptedReplyText: %v", err)
	}
	if !strings.Contains(accepted, "text = \"</reply>\"") {
		t.Fatalf("accepted=%q", accepted)
	}
	if !strings.HasSuffix(accepted, "</reply>") {
		t.Fatalf("accepted=%q", accepted)
	}
}

func TestAcceptedReplyText_TruncatesAtConcatenatedReplyBoundary(t *testing.T) {
	accepted, err := AcceptedReplyText(ProtocolXMLReply, "<reply>\n<state>\nidle\n</state>\n<target>\nfirst\n</target>\n<speak>\none\n</speak>\n</reply><reply>\n<state>\nidle\n</state>\n<target>\nsecond\n</target>\n<speak>\ntwo\n</speak>\n</reply>")
	if err != nil {
		t.Fatalf("AcceptedReplyText: %v", err)
	}
	if strings.Contains(accepted, "second") {
		t.Fatalf("accepted=%q", accepted)
	}
	if !strings.HasSuffix(strings.TrimSpace(accepted), "</reply>") {
		t.Fatalf("accepted=%q", accepted)
	}
}

func TestParseLLMReply_RejectsInlineStateTag(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "<reply>\n<state>working</state>\n<target>\nreading\n</target>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "invalid `<state>` opening tag") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
	if !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "must appear alone on its own line") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsInlineTargetClosingTag(t *testing.T) {
	reply := ParseLLMReply(ProtocolXMLReply, "<reply>\n<state>\nworking\n</state>\n<target>\nreading</target>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "invalid `</target>` closing tag") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
	if !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "column 0") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestAcceptedReplyText_RejectsInlineReplyClosingTag(t *testing.T) {
	_, err := AcceptedReplyText(ProtocolXMLReply, "prefix\n<reply>\n<state>\nworking\n</state>\n<target>\nreading\n</target></reply>\n")
	if err == nil || !strings.Contains(err.Error(), "invalid `</reply>` closing tag") {
		t.Fatalf("err=%v", err)
	}
}

func TestAcceptedReplyText_RejectsInlineReplyClosingTagWithSuffix(t *testing.T) {
	_, err := AcceptedReplyText(ProtocolXMLReply, "prefix\n<reply>\n<state>\nworking\n</state>\n<target>\nreading\n</target>\n</reply>123\n")
	if err == nil || !strings.Contains(err.Error(), "invalid `</reply>` closing tag") {
		t.Fatalf("err=%v", err)
	}
}

func TestParseLLMReply_ParsesStructuredJSONReply(t *testing.T) {
	reply := ParseLLMReply(ProtocolResponsesJSON, `{
  "state": "working",
  "target": "inspect current file state",
  "speak": "I am reading the file first.",
  "script": "text = fs.read_text(\"go.mod\")\nprint(text)"
}`)
	if len(reply.ParseErrors) != 0 {
		t.Fatalf("parse errors=%#v", reply.ParseErrors)
	}
	if reply.Status.State != StateWorking {
		t.Fatalf("state=%q", reply.Status.State)
	}
	if reply.Status.Target != "inspect current file state" {
		t.Fatalf("target=%q", reply.Status.Target)
	}
	if reply.Status.Speech != "I am reading the file first." {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
	if reply.Script == "" {
		t.Fatalf("expected script")
	}
}

func TestAcceptedReplyText_AllowsStructuredJSONReply(t *testing.T) {
	text := "{\"state\":\"idle\",\"target\":\"done\",\"speak\":\"all set\"}"
	accepted, err := AcceptedReplyText(ProtocolResponsesJSON, text)
	if err != nil {
		t.Fatalf("AcceptedReplyText: %v", err)
	}
	if accepted != text {
		t.Fatalf("accepted=%q want=%q", accepted, text)
	}
}

func TestAcceptedReplyText_RejectsInvalidStructuredJSONReply(t *testing.T) {
	_, err := AcceptedReplyText(ProtocolResponsesJSON, "{\"state\":\"idle\",\"target\":\"done\"}")
	if err == nil || !strings.Contains(err.Error(), "speak") {
		t.Fatalf("err=%v", err)
	}
}

func TestParseLLMReply_RejectsUnsupportedProtocol(t *testing.T) {
	reply := ParseLLMReply(Protocol("unknown"), "<reply>\n<state>\nworking\n</state>\n<target>\nnoop\n</target>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "unsupported llm reply protocol") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseProtocol_RejectsProviderProtocolAliases(t *testing.T) {
	_, err := ParseProtocol("responses")
	if err == nil || !strings.Contains(err.Error(), "invalid llm reply protocol") {
		t.Fatalf("err=%v", err)
	}
	_, err = ParseProtocol("chat.completions")
	if err == nil || !strings.Contains(err.Error(), "invalid llm reply protocol") {
		t.Fatalf("err=%v", err)
	}
}

func TestAcceptedReplyText_RejectsInvalidReplyProtocol(t *testing.T) {
	_, err := AcceptedReplyText(Protocol("responses"), "{\"state\":\"idle\",\"target\":\"done\",\"speak\":\"all set\"}")
	if err == nil || !strings.Contains(err.Error(), "unsupported llm reply protocol") {
		t.Fatalf("err=%v", err)
	}
}
