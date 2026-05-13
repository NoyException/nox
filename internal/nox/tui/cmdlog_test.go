package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func TestCmdLog_RingBuffer(t *testing.T) {
	l := NewCmdLog(3)
	l.Append(CmdLogEntry{TS: time.Unix(1, 0), Kind: CmdLogHint, Text: "a"})
	l.Append(CmdLogEntry{TS: time.Unix(2, 0), Kind: CmdLogHint, Text: "b"})
	l.Append(CmdLogEntry{TS: time.Unix(3, 0), Kind: CmdLogHint, Text: "c"})
	l.Append(CmdLogEntry{TS: time.Unix(4, 0), Kind: CmdLogHint, Text: "d"})

	snap := l.Snapshot()
	if got, want := len(snap), 3; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if snap[0].Text != "b" || snap[1].Text != "c" || snap[2].Text != "d" {
		t.Fatalf("unexpected snapshot: %#v", snap)
	}
}

func TestCmdLog_Append_UpsertsByKey(t *testing.T) {
	l := NewCmdLog(3)
	l.Append(CmdLogEntry{TS: time.Unix(1, 0), Kind: CmdLogLLM, Key: "llm:r1", Text: "first"})
	l.Append(CmdLogEntry{TS: time.Unix(2, 0), Kind: CmdLogHint, Text: "keep"})
	l.Append(CmdLogEntry{TS: time.Unix(3, 0), Kind: CmdLogLLM, Key: "llm:r1", Text: "second"})

	snap := l.Snapshot()
	if got, want := len(snap), 2; got != want {
		t.Fatalf("len=%d want=%d snapshot=%#v", got, want, snap)
	}
	if snap[0].Text != "second" || snap[1].Text != "keep" {
		t.Fatalf("unexpected snapshot: %#v", snap)
	}
}

func TestWrapTaggedBody_PreservesInlineStyleAcrossWrappedLines(t *testing.T) {
	lines := wrapTaggedBody("", "[green::b]abcdefghij[-:-:-]", 5)
	if got, want := len(lines), 2; got != want {
		t.Fatalf("len=%d want=%d lines=%q", got, want, lines)
	}
	if !strings.HasPrefix(lines[0], "[green::b]") {
		t.Fatalf("first line lost style: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "[green::b]") {
		t.Fatalf("second line lost continued style: %q", lines[1])
	}
}

func TestEventToCmdLogEntries_LLMResponded(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r1",
			Provider:  "mock",
			Model:     "m",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"system","content":"sys"}`),
				json.RawMessage(`{"role":"user","content":"hello"}`),
			},
		}),
	}
	proj.Apply(reqEvt)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID:   "r1",
			Provider:    "mock",
			Model:       "m",
			Text:        "<reply>\n<state>\nidle\n</state>\n<target>\ndone\n</target>\n<speak>\nhello world\n</speak>\n</reply>",
			TotalTokens: 42,
		}),
	}
	proj.Apply(evt)

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogLLM {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogLLM)
	}
	if entries[0].Key != "llm:r1" {
		t.Fatalf("key=%q", entries[0].Key)
	}
	if entries[0].Text != "tokens=42" {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if !strings.Contains(entries[0].Detail, "request_id:") || !strings.Contains(entries[0].Detail, "total_tokens: 42") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
	if !strings.Contains(entries[0].Prompt, "[system]") || !strings.Contains(entries[0].Reply, "hello world") {
		t.Fatalf("prompt/reply not populated: %#v", entries[0])
	}
	if strings.Contains(entries[0].Text, "abnormal") {
		t.Fatalf("unexpected abnormal marker: %#v", entries[0])
	}
}

func TestEventToCmdLogEntries_LLMResponded_ResponsesJSONDoesNotMarkAbnormal(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r-json",
			Provider:  "saymycodetest",
			Model:     "gpt-5.4",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"developer","content":"return exactly one JSON object"}`),
			},
		}),
	}
	proj.Apply(reqEvt)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID:   "r-json",
			Provider:    "saymycodetest",
			Model:       "gpt-5.4",
			Text:        "{\n  \"state\": \"idle\",\n  \"target\": \"done\",\n  \"speak\": \"all set\"\n}",
			TotalTokens: 21,
		}),
	}
	proj.Apply(evt)

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if strings.Contains(entries[0].Text, "abnormal") {
		t.Fatalf("unexpected abnormal marker: %#v", entries[0])
	}
	if strings.Contains(entries[0].Detail, "reply_status: abnormal") {
		t.Fatalf("unexpected abnormal detail: %q", entries[0].Detail)
	}
	if !strings.Contains(entries[0].Reply, `"state": "idle"`) {
		t.Fatalf("reply=%q", entries[0].Reply)
	}
}

