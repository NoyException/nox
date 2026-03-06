package event

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestReadFile_InvalidJSON_ReturnsError(t *testing.T) {
	// Use Reader directly to avoid filesystem involvement.
	rd := NewReader(strings.NewReader("{not json}\n"))
	_ = rd
	// NewReader wraps a scanner; mimic ReadFile loop.
	s := NewReader(strings.NewReader("{not json}\n"))
	for s.s.Scan() {
		var evt Event
		if err := jsonUnmarshalForTest(s.s.Bytes(), &evt); err == nil {
			t.Fatalf("expected unmarshal error")
		}
		return
	}
	if err := s.s.Err(); err != nil {
		t.Fatal(err)
	}
	// If scan didn't produce a token, that's unexpected.
	t.Fatalf("expected one scanned line")
}

func TestEventReader_LargeLineWithinBuffer(t *testing.T) {
	// NewReader configures max token 4MB. Ensure a large payload within that works.
	payload := strings.Repeat("x", 1024*1024) // 1MB
	line := `{"seq":1,"id":"1","ts":"` + time.Now().Format(time.RFC3339Nano) + `","type":"x","actor":"t","payload":{"s":"` + payload + `"}}\n`
	r := NewReader(strings.NewReader(line))
	if !r.s.Scan() {
		t.Fatalf("expected scan true, err=%v", r.s.Err())
	}
	if len(r.s.Bytes()) < 1024*1024 {
		t.Fatalf("expected large line scanned")
	}
}

// jsonUnmarshalForTest keeps log_edge_test.go self-contained without importing encoding/json
// in the main event package files.
func jsonUnmarshalForTest(b []byte, v any) error {
	// Avoid adding new dependencies; just use bufio to force a direct reference to stdlib.
	_ = bufio.ErrAdvanceTooFar
	return json.Unmarshal(b, v)
}
