package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/nox/internal/nox/bootstrap"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/logging"
	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/tui"
)

// runTUI is a subcommand-style entrypoint:
//
//	noxd tui -log events.jsonl
func runTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)

	// Detect whether -log was explicitly set.
	logExplicit := false
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		if a == "-log" || a == "--log" || strings.HasPrefix(a, "-log=") || strings.HasPrefix(a, "--log=") {
			logExplicit = true
			break
		}
	}

	logPath := fs.String("log", "", "path to events.jsonl (optional). If omitted, use .nox/events.jsonl in the working directory")
	connect := fs.Bool("connect", true, "start a runtime in-process and allow HACP commands")
	rootSummary := fs.String("root-summary", "满足用户需求", "summary for the auto-created root session when starting with an empty graph (when -connect)")
	logLevelStr := fs.String("log-level", "info", "minimum log level shown in the TUI Log panel: debug|info|warn|error")
	logStderr := fs.Bool("log-stderr", false, "also write zap logs to stderr (may interfere with TUI rendering)")
	runtimeFlags := bindRuntimeConfigFlags(fs)

	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 2
	}

	// If -log wasn't specified, use the working-directory .nox/events.jsonl and recover from it on startup.
	if !logExplicit || *logPath == "" {
		*logPath = defaultPersistentLogPath()
		_, _ = fmt.Fprintf(os.Stderr, "nox tui: metadata dir: %s\n", filepath.Dir(*logPath))
		_, _ = fmt.Fprintf(os.Stderr, "nox tui: events log: %s\n", *logPath)
	}
	if crashPath, err := configureCrashOutput(*logPath); err == nil && crashPath != "" {
		defer func(path string) {
			_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
			cleanupEmptyCrashOutput(path)
		}(crashPath)
		_, _ = fmt.Fprintf(os.Stderr, "nox tui: crash log: %s\n", crashPath)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agentCfg, err := runtimeAgentConfigFromWorkingDir()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}

	var ctrl tui.Controller
	var rt *runtime.Runtime
	var prepareExitOnce sync.Once
	prepareExit := func(reason string) {
		if rt == nil {
			return
		}
		prepareExitOnce.Do(func() {
			ctxShutdown, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancelShutdown()
			lines, err := rt.InterruptUnsafeAndPrepareForExit(ctxShutdown, reason)
			if err != nil {
				for _, line := range lines {
					_, _ = fmt.Fprintln(os.Stderr, line)
				}
				_, _ = fmt.Fprintln(os.Stderr, err)
			}
		})
	}
	if *connect {
		var err error
		globalCfg, err := runtimeFlags.Global(*logPath)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}
		rt, err = bootstrap.NewRuntime(noxconfig.Runtime{
			Global: globalCfg,
			Agent:  agentCfg,
		})
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { _ = rt.Close() }()
		ctrl = rt
		if _, err := restoreRuntimeFromPersistence(ctx, rt, *logPath); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}

		// Bootstrap: if still no sessions, create a root session so the UI isn't empty.
		if err := bootstrap.BootstrapRuntime(ctx, rt, bootstrap.BootstrapSpec{RootSummary: *rootSummary}); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_ = bootstrap.StartTickLoop(ctx, rt, 200*time.Millisecond)
	}

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)
	go func() {
		<-signalCh
		prepareExit("process interrupted")
		cancel()
	}()

	app := tui.NewApp(ctrl, tui.NewProjection(400, 400))
	minLvl, err := tui.ParseLogLevel(*logLevelStr)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 2
	}
	app.SetRuntimeLogLevel(minLvl)

	// Zap logger: TUI log panel + optional stderr.
	zapLevel := zapcore.InfoLevel
	switch minLvl {
	case tui.LogDebug:
		zapLevel = zapcore.DebugLevel
	case tui.LogInfo:
		zapLevel = zapcore.InfoLevel
	case tui.LogWarn:
		zapLevel = zapcore.WarnLevel
	case tui.LogError:
		zapLevel = zapcore.ErrorLevel
	}
	zl, zerr := logging.New(zapLevel, *logStderr, app.RuntimeLogWriter(minLvl))
	if zerr != nil {
		_, _ = fmt.Fprintln(os.Stderr, zerr)
		return 1
	}
	defer func() { _ = zl.Sync() }()
	zap.ReplaceGlobals(zl)

	// Bridge stdlib log to the TUI runtime log channel for any legacy log.Printf.
	log.SetFlags(0)
	log.SetOutput(app.RuntimeLogWriter(tui.LogInfo))

	if err := app.Run(ctx, *logPath); err != nil && err != context.Canceled {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func configureCrashOutput(logPath string) (string, error) {
	root := persist.SessionStateRoot(strings.TrimSpace(logPath))
	if root == "" {
		return "", nil
	}
	dir := filepath.Join(root, "diagnostics", "process")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("crash-%s.log", time.Now().Format("20060102T150405.000000000")))
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		return "", err
	}
	return path, nil
}

func cleanupEmptyCrashOutput(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() != 0 {
		return
	}
	_ = os.Remove(path)
}
