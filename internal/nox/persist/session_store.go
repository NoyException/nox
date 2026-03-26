package persist

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

const (
	sessionStateDirName  = "session-state"
	sessionEventsRelPath = "events.jsonl"
	sessionIndexFileName = "index.json"
)

type SessionRecord struct {
	SessionID    uint64             `json:"session_id"`
	AgentID      uint64             `json:"agent_id,omitempty"`
	Status       string             `json:"status,omitempty"`
	Session      *session.Session   `json:"session,omitempty"`
	LocalContext agent.LocalContext `json:"local_context,omitempty"`
	AgentStatus  llmreply.Status    `json:"agent_status,omitempty"`
	LastEventSeq event.Seq          `json:"last_event_seq,omitempty"`
}

type SessionIndex struct {
	Sessions []SessionRecord `json:"sessions,omitempty"`
}

type SessionStore struct {
	rootDir string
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
		return filepath.Dir(clean)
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

func (s *SessionStore) indexPath() string {
	return filepath.Join(s.rootDir, sessionIndexFileName)
}

func (s *SessionStore) SessionEventsPath(id session.ID) string {
	if s == nil || id == 0 {
		return ""
	}
	return s.sessionEventsPath(id)
}

func (s *SessionStore) AppendEvent(evt event.Event) error {
	if s == nil || evt.SessionID == nil || *evt.SessionID == 0 {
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

func (s *SessionStore) WriteIndex(records []SessionRecord) error {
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
	data, err := json.MarshalIndent(SessionIndex{Sessions: sorted}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(s.indexPath(), data, 0o600)
}

func (s *SessionStore) ReadIndex() (SessionIndex, error) {
	if s == nil {
		return SessionIndex{}, nil
	}
	data, err := os.ReadFile(s.indexPath())
	if err != nil {
		if os.IsNotExist(err) {
			return SessionIndex{}, nil
		}
		return SessionIndex{}, err
	}
	var out SessionIndex
	if err := json.Unmarshal(data, &out); err != nil {
		return SessionIndex{}, err
	}
	return out, nil
}

func (s *SessionStore) HasIndex() bool {
	if s == nil {
		return false
	}
	_, err := os.Stat(s.indexPath())
	return err == nil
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
			return nil, err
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
	index, err := s.ReadIndex()
	if err != nil {
		return nil, err
	}
	for _, record := range index.Sessions {
		if record.SessionID == 0 {
			continue
		}
		seen[session.ID(record.SessionID)] = struct{}{}
	}
	sessionsDir := filepath.Join(s.rootDir, "sessions")
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return sortedSessionIDs(seen), nil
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
		seen[session.ID(id)] = struct{}{}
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
