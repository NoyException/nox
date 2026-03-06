package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nox/internal/nox/event"
)

// TailEvents follows a jsonl event log file and emits events in order.
//
// Contract:
// - Reads from the beginning of the file, then tails for new lines.
// - Sends decoded events to out.
// - Returns on ctx cancellation or fatal I/O/JSON errors.
//
// This is intentionally UI-agnostic, so it can be reused by non-TUI tooling.
func TailEvents(ctx context.Context, path string, pollInterval time.Duration, out chan<- event.Event) error {
	if pollInterval <= 0 {
		pollInterval = 200 * time.Millisecond
	}

	abs := path
	if a, err := filepath.Abs(path); err == nil {
		abs = a
	}

	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open events log failed: %w (path=%s)", err, abs)
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReaderSize(f, 256*1024)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line, err := br.ReadBytes('\n')
		if err == nil {
			var evt event.Event
			if uerr := json.Unmarshal(bytesTrimSpace(line), &evt); uerr != nil {
				return fmt.Errorf("invalid event json: %w", uerr)
			}
			select {
			case out <- evt:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}

		if err == io.EOF {
			t := time.NewTimer(pollInterval)
			select {
			case <-ctx.Done():
				if !t.Stop() {
					<-t.C
				}
				return ctx.Err()
			case <-t.C:
			}
			continue
		}

		return err
	}
}

func bytesTrimSpace(b []byte) []byte {
	// Avoid importing bytes for a single TrimSpace call.
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\n' || b[i] == '\r' || b[i] == '\t') {
		i++
	}
	j := len(b)
	for j > i && (b[j-1] == ' ' || b[j-1] == '\n' || b[j-1] == '\r' || b[j-1] == '\t') {
		j--
	}
	return b[i:j]
}
