package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/nox/internal/nox/bootstrap"
	"github.com/nox/internal/nox/logging"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/task"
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

	logPath := fs.String("log", "", "path to events.jsonl (optional). If omitted, a new run dir is created")
	connect := fs.Bool("connect", true, "start a runtime in-process and allow HACP commands")
	createDemo := fs.Bool("demo", false, "create demo tasks on start (when -connect)")
	rootSummary := fs.String("root-summary", "满足用户需求", "summary for the auto-created root task when starting with an empty graph (when -connect)")
	logLevelStr := fs.String("log-level", "info", "minimum log level shown in the TUI Log panel: debug|info|warn|error")
	logStderr := fs.Bool("log-stderr", false, "also write zap logs to stderr (may interfere with TUI rendering)")
	llmProvider := fs.String("llm-provider", getenvDefault("NOX_LLM_PROVIDER", "mock"), "llm provider: mock|human|openai|deepseek")
	llmModel := fs.String("llm-model", getenvDefault("NOX_LLM_MODEL", "gpt-4o-mini"), "llm model")
	historyCompressionTriggerTokens := fs.Int("history-compression-trigger-tokens", getenvDefaultInt("NOX_HISTORY_COMPRESSION_TRIGGER_TOKENS", 100000), "estimated prompt token threshold that triggers old-history compression")
	historyCompressionTargetTokens := fs.Int("history-compression-target-tokens", getenvDefaultInt("NOX_HISTORY_COMPRESSION_TARGET_TOKENS", 20000), "estimated prompt token target after old-history compression runs")
	openaiKey := fs.String("openai-key", os.Getenv("NOX_OPENAI_API_KEY"), "openai api key (or env NOX_OPENAI_API_KEY)")
	openaiBase := fs.String("openai-base", getenvDefault("NOX_OPENAI_BASE_URL", ""), "openai base url (optional; expected to include any required version prefix)")
	deepseekKey := fs.String("deepseek-key", os.Getenv("NOX_DEEPSEEK_API_KEY"), "deepseek api key (or env NOX_DEEPSEEK_API_KEY)")
	deepseekBase := fs.String("deepseek-base", getenvDefault("NOX_DEEPSEEK_BASE_URL", ""), "deepseek base url (optional)")

	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 2
	}

	// If -log wasn't specified, create a unique run directory under the project and use its events.jsonl.
	if !logExplicit || *logPath == "" {
		cwd, err := os.Getwd()
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}

		baseDir := filepath.Join(cwd, "runs")
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}

		// Timestamp directory name, to seconds.
		ts := time.Now().Format("20060102-150405")
		runDir := filepath.Join(baseDir, ts)
		if err := os.Mkdir(runDir, 0o755); err != nil {
			// Collision-safe suffix (.1, .2, ...). This also handles two runs in the same second.
			created := false
			for i := 1; i <= 9999; i++ {
				candidate := fmt.Sprintf("%s.%d", runDir, i)
				if e := os.Mkdir(candidate, 0o755); e == nil {
					runDir = candidate
					created = true
					break
				}
			}
			if !created {
				_, _ = fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}

		runDirAbs := runDir
		if a, err := filepath.Abs(runDir); err == nil {
			runDirAbs = a
		}

		*logPath = filepath.Join(runDirAbs, "events.jsonl")
		_, _ = fmt.Fprintf(os.Stderr, "nox tui: created new run dir: %s\n", runDirAbs)
		_, _ = fmt.Fprintf(os.Stderr, "nox tui: events log: %s\n", *logPath)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cwd, err := os.Getwd()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	projectRoot, err := filepath.Abs(cwd)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}

	var ctrl tui.Controller
	var rt *runtime.Runtime
	if *connect {
		var err error
		rt, err = bootstrap.NewRuntime(bootstrap.RuntimeConfig{
			LogPath:                              *logPath,
			ProjectRoot:                          projectRoot,
			LLMProvider:                          strings.TrimSpace(*llmProvider),
			LLMModel:                             strings.TrimSpace(*llmModel),
			HistoryCompressionTriggerTokenBudget: *historyCompressionTriggerTokens,
			HistoryCompressionTargetTokenBudget:  *historyCompressionTargetTokens,
			OpenAIAPIKey:                         *openaiKey,
			OpenAIBaseURL:                        strings.TrimSpace(*openaiBase),
			DeepSeekAPIKey:                       *deepseekKey,
			DeepSeekBaseURL:                      strings.TrimSpace(*deepseekBase),
		})
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { _ = rt.Close() }()
		ctrl = rt

		if *createDemo {
			// Best-effort demo tasks.
			a, _ := rt.CreateTask(ctx, "Task A", nil)
			_, _ = rt.CreateTask(ctx, "Task B (depends on A)", []task.TaskID{a})
			go func() {
				for {
					_ = rt.Tick(ctx)
					time.Sleep(200 * time.Millisecond)
				}
			}()
		}

		// Bootstrap: if still no tasks, create a root task so the UI isn't empty.
		if err := bootstrap.BootstrapRuntime(ctx, rt, bootstrap.BootstrapSpec{RootSummary: *rootSummary}); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_ = bootstrap.StartTickLoop(ctx, rt, 200*time.Millisecond)
	}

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
