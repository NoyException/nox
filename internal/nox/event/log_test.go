package event

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEventLog_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "events.jsonl")
	w, err := NewWriter(p)
	if err != nil {
		t.Fatal(err)
	}
	e1 := Event{Seq: 1, ID: "1", TS: time.Now(), Type: "x", Actor: "t"}
	e2 := Event{Seq: 2, ID: "2", TS: time.Now(), Type: "y", Actor: "t"}
	if err := w.Append(e1); err != nil {
		t.Fatal(err)
	}
	if err := w.Append(e2); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	evts, err := ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(evts) != 2 {
		t.Fatalf("expected 2, got %d", len(evts))
	}
	if evts[0].Seq != 1 || evts[1].Seq != 2 {
		t.Fatalf("seq mismatch")
	}
	_ = os.Remove(p)
}