func TestEventToCmdLogEntries_SessionInfo(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeSessionInfo,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.SessionInfoPayload{
			Text: "diagnostic: agent check\nsession: 3",
		}),
	}

	entries := proj.EventToCmdLogEntries(evt)
	if len(entries) != 1 {
		t.Fatalf("entries=%d want 1", len(entries))
	}
	if got := entries[0].Text; !strings.Contains(got, "diagnostic: agent check") {
		t.Fatalf("entry text=%q missing diagnostic text", got)
	}
}

func TestEventToCmdLogEntries_LLMResponded_ShowsRawReplyWithoutIgnoredTailDecoration(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r2",
			Provider:  "mock",
			Model:     "m",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"user","content":"hello"}`),
			},
		}),
	}
	proj.Apply(reqEvt)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID: "r2",
			Provider:  "mock",
			Model:     "m",
			Text: "<reply>\n" +
				"<working_memory>\nfirst\n</working_memory>\n" +
				"<status>\n<state>working</state>\n<summary>ok</summary>\n</status>\n" +
				"<next_wake>1s</next_wake>\n<cancel>none</cancel>\n" +
				"<script>\n" +
				"session.delete(session_id=1)\n" +
				"</script>\n" +
				"</reply>\n" +
				"<reply>\n" +
				"<working_memory>\nsecond\n</working_memory>\n" +
				"<status>\n<state>working</state>\n<summary>bad</summary>\n</status>\n" +
				"<next_wake>1s</next_wake>\n<cancel>none</cancel>\n" +
				"</reply>\n",
		}),
	}
	proj.Apply(evt)

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if !strings.Contains(entries[0].Reply, "session.delete(session_id=1)") {
		t.Fatalf("reply=%q", entries[0].Reply)
	}
	if strings.Contains(entries[0].Reply, "[red]Ignored tail") {
		t.Fatalf("reply=%q", entries[0].Reply)
	}
	if !strings.Contains(entries[0].Reply, "<summary>bad</summary>") {
		t.Fatalf("reply=%q", entries[0].Reply)
	}
}

func TestEventToCmdLogEntries_LLMResponded_MarksAbnormalReply(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r3",
			Provider:  "mock",
			Model:     "m",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"user","content":"hello"}`),
			},
		}),
	}
	proj.Apply(reqEvt)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID: "r3",
			Provider:  "mock",
			Model:     "m",
			Text:      "<reply>\n<state>\nidle\n</state>\n</reply>",
		}),
	}
	proj.Apply(evt)

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if !strings.Contains(entries[0].Text, "abnormal") {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if !strings.Contains(entries[0].Detail, "reply_status: abnormal") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
	if !strings.Contains(entries[0].Detail, "missing required `<target>...</target>` block") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_LLMResponded_MarksIgnoredOuterContent(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r4",
			Provider:  "mock",
			Model:     "m",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"user","content":"hello"}`),
			},
		}),
	}
	proj.Apply(reqEvt)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID: "r4",
			Provider:  "mock",
			Model:     "m",
			Text:      "preamble\n<reply>\n<state>\nidle\n</state>\n<target>\nok\n</target>\n<speak>\nhi\n</speak>\n</reply>\ntail",
		}),
	}
	proj.Apply(evt)

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if !strings.Contains(entries[0].Text, "abnormal") {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if !strings.Contains(entries[0].Detail, "extra content outside the first <reply>...</reply> block was ignored") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_LLMResponded_MarksConcatenatedReplyBoundaryAsAbnormal(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r5",
			Provider:  "mock",
			Model:     "m",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"user","content":"hello"}`),
			},
		}),
	}
	proj.Apply(reqEvt)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID: "r5",
			Provider:  "mock",
			Model:     "m",
			Text:      "<reply>\n<state>\nidle\n</state>\n<target>\nfirst\n</target>\n<speak>\nfirst reply\n</speak>\n</reply><reply>\n<state>\nidle\n</state>\n<target>\nsecond\n</target>\n<speak>\nsecond reply\n</speak>\n</reply>",
		}),
	}
	proj.Apply(evt)

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if !strings.Contains(entries[0].Text, "abnormal") {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if !strings.Contains(entries[0].Detail, "extra content outside the first <reply>...</reply> block was ignored") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_ActionProgressCodeMoveCompleted(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 42,
			Kind:     string(action.KindCodeMove),
			Name:     "code_move",
			Status:   "completed",
			Summary:  "code.move src.txt -> dst.txt",
			Output: map[string]any{
				"from_path":     "src.txt",
				"to_path":       "dst.txt",
				"from_path_abs": "/workspace/src.txt",
				"to_path_abs":   "/workspace/dst.txt",
				"display":       "from:\n/workspace/src.txt\n\nto:\n/workspace/dst.txt",
			},
		}),
	}

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogOK {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogOK)
	}
	if got := entries[0].Text; got != "code.move: src.txt -> dst.txt" {
		t.Fatalf("text=%q", got)
	}
	if !strings.Contains(entries[0].Detail, "from:\n/workspace/src.txt") || !strings.Contains(entries[0].Detail, "to:\n/workspace/dst.txt") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_ActionProgressCodeMoveErrored(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(8)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 43,
			Kind:     string(action.KindCodeMove),
			Name:     "code_move",
			Status:   "errored",
			Summary:  "code.move: destination already exists: /workspace/dst.txt",
		}),
	}

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogError {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogError)
	}
	if got := entries[0].Text; got != "code.move: code.move: destination already exists: /workspace/dst.txt" {
		t.Fatalf("text=%q", got)
	}
	if got := entries[0].Detail; got != "code.move: destination already exists: /workspace/dst.txt" {
		t.Fatalf("detail=%q", got)
	}
}

