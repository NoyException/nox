package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nox/internal/nox/bootstrap"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/session"
)

func main() {
	os.Exit(runMain(os.Args[1:]))
}

func runMain(args []string) int {
	if headlessArgs, ok := headlessRunArgs(args); ok {
		return runHeadless(headlessArgs)
	}
	return runTUI(tuiArgs(args))
}

func tuiArgs(args []string) []string {
	if len(args) > 0 && args[0] == "tui" {
		return args[1:]
	}
	return args
}

func headlessRunArgs(args []string) ([]string, bool) {
	if len(args) > 0 && args[0] == "run" {
		return args[1:], true
	}
	return nil, false
}

func runHeadless(args []string) int {
	fs := flag.NewFlagSet("run", flag.ExitOnError)

	var (
		logPath     = fs.String("log", defaultPersistentLogPath(), "path to events.jsonl")
		replayPath  = fs.String("replay", "", "replay from an events.jsonl")
		continueLog = fs.String("continue-log", "", "if set with -replay, continue running and append new events here")

		graphPath   = fs.String("graph", "", "path to a session graph file (.json array or .jsonl). If set, sessions are created from this file")
		rootSummary = fs.String("root-summary", "satisfy user request", "summary for the auto-created root session when starting with an empty graph")

		ticks     = fs.Int("ticks", 10, "number of ticks to run")
		tickSleep = fs.Duration("tick-sleep", 100*time.Millisecond, "sleep between ticks")
		dumpState = fs.Bool("dump", false, "dump state (sessions/agents) as json")
		timeout   = fs.Duration("timeout", 5*time.Second, "overall timeout")

		createDemoSession = fs.Bool("demo", false, "create demo sessions when not replaying (ignored when -graph is set)")
	)
	runtimeFlags := bindRuntimeConfigFlags(fs)
	fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	agentCfg, err := runtimeAgentConfigFromWorkingDir()
	if err != nil {
		panic(err)
	}

	if *replayPath != "" {
		globalCfg, err := runtimeFlags.Global(os.DevNull)
		if err != nil {
			panic(err)
		}
		rtCfg := noxconfig.Runtime{Global: globalCfg, Agent: agentCfg}
		// Replay phase: write to DevNull.
		rt, err := bootstrap.NewRuntime(rtCfg)
		if err != nil {
			panic(err)
		}
		defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

		s, err := rt.Replay(ctx, *replayPath)
		if err != nil {
			panic(err)
		}

		if *dumpState {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(struct {
				Sessions map[session.ID]*session.Session `json:"sessions"`
				Agents   map[uint64]uint64               `json:"agents"`
			}{Sessions: s.Graph.Sessions, Agents: func() map[uint64]uint64 {
				out := map[uint64]uint64{}
				for aid, sid := range s.Agents {
					out[uint64(aid)] = uint64(sid)
				}
				return out
			}()}); err != nil {
				panic(err)
			}
		} else {
			fmt.Println("replay done. sessions:")
			for id, t := range s.Graph.Sessions {
				fmt.Printf("- %d: %s (%s)\n", id, t.Summary, t.Status)
			}
		}

		if *continueLog == "" {
			return 0
		}

		globalCfg, err = runtimeFlags.Global(*continueLog)
		if err != nil {
			panic(err)
		}
		rtCfg = noxconfig.Runtime{Global: globalCfg, Agent: agentCfg}
		// Continue phase: new runtime writes to continue-log, then rehydrate state by replaying the same events.
		rt2, err := bootstrap.NewRuntime(rtCfg)
		if err != nil {
			panic(err)
		}
		defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
		if _, err := rt2.Replay(ctx, *replayPath); err != nil {
			panic(err)
		}
		rt2.ResumeLiveLLM()
		for i := 0; i < *ticks; i++ {
			if err := rt2.Tick(ctx); err != nil {
				panic(err)
			}
			time.Sleep(*tickSleep)
		}
		fmt.Printf("continued. wrote %s\n", *continueLog)
		return 0
	}

	globalCfg, err := runtimeFlags.Global(*logPath)
	if err != nil {
		panic(err)
	}
	rt, err := bootstrap.NewRuntime(noxconfig.Runtime{
		Global: globalCfg,
		Agent:  agentCfg,
	})
	if err != nil {
		panic(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	restored, err := restoreRuntimeFromPersistence(ctx, rt, *logPath)
	if err != nil {
		panic(err)
	}

	// Bootstrap runtime with either graph sessions (when -graph is set) or a default root session.
	if !restored && *graphPath != "" {
		sessions, err := loadSessions(*graphPath)
		if err != nil {
			panic(err)
		}
		specs := make([]bootstrap.GraphSessionSpec, 0, len(sessions))
		for _, t := range sessions {
			specs = append(specs, bootstrap.GraphSessionSpec{
				ID:         t.ID,
				Role:       t.Role,
				Summary:    t.Summary,
				Deps:       t.Deps,
				Priority:   t.Priority,
				Acceptance: t.Acceptance,
				Notes:      append([]string(nil), t.Notes...),
				Scope:      t.Scope,
			})
		}
		if err := bootstrap.BootstrapRuntime(ctx, rt, bootstrap.BootstrapSpec{GraphSessions: specs}); err != nil {
			panic(err)
		}
	} else if !restored {
		if err := bootstrap.BootstrapRuntime(ctx, rt, bootstrap.BootstrapSpec{RootSummary: *rootSummary}); err != nil {
			panic(err)
		}
	}

	// Demo sessions are additive (ignored when -graph is set).
	if !restored && *graphPath == "" && *createDemoSession {
		a, err := rt.CreateWorkerSession(ctx, "Session A", nil)
		if err != nil {
			panic(err)
		}
		_, err = rt.CreateWorkerSession(ctx, "Session B (depends on A)", []session.ID{a})
		if err != nil {
			panic(err)
		}
	}

	for i := 0; i < *ticks; i++ {
		if err := rt.Tick(ctx); err != nil {
			panic(err)
		}
		time.Sleep(*tickSleep)
	}

	fmt.Printf("done. wrote %s\n", *logPath)
	return 0
}

func getenvDefault(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func getenvDefaultInt(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		var parsed int
		if _, err := fmt.Sscanf(v, "%d", &parsed); err == nil && parsed > 0 {
			return parsed
		}
	}
	return def
}
