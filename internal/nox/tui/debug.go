package tui

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"sync"
	"time"
)

var (
	debugMu   sync.Mutex
	debugFile *os.File
	debugBuf  *bufio.Writer
)

func debugEnabled() bool {
	v := strings.TrimSpace(os.Getenv("NOX_TUI_DEBUG"))
	if v == "" || v == "0" || strings.EqualFold(v, "false") {
		return false
	}
	return true
}

func debugInit() {
	if !debugEnabled() {
		return
	}

	// Do the slow I/O setup outside the lock when possible.
	path := strings.TrimSpace(os.Getenv("NOX_TUI_DEBUG_FILE"))
	if path == "" {
		path = filepath.Join(os.TempDir(), "nox-tui-debug.log")
	}

	debugMu.Lock()
	if debugFile != nil {
		debugMu.Unlock()
		return
	}
	debugMu.Unlock()

	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}

	debugMu.Lock()
	// Double-check in case another goroutine won the race.
	if debugFile != nil {
		debugMu.Unlock()
		_ = f.Close()
		return
	}
	debugFile = f
	debugBuf = bufio.NewWriterSize(f, 256*1024)
	debugMu.Unlock()

	// Log a single line without calling debugPrintf (avoid recursion/lock inversion).
	debugMu.Lock()
	if debugBuf != nil {
		_, _ = fmt.Fprintf(debugBuf, "%s debug enabled, log=%s\n", time.Now().Format(time.RFC3339Nano), path)
		_ = debugBuf.Flush()
	}
	debugMu.Unlock()
}

func debugPrintf(format string, args ...any) {
	if !debugEnabled() {
		return
	}
	debugInit()

	debugMu.Lock()
	defer debugMu.Unlock()
	if debugBuf == nil {
		return
	}
	_, _ = fmt.Fprintf(debugBuf, "%s "+format+"\n", append([]any{time.Now().Format(time.RFC3339Nano)}, args...)...)
	// Flush so logs show up quickly, but avoid Sync() which is much more expensive and can block the UI.
	_ = debugBuf.Flush()
}

func debugDumpGoroutines(reason string) {
	if !debugEnabled() {
		return
	}
	debugInit()

	debugMu.Lock()
	f := debugFile
	buf := debugBuf
	debugMu.Unlock()
	if f == nil {
		return
	}

	debugMu.Lock()
	if buf != nil {
		_, _ = fmt.Fprintf(buf, "%s === goroutine dump (%s) ===\n", time.Now().Format(time.RFC3339Nano), reason)
		_ = buf.Flush()
	}
	debugMu.Unlock()

	_ = pprof.Lookup("goroutine").WriteTo(f, 2)

	debugMu.Lock()
	if buf != nil {
		_, _ = fmt.Fprintf(buf, "%s === end goroutine dump ===\n", time.Now().Format(time.RFC3339Nano))
		_ = buf.Flush()
	}
	// Sync only for dumps so the stack trace is definitely on disk.
	_ = f.Sync()
	debugMu.Unlock()
}