func TestEventToCmdLogEntries_ActionProgressCodeTranscodeCompleted(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(9)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 44,
			Kind:     string(action.KindCodeWrite),
			Name:     "code_transcode",
			Status:   "completed",
			Summary:  "code.transcode note.txt -> utf-16le-bom",
			Output: map[string]any{
				"path":     "note.txt",
				"encoding": "utf-16le-bom",
				"changed":  true,
			},
		}),
	}

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogOK {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogOK)
	}
	if got := entries[0].Text; got != "code.transcode: note.txt -> utf-16le-bom" {
		t.Fatalf("text=%q", got)
	}
	if !strings.Contains(entries[0].Detail, "path:\nnote.txt") || !strings.Contains(entries[0].Detail, "encoding:\nutf-16le-bom") || !strings.Contains(entries[0].Detail, "changed:\nyes") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_ActionProgressCodeTranscodeErrored(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(10)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 45,
			Kind:     string(action.KindCodeWrite),
			Name:     "code_transcode",
			Status:   "errored",
			Summary:  "code.transcode: path is required",
		}),
	}

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogError {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogError)
	}
	if got := entries[0].Text; got != "code.transcode: code.transcode: path is required" {
		t.Fatalf("text=%q", got)
	}
	if got := entries[0].Detail; got != "code.transcode: path is required" {
		t.Fatalf("detail=%q", got)
	}
}

