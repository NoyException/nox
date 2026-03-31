package persist

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

const (
	metadataDirName      = ".nox"
	sessionStateDirName  = "session-state"
	sessionEventsRelPath = "events.jsonl"
	sessionContextName   = "context.json"
)

type SessionRecord struct {
	SessionID       uint64               `json:"session_id"`
	AgentID         uint64               `json:"agent_id,omitempty"`
	Status          string               `json:"status,omitempty"`
	LastUserInputAt time.Time            `json:"last_user_input_at,omitempty"`
	Session         *session.Session     `json:"session,omitempty"`
	LLMConfig       SessionLLMConfig     `json:"llm_config,omitempty"`
	LocalContext    agent.LocalContext   `json:"local_context,omitempty"`
	AgentMeta       agent.PersistedMeta  `json:"agent_meta,omitempty"`
	AgentStatus     llmreply.AgentStatus `json:"agent_status,omitempty"`
	LastEventSeq    event.Seq            `json:"last_event_seq,omitempty"`
}

type SessionLLMConfig struct {
	ProviderName string `json:"provider_name,omitempty"`
}

type sessionRecordJSON struct {
	SessionID       uint64                  `json:"session_id,omitempty"`
	Status          string                  `json:"status,omitempty"`
	LastUserInputAt time.Time               `json:"last_user_input_at,omitempty"`
	Session         *session.Session        `json:"session,omitempty"`
	LLM             *sessionRecordLLMJSON   `json:"llm,omitempty"`
	Agent           *sessionRecordAgentJSON `json:"agent,omitempty"`
	LocalContext    agent.LocalContext      `json:"local_context,omitempty"`
	LastEventSeq    event.Seq               `json:"last_event_seq,omitempty"`
}

type sessionRecordLLMJSON struct {
	ProviderName string `json:"provider_name,omitempty"`
}

type sessionRecordAgentJSON struct {
	ID     uint64               `json:"id,omitempty"`
	Status llmreply.AgentStatus `json:"status,omitempty"`
	Meta   agent.PersistedMeta  `json:"meta,omitempty"`
}

func (r SessionRecord) MarshalJSON() ([]byte, error) {
	wire := sessionRecordJSON{
		SessionID:       r.SessionID,
		Status:          strings.TrimSpace(r.Status),
		LastUserInputAt: r.LastUserInputAt,
		Session:         r.Session,
		LocalContext:    r.LocalContext,
		LastEventSeq:    r.LastEventSeq,
	}
	if strings.TrimSpace(r.LLMConfig.ProviderName) != "" {
		wire.LLM = &sessionRecordLLMJSON{
			ProviderName: strings.TrimSpace(r.LLMConfig.ProviderName),
		}
	}
	if r.AgentID != 0 || r.AgentStatus.State != "" || !persistedMetaEmpty(r.AgentMeta) {
		wire.Agent = &sessionRecordAgentJSON{
			ID:     r.AgentID,
			Status: r.AgentStatus,
			Meta:   r.AgentMeta,
		}
	}
	return json.Marshal(wire)
}

func (r *SessionRecord) UnmarshalJSON(data []byte) error {
	if r == nil {
		return nil
	}
	var wire sessionRecordJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*r = SessionRecord{
		SessionID:       wire.SessionID,
		Status:          strings.TrimSpace(wire.Status),
		LastUserInputAt: wire.LastUserInputAt,
		Session:         wire.Session,
		LocalContext:    wire.LocalContext,
		LastEventSeq:    wire.LastEventSeq,
	}
	if wire.LLM != nil {
		r.LLMConfig = SessionLLMConfig{
			ProviderName: strings.TrimSpace(wire.LLM.ProviderName),
		}
	}
	if wire.Agent != nil {
		r.AgentID = wire.Agent.ID
		r.AgentStatus = wire.Agent.Status
		r.AgentMeta = wire.Agent.Meta
	}
	if r.SessionID == 0 && r.Session != nil {
		r.SessionID = uint64(r.Session.ID)
	}
	if r.Status == "" && r.Session != nil {
		r.Status = string(r.Session.Status)
	}
	return nil
}

func persistedMetaEmpty(meta agent.PersistedMeta) bool {
	return !meta.Blocked &&
		!meta.StatusBlocked &&
		!meta.ApprovalBlocked &&
		!meta.AwaitingReplyScriptResult &&
		!meta.StopRequested &&
		strings.TrimSpace(meta.StopReason) == "" &&
		!meta.PendingContinueDelivery &&
		!meta.LLMResumeRequested &&
		meta.LastLLMRequestUnix == 0 &&
		meta.NextLLMRequestSeq == 0 &&
		strings.TrimSpace(meta.LastSettledRequestID) == "" &&
		meta.LastSettledRequestSeq == 0 &&
		len(meta.PendingApprovalActionIDs) == 0 &&
		len(meta.PendingDescendantBlockers) == 0 &&
		len(meta.PendingActionIDs) == 0
}

type SessionStore struct {
	rootDir string
}

func (s *SessionStore) SplitMainLogBySession() bool {
	if s == nil {
		return false
	}
	return strings.EqualFold(filepath.Base(strings.TrimSpace(s.rootDir)), metadataDirName)
}

