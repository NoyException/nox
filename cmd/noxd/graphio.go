package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"

	"github.com/nox/internal/nox/session"
)

// loadSessions loads sessions from either:
// - .json  : an array of session.Session
// - .jsonl : one session.Session per line
//
// Early skeleton rule: missing fields keep Go zero values.
func loadSessions(path string) ([]session.Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	// Try full JSON array first.
	var arr []session.Session
	dec := json.NewDecoder(f)
	if err := dec.Decode(&arr); err == nil {
		return arr, nil
	}

	// Fallback to JSONL: reopen and scan line by line.
	if _, err := f.Seek(0, 0); err != nil {
		return nil, fmt.Errorf("reset file for jsonl: %w", err)
	}

	s := bufio.NewScanner(f)
	buf := make([]byte, 0, 256*1024)
	s.Buffer(buf, 4*1024*1024)

	var out []session.Session
	lineNo := 0
	for s.Scan() {
		lineNo++
		b := s.Bytes()
		if len(b) == 0 {
			continue
		}
		var t session.Session
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("invalid jsonl at line %d: %w", lineNo, err)
		}
		out = append(out, t)
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