func TestCmdLog_LLMRespondedSameRequestID_ReplacesExistingEntry(t *testing.T) {
	proj := NewProjection(10, 10)
	log := NewCmdLog(10)
	tid := uint64(3)
	reqEvt := event.Event{
		TS:        time.Unix(9, 0),
		Type:      event.TypeLLMRequested,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
			RequestID: "r1",
			Provider:  "mock",
			Model:     "m",
			Messages: []json.RawMessage{
				json.RawMessage(`{"role":"user","content":"hello"}`),
			},
		}),
	}
	proj.Apply(reqEvt)

	evt1 := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID:   "r1",
			Provider:    "mock",
			Model:       "m",
			Text:        "reply v1",
			TotalTokens: 10,
		}),
	}
	proj.Apply(evt1)
	for _, entry := range proj.EventToCmdLogEntries(evt1) {
		log.Append(entry)
	}

	evt2 := event.Event{
		TS:        time.Unix(11, 0),
		Type:      event.TypeLLMResponded,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
			RequestID:   "r1",
			Provider:    "mock",
			Model:       "m",
			Text:        "reply v2",
			TotalTokens: 11,
		}),
	}
	proj.Apply(evt2)
	for _, entry := range proj.EventToCmdLogEntries(evt2) {
		log.Append(entry)
	}

	snap := log.Snapshot()
	if got, want := len(snap), 1; got != want {
		t.Fatalf("len=%d want=%d snapshot=%#v", got, want, snap)
	}
	if snap[0].Key != "llm:r1" {
		t.Fatalf("key=%q", snap[0].Key)
	}
	if !strings.Contains(snap[0].Reply, "reply v2") || strings.Contains(snap[0].Reply, "reply v1") {
		t.Fatalf("reply=%q", snap[0].Reply)
	}
}

func TestEventToCmdLogEntries_IrrelevantEvent(t *testing.T) {
	proj := NewProjection(10, 10)
	evt := event.Event{TS: time.Unix(10, 0), Type: event.TypeSessionCreated}
	entries := proj.EventToCmdLogEntries(evt)
	if len(entries) != 0 {
		t.Fatalf("expected no entries, got %#v", entries)
	}
}

func TestEventToCmdLogEntries_AgentSpokeProducesChatEntry(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeAgentSpoke,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.AgentSpokePayload{
			Speech: "need parent choice now",
		}),
	}
	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogReply {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogReply)
	}
	if entries[0].Text != "Agent: need parent choice now" {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if entries[0].Reply != "need parent choice now" {
		t.Fatalf("reply=%q", entries[0].Reply)
	}
}

func TestEventToCmdLogEntries_TerminalPreviewShowsFullCommand(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(5)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 11,
			Kind:     string(action.KindTerminal),
			Name:     "terminal",
			Status:   "running",
			Summary:  `powershell.exe go test ./...`,
			Display:  "command:\npowershell.exe go test ./...\n\ncwd:\nD:/Projects/Go/nox",
			Output: map[string]any{
				"preview_kind": "terminal_request",
				"command_line": `powershell.exe go test ./...`,
			},
		}),
	}

	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogAction {
		t.Fatalf("kind=%s want=%s", entries[0].Kind, CmdLogAction)
	}
	if entries[0].Text != `powershell.exe go test ./...` {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if !strings.Contains(entries[0].Detail, "cwd:") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_ActionProgressErrorUsesFirstLineAndKeepsDetail(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 9,
			Name:     "apply_patch",
			Status:   "errored",
			Summary:  "apply_patch failed\n\nProblem:\na patch hunk could not be located in the current file content\n\nHow to fix:\n- Read the file again.",
		}),
	}
	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 1; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Text != "apply_patch: apply_patch failed" {
		t.Fatalf("text=%q", entries[0].Text)
	}
	if !strings.Contains(entries[0].Detail, "How to fix:") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
}

func TestEventToCmdLogEntries_ApplyPatchSuccessShowsFilesAndDiffDetail(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 9,
			Kind:     "apply_patch",
			Name:     "apply_patch",
			Status:   "completed",
			Summary:  "apply_patch success: 2 files: foo.txt, bar.txt",
			Output: map[string]any{
				"results": []map[string]any{
					{"path": "foo.txt", "path_exists": true, "err": ""},
					{"path": "bar.txt", "path_exists": true, "err": ""},
				},
				"files": []string{"foo.txt", "bar.txt"},
				"diff":  "*** Begin Patch\n*** Update File: foo.txt\n@@\n-old\n+new\n*** Update File: bar.txt\n@@\n-old2\n+new2\n*** End Patch",
			},
		}),
	}
	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 2; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogOK || entries[1].Kind != CmdLogOK {
		t.Fatalf("kinds=%v", []CmdLogKind{entries[0].Kind, entries[1].Kind})
	}
	if entries[0].Text != "apply_patch: foo.txt" || entries[1].Text != "apply_patch: bar.txt" {
		t.Fatalf("texts=%q / %q", entries[0].Text, entries[1].Text)
	}
	if !strings.Contains(entries[0].Detail, "Patch:") || !strings.Contains(entries[0].Detail, "*** Update File: foo.txt") || strings.Contains(entries[0].Detail, "*** Update File: bar.txt") {
		t.Fatalf("detail=%q", entries[0].Detail)
	}
	if !strings.Contains(entries[1].Detail, "Patch:") || !strings.Contains(entries[1].Detail, "*** Update File: bar.txt") || strings.Contains(entries[1].Detail, "*** Update File: foo.txt") {
		t.Fatalf("detail=%q", entries[1].Detail)
	}
}