func MetadataRoot(workspaceRoot string) string {
	trimmed := strings.TrimSpace(workspaceRoot)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(filepath.Join(trimmed, metadataDirName))
	}
	return filepath.Join(abs, metadataDirName)
}

func DefaultLogPath(workspaceRoot string) string {
	root := MetadataRoot(workspaceRoot)
	if root == "" {
		return ""
	}
	return filepath.Join(root, sessionEventsRelPath)
}

func NewSessionStoreFromLogPath(logPath string) *SessionStore {
	root := SessionStateRoot(logPath)
	if root == "" {
		return nil
	}
	return &SessionStore{rootDir: root}
}

func SessionStateRoot(logPath string) string {
	trimmed := strings.TrimSpace(logPath)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if strings.EqualFold(clean, os.DevNull) {
		return ""
	}
	if strings.EqualFold(filepath.Base(clean), sessionEventsRelPath) {
		if strings.EqualFold(filepath.Base(filepath.Dir(clean)), metadataDirName) {
			return filepath.Dir(clean)
		}
		return filepath.Dir(clean)
	}
	if strings.EqualFold(filepath.Base(clean), metadataDirName) {
		return clean
	}
	if filepath.Ext(clean) != "" {
		return filepath.Join(filepath.Dir(clean), sessionStateDirName)
	}
	return filepath.Join(clean, sessionStateDirName)
}

func (s *SessionStore) RootDir() string {
	if s == nil {
		return ""
	}
	return s.rootDir
}

func (s *SessionStore) Ensure() error {
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return nil
	}
	return os.MkdirAll(filepath.Join(s.rootDir, "sessions"), 0o755)
}

func (s *SessionStore) sessionDir(id session.ID) string {
	return filepath.Join(s.rootDir, "sessions", fmt.Sprintf("%d", id))
}

func (s *SessionStore) sessionEventsPath(id session.ID) string {
	return filepath.Join(s.sessionDir(id), sessionEventsRelPath)
}

func (s *SessionStore) sessionContextPath(id session.ID) string {
	return filepath.Join(s.sessionDir(id), sessionContextName)
}

