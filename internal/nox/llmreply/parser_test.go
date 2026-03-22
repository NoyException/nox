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
	reply := ParseLLMReply("<reply>\n<state>idle</state>\n<target>waiting for input</target>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "speak") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsScriptForNonWorkingStates(t *testing.T) {
	reply := ParseLLMReply("<reply>\n<state>idle</state>\n<target>waiting</target>\n<speak_ab12>\nwaiting\n</speak_ab12>\n<script_cd34 lang=\"starlark\">\nprint(\"nope\")\n</script_cd34>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(strings.Join(reply.ParseErrors, "\n"), "script blocks") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_RejectsUnexpectedTrailingContent(t *testing.T) {
	reply := ParseLLMReply("<reply>\n<state>working</state>\n<target>ok</target>\n<extra>nope</extra>\n</reply>")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "unexpected trailing content") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestParseLLMReply_AcceptsLeadingPreambleAndIgnoresTrailingTail(t *testing.T) {
	reply := mustParseReply(t, "preamble\n<reply>\n<state>idle</state>\n<target>waiting</target>\n<speak_ab12>\nwaiting on user\n</speak_ab12>\n</reply>\nthis tail should be ignored")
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

func TestParseLLMReply_ParsesMultilineSpeakAndScriptContainingLiteralClosingTagText(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>working</state>\n<target>updating parser</target>\n<speak_ab12>\nline one\nline two\n</speak_ab12>\n<script_cd34 lang=\"starlark\">\ntext = r\"\"\"</script>\nkeep parsing\n\"\"\"\nprint(text)\n</script_cd34>\n</reply>")
	if reply.Status.Speech != "line one\nline two" {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
	if !strings.Contains(reply.Script, "</script>") || !strings.Contains(reply.Script, "print(text)") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestParseLLMReply_StripsDirectLeadingNewlinesFromSpeak(t *testing.T) {
	reply := mustParseReply(t, "<reply>\n<state>idle</state>\n<target>waiting</target>\n<speak_ab12>\n\nfirst line\nsecond line\n</speak_ab12>\n</reply>")
	if reply.Status.Speech != "first line\nsecond line" {
		t.Fatalf("speech=%q", reply.Status.Speech)
	}
}

func TestParseLLMReply_RejectsLegacyFormat(t *testing.T) {
	reply := ParseLLMReply("state: working\ntarget: reading\n[starlark_begin]\nprint(\"legacy\")")
	if len(reply.ParseErrors) == 0 || !strings.Contains(reply.ParseErrors[0], "<reply>") {
		t.Fatalf("parse_errors=%#v", reply.ParseErrors)
	}
}

func TestAcceptedReplyText_TruncatesAtFirstClosingReply(t *testing.T) {
	accepted, err := AcceptedReplyText("prefix\n<reply>\n<state>working</state>\n<target>ok</target>\n</reply>\n<reply>\nignored\n</reply>")
	if err != nil {
		t.Fatalf("AcceptedReplyText: %v", err)
	}
	if accepted != "<reply>\n<state>working</state>\n<target>ok</target>\n</reply>" {
		t.Fatalf("accepted=%q", accepted)
	}
}