func TestEventToCmdLogEntries_ApplyPatchPartialFailureShowsPerFileEntries(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	evt := event.Event{
		TS:        time.Unix(10, 0),
		Type:      event.TypeActionProgress,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			ActionID: 9,
			Kind:     "apply_patch",
			Name:     "apply_patch",
			Status:   "errored",
			Summary:  "apply_patch partial failure",
			Output: map[string]any{
				"results": []map[string]any{
					{"path": "foo.txt", "path_exists": true, "err": ""},
					{"path": "bar.txt", "path_exists": true, "err": "hunk not found"},
				},
				"diff": "*** Begin Patch\n*** Update File: foo.txt\n@@\n-old\n+new\n*** Update File: bar.txt\n@@\n-miss\n+hit\n*** End Patch",
			},
		}),
	}
	entries := proj.EventToCmdLogEntries(evt)
	if got, want := len(entries), 2; got != want {
		t.Fatalf("len=%d want=%d", got, want)
	}
	if entries[0].Kind != CmdLogOK {
		t.Fatalf("kind[0]=%s want=%s", entries[0].Kind, CmdLogOK)
	}
	if entries[1].Kind != CmdLogError {
		t.Fatalf("kind[1]=%s want=%s", entries[1].Kind, CmdLogError)
	}
	if entries[1].Text != "apply_patch: bar.txt failed" {
		t.Fatalf("text=%q", entries[1].Text)
	}
	if !strings.Contains(entries[1].Detail, "Error:\nhunk not found") || !strings.Contains(entries[1].Detail, "*** Update File: bar.txt") {
		t.Fatalf("detail=%q", entries[1].Detail)
	}
}

func TestProjection_ApplyIfNew_DedupesRepeatedSeqForLogs(t *testing.T) {
	proj := NewProjection(10, 10)
	tid := uint64(7)
	evt := event.Event{
		Seq:       3,
		TS:        time.Unix(10, 0),
		Type:      event.TypeStatusUpdated,
		SessionID: &tid,
		Payload: event.MustMarshalPayload(event.StatusUpdatedPayload{
			Status: llmreply.AgentStatus{State: llmreply.StateIdle, Target: "waiting", Speech: "single speech"},
		}),
	}
	if !proj.ApplyIfNew(evt) {
		t.Fatal("first event should apply")
	}
	if proj.ApplyIfNew(evt) {
		t.Fatal("duplicate seq should not apply")
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		in   string
		want LogLevel
		ok   bool
	}{
		{"debug", LogDebug, true},
		{"info", LogInfo, true},
		{"warn", LogWarn, true},
		{"error", LogError, true},
		{"", LogInfo, true},
		{"nope", LogInfo, false},
	}
	for _, c := range cases {
		got, err := ParseLogLevel(c.in)
		if c.ok && err != nil {
			t.Fatalf("ParseLogLevel(%q) unexpected err: %v", c.in, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("ParseLogLevel(%q) expected err", c.in)
		}
		if got != c.want {
			t.Fatalf("ParseLogLevel(%q)=%v want %v", c.in, got, c.want)
		}
	}
}

func TestFormatCmdLogEntryLines_PendingUsesPendingKindAndBody(t *testing.T) {
	entry := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogPending,
		SID:  3,
		Text: "User: queued user message",
	}
	lines := FormatCmdLogEntryLines(entry, 120)
	if len(lines) == 0 {
		t.Fatal("expected rendered lines")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "pending") {
		t.Fatalf("render=%q", joined)
	}
	if !strings.Contains(joined, "User: queued user message") {
		t.Fatalf("render=%q", joined)
	}
}

