package llmreply

import "strings"

type ReasoningMemEntryKind string

const (
	ReasoningMemEntryKindAgent ReasoningMemEntryKind = "agent"
	ReasoningMemEntryKindUser  ReasoningMemEntryKind = "user"
)

type ReasoningMemEntry struct {
	Kind           ReasoningMemEntryKind `json:"kind"`
	Turn           uint64                `json:"turn,omitempty"`
	UnixTime       int64                 `json:"unix_time"`
	UserSay        string                `json:"user_say,omitempty"`
	AssistantReply string                `json:"assistant_reply,omitempty"`
	LLMReply       *LLMReply             `json:"llm_reply,omitempty"`
}

type ReasoningMem struct {
	Entries []ReasoningMemEntry `json:"entries,omitempty"`
}

func (m *ReasoningMem) appendEntry(entry ReasoningMemEntry) {
	if len(m.Entries) == 0 {
		m.Entries = append(m.Entries, entry)
		return
	}
	// 保持小的时间在前面，大的时间在后面，冒泡
	for i := len(m.Entries) - 1; i >= 0; i-- {
		if m.Entries[i].UnixTime <= entry.UnixTime {
			m.Entries = append(m.Entries[:i+1], m.Entries[i:]...)
			m.Entries[i+1] = entry
			return
		}
	}
}

func (m *ReasoningMem) AppendUserSay(say string, timestamp int64, turn uint64) {
	m.appendEntry(ReasoningMemEntry{
		Kind:     ReasoningMemEntryKindUser,
		Turn:     turn,
		UnixTime: timestamp,
		UserSay:  say,
	})
}

func (m *ReasoningMem) AppendLLMReply(reply *LLMReply, acceptedReply string, timestamp int64, turn uint64) {
	if reply == nil {
		return
	}
	if len(reply.ParseErrors) > 0 {
		return
	}
	acceptedReply = strings.TrimSpace(acceptedReply)
	if acceptedReply == "" && strings.TrimSpace(reply.Status.Speech) == "" {
		return
	}
	m.appendEntry(ReasoningMemEntry{
		Kind:           ReasoningMemEntryKindAgent,
		Turn:           turn,
		UnixTime:       timestamp,
		AssistantReply: acceptedReply,
		LLMReply:       reply,
	})
}