func writeJSONFileAtomically(path string, value any) error {
	if strings.TrimSpace(path) == "" {
		return os.ErrInvalid
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (s *SessionStore) SessionEventsPath(id session.ID) string {
	if s == nil || id == 0 {
		return ""
	}
	return s.sessionEventsPath(id)
}

func (s *SessionStore) SessionContextPath(id session.ID) string {
	if s == nil || id == 0 {
		return ""
	}
	return s.sessionContextPath(id)
}

func (s *SessionStore) AppendEvent(evt event.Event) error {
	if s == nil || evt.SessionID == nil || *evt.SessionID == 0 {
		return nil
	}
	if shouldSkipSessionEventPersistence(evt.Type) {
		return nil
	}
	if err := s.Ensure(); err != nil {
		return err
	}
	sid := session.ID(*evt.SessionID)
	dir := s.sessionDir(sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	w, err := event.NewWriterAppend(s.sessionEventsPath(sid))
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	if err := w.Append(evt); err != nil {
		return err
	}
	return w.Flush()
}

func shouldSkipSessionEventPersistence(eventType string) bool {
	switch eventType {
	case event.TypePermissionRequested,
		event.TypePermissionGranted,
		event.TypePermissionRejected,
		event.TypeUserApprovalRequested,
		event.TypeUserApprovalGranted,
		event.TypeUserApprovalRejected:
		return true
	default:
		return false
	}
}

func (s *SessionStore) WriteSessionRecords(records []SessionRecord) error {
	if s == nil {
		return nil
	}
	if err := s.Ensure(); err != nil {
		return err
	}
	sorted := append([]SessionRecord(nil), records...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].SessionID < sorted[j].SessionID
	})
	keep := make(map[session.ID]struct{}, len(sorted))
	for _, record := range sorted {
		sid := session.ID(record.SessionID)
		if sid == 0 {
			continue
		}
		keep[sid] = struct{}{}
		if err := os.MkdirAll(s.sessionDir(sid), 0o755); err != nil {
			return err
		}
		if err := writeJSONFileAtomically(s.sessionContextPath(sid), record); err != nil {
			return err
		}
	}
	if err := s.removeStaleSessionContexts(keep); err != nil {
		return err
	}
	return nil
}

func (s *SessionStore) WriteSessionRecord(record SessionRecord) error {
	if s == nil {
		return nil
	}
	sid := session.ID(record.SessionID)
	if sid == 0 {
		return nil
	}
	if err := s.Ensure(); err != nil {
		return err
	}
	if err := os.MkdirAll(s.sessionDir(sid), 0o755); err != nil {
		return err
	}
	return writeJSONFileAtomically(s.sessionContextPath(sid), record)
}

func (s *SessionStore) removeStaleSessionContexts(keep map[session.ID]struct{}) error {
	if s == nil {
		return nil
	}
	sessionsDir := filepath.Join(s.rootDir, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id, err := strconv.ParseUint(entry.Name(), 10, 64)
		if err != nil || id == 0 {
			continue
		}
		sid := session.ID(id)
		if _, ok := keep[sid]; ok {
			continue
		}
		if err := os.Remove(s.sessionContextPath(sid)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (s *SessionStore) DeleteSessionData(ids []session.ID) error {
	if s == nil || len(ids) == 0 {
		return nil
	}
	for _, sid := range ids {
		if sid == 0 {
			continue
		}
		if err := os.RemoveAll(s.sessionDir(sid)); err != nil {
			return err
		}
	}
	return nil
}

func (s *SessionStore) HasData() (bool, error) {
	if s == nil {
		return false, nil
	}
	sessionsDir := filepath.Join(s.rootDir, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		sid, err := strconv.ParseUint(entry.Name(), 10, 64)
		if err != nil || sid == 0 {
			continue
		}
		if _, err := os.Stat(s.sessionContextPath(session.ID(sid))); err == nil {
			return true, nil
		}
		if _, err := os.Stat(s.sessionEventsPath(session.ID(sid))); err == nil {
			return true, nil
		}
	}
	return false, nil
}

func (s *SessionStore) ReadSessionEvents(id session.ID) ([]event.Event, error) {
	if s == nil || id == 0 {
		return nil, nil
	}
	path := s.sessionEventsPath(id)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return event.ReadFile(path)
}

func (s *SessionStore) SessionIssue(id session.ID) string {
	if s == nil || id == 0 {
		return ""
	}
	if _, err := s.ReadSessionRecord(id); err != nil {
		return fmt.Sprintf("session %d persisted data is invalid: %v", id, err)
	}
	if _, err := s.ReadSessionEvents(id); err != nil {
		return fmt.Sprintf("session %d persisted data is invalid: %v", id, err)
	}
	return ""
}

func (s *SessionStore) ReadSessionRecord(id session.ID) (SessionRecord, error) {
	if s == nil || id == 0 {
		return SessionRecord{}, nil
	}
	path := s.sessionContextPath(id)
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		data, err := os.ReadFile(path)
		if err == nil {
			var out SessionRecord
			if err := json.Unmarshal(data, &out); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					lastErr = err
					time.Sleep(10 * time.Millisecond)
					continue
				}
				return SessionRecord{}, err
			}
			if out.SessionID == 0 {
				out.SessionID = uint64(id)
			}
			return out, nil
		}
		if !os.IsNotExist(err) {
			return SessionRecord{}, err
		}
		lastErr = err
		time.Sleep(10 * time.Millisecond)
	}
	if os.IsNotExist(lastErr) {
		return SessionRecord{}, os.ErrNotExist
	}
	if lastErr != nil {
		return SessionRecord{}, lastErr
	}
	return SessionRecord{}, os.ErrNotExist
}

func (s *SessionStore) ReadAllRecords() ([]SessionRecord, error) {
	if s == nil {
		return nil, nil
	}
	ids, err := s.sessionIDs()
	if err != nil {
		return nil, err
	}
	out := make([]SessionRecord, 0, len(ids))
	for _, sid := range ids {
		record, err := s.ReadSessionRecord(sid)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SessionID < out[j].SessionID
	})
	return out, nil
}

func SessionRecordSortLess(a SessionRecord, b SessionRecord) bool {
	aHasInput := !a.LastUserInputAt.IsZero()
	bHasInput := !b.LastUserInputAt.IsZero()
	if aHasInput != bHasInput {
		return !aHasInput
	}
	if aHasInput && bHasInput && !a.LastUserInputAt.Equal(b.LastUserInputAt) {
		return a.LastUserInputAt.After(b.LastUserInputAt)
	}
	return a.SessionID > b.SessionID
}

func (s *SessionStore) ReadAllEvents() ([]event.Event, error) {
	if s == nil {
		return nil, nil
	}
	ids, err := s.sessionIDs()
	if err != nil {
		return nil, err
	}
	out := make([]event.Event, 0)
	for _, sid := range ids {
		events, err := s.ReadSessionEvents(sid)
		if err != nil {
			continue
		}
		out = append(out, events...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq == out[j].Seq {
			return out[i].ID < out[j].ID
		}
		return out[i].Seq < out[j].Seq
	})
	return out, nil
}

func (s *SessionStore) sessionIDs() ([]session.ID, error) {
	if s == nil {
		return nil, nil
	}
	seen := map[session.ID]struct{}{}
	sessionsDir := filepath.Join(s.rootDir, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id, err := strconv.ParseUint(entry.Name(), 10, 64)
		if err != nil || id == 0 {
			continue
		}
		sid := session.ID(id)
		if _, err := os.Stat(s.sessionContextPath(sid)); err == nil {
			seen[sid] = struct{}{}
			continue
		}
		if _, err := os.Stat(s.sessionEventsPath(sid)); err == nil {
			seen[sid] = struct{}{}
		}
	}
	return sortedSessionIDs(seen), nil
}

func sortedSessionIDs(seen map[session.ID]struct{}) []session.ID {
	if len(seen) == 0 {
		return nil
	}
	ids := make([]session.ID, 0, len(seen))
	for sid := range seen {
		ids = append(ids, sid)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