func TestFormatCmdLogEntryLines_DiscardedUsesDiscardedKindWithGrayStrike(t *testing.T) {
	entry := CmdLogEntry{
		TS:        time.Unix(10, 0),
		Kind:      CmdLogDiscarded,
		SID:       3,
		Text:      "User: queued user message",
		Discarded: true,
	}
	lines := FormatCmdLogEntryLines(entry, 120)
	if len(lines) == 0 {
		t.Fatal("expected rendered lines")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "discarded") {
		t.Fatalf("render=%q", joined)
	}
	if !strings.Contains(joined, "[gray::s]") {
		t.Fatalf("render=%q", joined)
	}
	if !strings.Contains(joined, "User: queued user message") {
		t.Fatalf("render=%q", joined)
	}
}

func TestFormatCmdLogEntryLines_DeliveredUsesDeliveredKind(t *testing.T) {
	entry := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogDelivered,
		SID:  3,
		Text: "User: hello",
	}
	lines := FormatCmdLogEntryLines(entry, 120)
	if len(lines) == 0 {
		t.Fatal("expected rendered lines")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "delivered") {
		t.Fatalf("render=%q", joined)
	}
	if !strings.Contains(joined, "User: hello") {
		t.Fatalf("render=%q", joined)
	}
}

func TestFormatCmdLogEntry_RuntimeLevel(t *testing.T) {
	e := CmdLogEntry{TS: time.Unix(10, 0), Kind: CmdLogRuntime, Level: LogWarn, Text: "hello"}
	s := FormatCmdLogEntry(e)
	if want := "log/warn"; !contains(s, want) {
		t.Fatalf("expected %q in %q", want, s)
	}
}

func TestFormatCmdLogEntryLines_RendersAgentMarkdown(t *testing.T) {
	e := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogReply,
		Text: "Agent: # Title\n- item\n`code`",
	}
	lines := FormatCmdLogEntryLines(e, 80)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Agent") {
		t.Fatalf("joined=%q", joined)
	}
	if !strings.Contains(joined, "[yellow::b]Title") {
		t.Fatalf("joined=%q", joined)
	}
	if !strings.Contains(joined, "[teal]-[-] item") {
		t.Fatalf("joined=%q", joined)
	}
	if !strings.Contains(joined, "[green::b]code") {
		t.Fatalf("joined=%q", joined)
	}
}

func TestFormatCmdLogEntryLines_AgentReplyStartsInline(t *testing.T) {
	e := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogReply,
		Text: "Agent: first line\nsecond line",
	}
	lines := FormatCmdLogEntryLines(e, 120)
	if len(lines) == 0 {
		t.Fatal("expected rendered lines")
	}
	if !strings.Contains(lines[0], "Agent:") || !strings.Contains(lines[0], "first line") {
		t.Fatalf("first line=%q", lines[0])
	}
}

func TestFormatCmdLogEntryLines_AgentCodeSpanDoesNotParseUnderscoreInsideCode(t *testing.T) {
	e := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogReply,
		Text: "Agent: `a_b`",
	}
	lines := FormatCmdLogEntryLines(e, 120)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "[green::b]a_b") {
		t.Fatalf("joined=%q", joined)
	}
	if strings.Contains(joined, "[::i]") {
		t.Fatalf("underscore inside code span should not create emphasis, joined=%q", joined)
	}
}

func TestRenderMarkdownForTUIView_DoesNotItalicizeUnderscoreInsideWord(t *testing.T) {
	rendered := renderMarkdownForTUIView("a_b")
	if rendered != "a_b" {
		t.Fatalf("rendered=%q", rendered)
	}
}

