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
	// Subcommand dispatch (keep existing flags for default run mode).
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "tui":
			os.Exit(runTUI(os.Args[2:]))
		}
	}

	var (
		logPath     = flag.String("log", defaultPersistentLogPath(), "path to events.jsonl")
		replayPath  = flag.String("replay", "", "replay from an events.jsonl")
		continueLog = flag.String("continue-log", "", "if set with -replay, continue running and append new events here")

		graphPath   = flag.String("graph", "", "path to a session graph file (.json array or .jsonl). If set, sessions are created from this file")
		rootSummary = flag.String("root-summary", "satisfy user request", "summary for the auto-created root session when starting with an empty graph")

		ticks     = flag.Int("ticks", 10, "number of ticks to run")
		tickSleep = flag.Duration("tick-sleep", 100*time.Millisecond, "sleep between ticks")
		dumpState = flag.Bool("dump", false, "dump state (sessions/agents) as json")
		timeout   = flag.Duration("timeout", 5*time.Second, "overall timeout")

		createDemoSession = flag.Bool("demo", false, "create demo sessions when not replaying (ignored when -graph is set)")
	)
	runtimeFlags := bindRuntimeConfigFlags(flag.CommandLine)
	flag.Parse()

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
			return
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
		return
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
