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
	"github.com/nox/internal/nox/task"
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
		logPath     = flag.String("log", "events.jsonl", "path to events.jsonl")
		replayPath  = flag.String("replay", "", "replay from an events.jsonl")
		continueLog = flag.String("continue-log", "", "if set with -replay, continue running and append new events here")

		graphPath   = flag.String("graph", "", "path to a task graph file (.json array or .jsonl). If set, tasks are created from this file")
		rootSummary = flag.String("root-summary", "满足用户需求", "summary for the auto-created root task when starting with an empty graph")

		ticks     = flag.Int("ticks", 10, "number of ticks to run")
		tickSleep = flag.Duration("tick-sleep", 100*time.Millisecond, "sleep between ticks")
		dumpState = flag.Bool("dump", false, "dump state (tasks/agents) as json")
		timeout   = flag.Duration("timeout", 5*time.Second, "overall timeout")

		createDemoTask = flag.Bool("demo", false, "create demo tasks when not replaying (ignored when -graph is set)")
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
		defer func() { _ = rt.Close() }()

		s, err := rt.Replay(ctx, *replayPath)
		if err != nil {
			panic(err)
		}

		if *dumpState {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(struct {
				Tasks  map[task.TaskID]*task.Task `json:"tasks"`
				Agents map[uint64]uint64          `json:"agents"`
			}{Tasks: s.Graph.Tasks, Agents: func() map[uint64]uint64 {
				out := map[uint64]uint64{}
				for aid, tid := range s.Agents {
					out[uint64(aid)] = uint64(tid)
				}
				return out
			}()}); err != nil {
				panic(err)
			}
		} else {
			fmt.Println("replay done. tasks:")
			for id, t := range s.Graph.Tasks {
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
		defer func() { _ = rt2.Close() }()
		if _, err := rt2.Replay(ctx, *replayPath); err != nil {
			panic(err)
		}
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
	defer func() { _ = rt.Close() }()

	// Bootstrap runtime with either graph tasks (when -graph is set) or a default root task.
	if *graphPath != "" {
		tasks, err := loadTasks(*graphPath)
		if err != nil {
			panic(err)
		}
		specs := make([]bootstrap.GraphTaskSpec, 0, len(tasks))
		for _, t := range tasks {
			specs = append(specs, bootstrap.GraphTaskSpec{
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
		if err := bootstrap.BootstrapRuntime(ctx, rt, bootstrap.BootstrapSpec{GraphTasks: specs}); err != nil {
			panic(err)
		}
	} else {
		if err := bootstrap.BootstrapRuntime(ctx, rt, bootstrap.BootstrapSpec{RootSummary: *rootSummary}); err != nil {
			panic(err)
		}
	}

	// Demo tasks are additive (ignored when -graph is set).
	if *graphPath == "" && *createDemoTask {
		a, err := rt.CreateTask(ctx, "Task A", nil)
		if err != nil {
			panic(err)
		}
		_, err = rt.CreateTask(ctx, "Task B (depends on A)", []task.TaskID{a})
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