func TestFormatCmdLogEntryLines_EscapesBracketText(t *testing.T) {
	e := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogAction,
		Text: `powershell.exe Write-Host "[ok]"`,
	}
	lines := FormatCmdLogEntryLines(e, 80)
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "[ok]") {
		t.Fatalf("joined=%q should escape bracket tags", joined)
	}
	if !strings.Contains(joined, "[[]ok[]") {
		t.Fatalf("joined=%q should contain escaped brackets", joined)
	}
}

func TestFormatCmdLogEntryLines_DoesNotEmitVisualBlankLinesForEscapedHint(t *testing.T) {
	e := CmdLogEntry{
		TS:   time.Unix(10, 0),
		Kind: CmdLogHint,
		Text: "Dangerous tools: APPROVE <sid> <action_id|ALL> [reason] | REJECT <sid> <action_id|ALL> [reason]",
	}
	lines := FormatCmdLogEntryLines(e, 40)
	for i, line := range lines {
		if visuallyEmptyTaggedLine(line) {
			t.Fatalf("line %d is unexpectedly blank: %#v", i, lines)
		}
	}
}

func TestBuildCmdLogPreviewTabs_LLMKeepsPromptTabAndPlainReplyTab(t *testing.T) {
	entry := CmdLogEntry{
		Kind:   CmdLogLLM,
		Detail: "session_id: 7",
		Prompt: "[system]\nfirst prompt block",
		Reply:  "# heading\n<reply>\n<body>raw</body>\n</reply>",
	}

	tabs := buildCmdLogPreviewTabs(entry)
	if len(tabs) != 3 {
		t.Fatalf("tabs=%#v", tabs)
	}
	if tabs[0].name != "Meta" || tabs[1].name != "Prompt" || tabs[2].name != "Reply" {
		t.Fatalf("tab order=%#v", tabs)
	}
	if !strings.Contains(tabs[1].display, "first prompt block") {
		t.Fatalf("prompt tab display=%q", tabs[1].display)
	}
	if strings.Contains(tabs[2].display, "[yellow::b]") {
		t.Fatalf("reply tab should be plain escaped text, got=%q", tabs[2].display)
	}
	if tabs[2].display != entry.Reply {
		t.Fatalf("reply tab should keep raw reply text, got=%q", tabs[2].display)
	}
	if strings.Contains(tabs[2].display, "first prompt block") {
		t.Fatalf("reply tab should not include prompt content, got=%q", tabs[2].display)
	}
}

func TestRuntimeLogWriter_BuffersInsteadOfAppendingDirectly(t *testing.T) {
	app := NewApp(nil, NewProjection(10, 10))
	w := app.RuntimeLogWriter(LogInfo)

	n, err := w.Write([]byte("hello runtime\n"))
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if n == 0 {
		t.Fatal("expected bytes written")
	}
	if got := len(app.cmdlog.Snapshot()); got == 0 {
		// help lines exist; keep going
	} else {
		last := app.cmdlog.Snapshot()[got-1]
		if strings.Contains(last.Text, "hello runtime") {
			t.Fatalf("runtime log should not append directly to cmdlog; got last=%q", last.Text)
		}
	}

	entries := app.runtimeLog.Drain()
	if len(entries) != 1 {
		t.Fatalf("drain len=%d want 1", len(entries))
	}
	if entries[0].Text != "hello runtime" {
		t.Fatalf("entry text=%q want %q", entries[0].Text, "hello runtime")
	}
	if entries[0].Kind != CmdLogRuntime {
		t.Fatalf("entry kind=%s want %s", entries[0].Kind, CmdLogRuntime)
	}
}

func TestRuntimeLogBuffer_DrainOrder(t *testing.T) {
	buf := newRuntimeLogBuffer(10)
	buf.Append(CmdLogEntry{TS: time.Unix(1, 0), Kind: CmdLogRuntime, Text: "a"})
	buf.Append(CmdLogEntry{TS: time.Unix(2, 0), Kind: CmdLogRuntime, Text: "b"})

	entries := buf.Drain()
	if len(entries) != 2 {
		t.Fatalf("len=%d want 2", len(entries))
	}
	if entries[0].Text != "a" || entries[1].Text != "b" {
		t.Fatalf("unexpected drain order: %#v", entries)
	}
	if got := len(buf.Drain()); got != 0 {
		t.Fatalf("expected empty after drain, got %d", got)
	}
}

func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}
