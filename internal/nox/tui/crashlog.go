package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/persist"
)

type crashLogger struct {
	mu          sync.Mutex
	dir         string
	anomalySeen map[string]struct{}
	anomalies   []crashRecord
}

type crashRecord struct {
	Timestamp  string         `json:"timestamp"`
	Kind       string         `json:"kind"`
	Area       string         `json:"area"`
	Message    string         `json:"message"`
	CWD        string         `json:"cwd,omitempty"`
	PID        int            `json:"pid"`
	Details    map[string]any `json:"details,omitempty"`
	Stack      string         `json:"stack,omitempty"`
	Goroutines string         `json:"goroutines,omitempty"`
}

func newCrashLogger(eventLogPath string) *crashLogger {
	root := persist.SessionStateRoot(strings.TrimSpace(eventLogPath))
	if root == "" {
		if wd, err := os.Getwd(); err == nil {
			root = persist.MetadataRoot(wd)
		}
	}
	if strings.TrimSpace(root) == "" {
		return nil
	}
	return &crashLogger{
		dir:         filepath.Join(root, "diagnostics", "tui"),
		anomalySeen: map[string]struct{}{},
	}
}

func (l *crashLogger) RecordPanic(area string, recovered any, details map[string]any) {
	if l == nil {
		return
	}
	message := fmt.Sprint(recovered)
	l.flushAndWrite(crashRecord{
		Timestamp:  time.Now().Format(time.RFC3339Nano),
		Kind:       "panic",
		Area:       strings.TrimSpace(area),
		Message:    strings.TrimSpace(message),
		CWD:        mustGetwd(),
		PID:        os.Getpid(),
		Details:    cloneDetails(details),
		Stack:      string(debug.Stack()),
		Goroutines: dumpGoroutines(),
	})
}

func (l *crashLogger) RecordError(area string, err error, details map[string]any, includeGoroutines bool) {
	if l == nil || err == nil {
		return
	}
	record := crashRecord{
		Timestamp: time.Now().Format(time.RFC3339Nano),
		Kind:      "error",
		Area:      strings.TrimSpace(area),
		Message:   strings.TrimSpace(err.Error()),
		CWD:       mustGetwd(),
		PID:       os.Getpid(),
		Details:   cloneDetails(details),
		Stack:     string(debug.Stack()),
	}
	if includeGoroutines {
		record.Goroutines = dumpGoroutines()
	}
	l.flushAndWrite(record)
}

func (l *crashLogger) RecordWatchdog(area string, details map[string]any) {
	if l == nil {
		return
	}
	l.flushAndWrite(crashRecord{
		Timestamp:  time.Now().Format(time.RFC3339Nano),
		Kind:       "watchdog",
		Area:       strings.TrimSpace(area),
		Message:    "tui watchdog triggered",
		CWD:        mustGetwd(),
		PID:        os.Getpid(),
		Details:    cloneDetails(details),
		Stack:      string(debug.Stack()),
		Goroutines: dumpGoroutines(),
	})
}

func (l *crashLogger) RecordAnomaly(area, message string, details map[string]any) {
	if l == nil {
		return
	}
	key := strings.TrimSpace(area) + "\n" + strings.TrimSpace(message) + "\n" + anomalyDetailsKey(details)
	l.mu.Lock()
	if _, ok := l.anomalySeen[key]; ok {
		l.mu.Unlock()
		return
	}
	l.anomalySeen[key] = struct{}{}
	l.anomalies = append(l.anomalies, crashRecord{
		Timestamp: time.Now().Format(time.RFC3339Nano),
		Kind:      "anomaly",
		Area:      strings.TrimSpace(area),
		Message:   strings.TrimSpace(message),
		CWD:       mustGetwd(),
		PID:       os.Getpid(),
		Details:   cloneDetails(details),
	})
	l.mu.Unlock()
}

func (l *crashLogger) flushAndWrite(record crashRecord) {
	if l == nil {
		return
	}
	l.mu.Lock()
	pending := append([]crashRecord(nil), l.anomalies...)
	l.anomalies = nil
	l.mu.Unlock()
	for _, item := range pending {
		l.write(item)
	}
	l.write(record)
}

func (l *crashLogger) write(record crashRecord) {
	if l == nil || strings.TrimSpace(l.dir) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return
	}
	name := fmt.Sprintf("%s-%s.json", sanitizeRecordPart(record.Kind), time.Now().Format("20060102T150405.000000000"))
	path := filepath.Join(l.dir, name)
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

func dumpGoroutines() string {
	var buf bytes.Buffer
	if profile := pprof.Lookup("goroutine"); profile != nil {
		_ = profile.WriteTo(&buf, 2)
	}
	return buf.String()
}

func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

func cloneDetails(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sanitizeRecordPart(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "record"
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "record"
	}
	return out
}

func anomalyDetailsKey(details map[string]any) string {
	if len(details) == 0 {
		return ""
	}
	data, err := json.Marshal(details)
	if err != nil {
		return fmt.Sprintf("%v", details)
	}
	return string(data)
}
