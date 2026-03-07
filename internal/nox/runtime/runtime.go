package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nox/internal/nox/actionlog"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llm/chatgpt"
	"github.com/nox/internal/nox/llm/deepseek"
	llmmock "github.com/nox/internal/nox/llm/mock"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/store"
	"github.com/nox/internal/nox/task"
	"github.com/nox/internal/nox/tool"
)

type Runtime struct {
	mu sync.Mutex

	store       *store.MemStore
	bus         *EventBus
	scheduler   *Scheduler
	log         *event.Writer
	tools       *tool.Registry
	terminals   *toolTerminalBundle
	projectRoot string

	seq     event.Seq
	nextTID task.TaskID
	nextAID agent.AgentID

	agents        map[agent.AgentID]context.CancelFunc
	agentObjs     map[agent.AgentID]agent.MicroAgent
	runningAgents int

	llms            *llm.Registry
	llmDefaultProv  llm.Provider
	llmDefaultModel string

	replayNoLLM bool
	llmReplay   map[string]event.LLMRespondedPayload

	// permission queue (serial arbitration). Minimal MVP: FIFO.
	permMu    sync.Mutex
	permQueue []permissionRequest

	actionSubs []chan actionlog.Entry
}

type permissionTarget string

const (
	permissionTargetSupervisor permissionTarget = "supervisor"
	permissionTargetUser       permissionTarget = "user"
)

type permissionRequest struct {
	TaskID  task.TaskID
	AgentID agent.AgentID
	Reason  string
	Scope   task.Scope
	Target  permissionTarget

	// Optional: a pending tool invocation to resume once permission is granted.
	ToolRequest *toolRequest
}

type toolRequest struct {
	RequestID string
	Name      string
	Input     map[string]any
	Timeout   time.Duration
}

// Config controls runtime wiring.
//
// This keeps construction side-effect free (no implicit env reads).
// cmd/noxd is responsible for reading flags/env and passing them in.
type Config struct {
	LogPath string

	ProjectRoot string

	LLMProvider string
	LLMModel    string
	LLMStream   bool

	ChatGPTAPIKey  string
	ChatGPTBaseURL string

	DeepSeekAPIKey  string
	DeepSeekBaseURL string
}

func New(logPath string) (*Runtime, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return NewWithConfig(Config{LogPath: logPath, ProjectRoot: cwd})
}

func NewWithConfig(cfg Config) (*Runtime, error) {
	logPath := cfg.LogPath
	if logPath == "" {
		logPath = os.DevNull
	}

	w, err := event.NewWriter(logPath)
	if err != nil {
		return nil, err
	}

	reg := tool.NewRegistry()
	terminalManager := toolTerminalManagerNew()
	_ = reg.Register(tool.Echo{})
	_ = reg.Register(tool.Sleep{})
	_ = reg.Register(tool.Filesystem{})
	_ = reg.Register(toolTerminalNew(terminalManager))
	_ = reg.Register(toolTerminalInputNew(terminalManager))

	llmReg := llm.NewRegistry()
	_ = llmReg.Register(llmmock.New([]string{
		"<status>\nstate: request_decision\nsummary: mock response waiting for supervisor guidance\nreasoning: mock provider needs supervisor guidance before choosing the next branch, so it requests a parent decision first\n</status>\n" +
			"<next_wake>0</next_wake>\n" +
			"<log_cleanup>none</log_cleanup>\n" +
			"```patch\n" +
			"{\"task_id\": 2, \"patch\": {\"summary\": \"生成1.md文件，随机写入石头剪刀布选项\", \"acceptance\": \"文件1.md存在且包含石头、剪刀或布之一\", \"priority\": \"normal\", \"deps\": []}}\n" +
			"```\n" +
			"```tool\n" +
			"{\"name\":\"filesystem\",\"input\":{\"method\":\"list\",\"path\":\"!@#$\"}}\n" +
			"```",
		"<status>\nstate: working\nsummary: mock response 2\nreasoning: mock provider completed the previous turn and is immediately starting the next actionable tool step\n</status>\n" +
			"<next_wake>1s</next_wake>\n" +
			"<log_cleanup>none</log_cleanup>\n" +
			"```tool\n" +
			"{\"input\":{\"shell\":\"powershell.exe\"},\"name\":\"terminal\"}\n" +
			"```",
		"<status>\nstate: working\nsummary: mock response 2\nreasoning: mock provider keeps progressing with the terminal session and schedules a quick follow-up wake\n</status>\n" +
			"<next_wake>50ms</next_wake>\n" +
			"<log_cleanup>none</log_cleanup>\n" +
			"```tool\n" +
			"{\"input\":{\"append_newline\":true,\"pid\":1234,\"text\":\"dir\"},\"name\":\"terminal_input\"}\n" +
			"```",
	}))

	cg := chatgpt.New(cfg.ChatGPTAPIKey)
	if cfg.ChatGPTBaseURL != "" {
		cg.BaseURL = cfg.ChatGPTBaseURL
	}
	_ = llmReg.Register(cg)

	ds := deepseek.New(cfg.DeepSeekAPIKey)
	if cfg.DeepSeekBaseURL != "" {
		ds.SetBaseURL(cfg.DeepSeekBaseURL)
	}
	_ = llmReg.Register(ds)

	defProv := llm.ProviderMock
	if strings.TrimSpace(cfg.LLMProvider) != "" {
		defProv = llm.Provider(strings.TrimSpace(cfg.LLMProvider))
	}
	defModel := "gpt-4o-mini"
	if strings.TrimSpace(cfg.LLMModel) != "" {
		defModel = strings.TrimSpace(cfg.LLMModel)
	}

	projectRoot := strings.TrimSpace(cfg.ProjectRoot)
	if projectRoot == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		projectRoot = wd
	}
	projectRoot, err = filepath.Abs(projectRoot)
	if err != nil {
		return nil, err
	}
	projectRoot = filepath.Clean(projectRoot)

	return &Runtime{
		store:       store.NewMemStore(),
		bus:         NewEventBus(),
		scheduler:   NewScheduler(8),
		log:         w,
		tools:       reg,
		terminals:   &toolTerminalBundle{manager: terminalManager},
		projectRoot: projectRoot,
		// actions:      nil,
		agents:          map[agent.AgentID]context.CancelFunc{},
		agentObjs:       map[agent.AgentID]agent.MicroAgent{},
		nextTID:         1,
		nextAID:         1,
		llms:            llmReg,
		llmDefaultProv:  defProv,
		llmDefaultModel: defModel,
		replayNoLLM:     false,
		llmReplay:       map[string]event.LLMRespondedPayload{},
	}, nil
}

func (r *Runtime) Close() error {
	if r != nil && r.terminals != nil {
		toolTerminalCloseAll(r.terminals.manager)
	}
	return r.log.Close()
}

func (r *Runtime) ProjectRoot() string {
	if r == nil {
		return ""
	}
	return r.projectRoot
}

func (r *Runtime) nextSeq() event.Seq {
	r.seq++
	return r.seq
}

func (r *Runtime) emit(_ context.Context, typ, actor string, taskID *task.TaskID, agentID *agent.AgentID, payload any) (event.Event, error) {
	r.mu.Lock()
	seq := r.nextSeq()
	r.mu.Unlock()

	var tid *uint64
	if taskID != nil {
		v := uint64(*taskID)
		tid = &v
	}
	var aid *uint64
	if agentID != nil {
		v := uint64(*agentID)
		aid = &v
	}

	evt := event.Event{
		Seq:     seq,
		ID:      fmt.Sprintf("%d", seq),
		TS:      time.Now(),
		Type:    typ,
		Actor:   actor,
		TaskID:  tid,
		AgentID: aid,
		Payload: event.MustMarshalPayload(payload),
	}
	if err := r.log.Append(evt); err != nil {
		return event.Event{}, err
	}
	// For skeleton: flush eagerly so file I/O errors surface at the call site.
	if err := r.log.Flush(); err != nil {
		return event.Event{}, err
	}
	if err := r.store.Apply(evt); err != nil {
		return event.Event{}, err
	}
	return evt, nil
}

func (r *Runtime) CreateTask(ctx context.Context, summary string, deps []task.TaskID) (task.TaskID, error) {
	r.mu.Lock()
	id := r.nextTID
	r.nextTID++
	r.mu.Unlock()

	defaultScope := task.Scope{Paths: []string{"."}, Perms: task.ScopeRO, Network: task.NetworkDeny}
	if r.projectRoot != "" {
		defaultScope.Paths = []string{r.projectRoot}
	}
	t := task.Task{
		ID:       id,
		Priority: task.P2,
		Status:   task.StatusPending,
		Summary:  summary,
		Deps:     deps,
		Scope:    defaultScope,
	}
	if len(deps) == 0 {
		t.Status = task.StatusReady
	}
	_, err := r.emit(ctx, event.TypeTaskCreated, "runtime", &id, nil, struct {
		Task task.Task `json:"task"`
	}{Task: t})
	return id, err
}

// CreateTaskWithID creates a task using a caller-supplied ID.
//
// Early-skeleton affordance: used for graph imports to keep stable IDs.
// It updates nextTID to avoid future collisions.
func (r *Runtime) CreateTaskWithID(ctx context.Context, id task.TaskID, summary string, deps []task.TaskID) (task.TaskID, error) {
	if id == 0 {
		return 0, fmt.Errorf("task id is 0")
	}

	r.mu.Lock()
	if id >= r.nextTID {
		r.nextTID = id + 1
	}
	r.mu.Unlock()

	defaultScope := task.Scope{Paths: []string{"."}, Perms: task.ScopeRO, Network: task.NetworkDeny}
	if r.projectRoot != "" {
		defaultScope.Paths = []string{r.projectRoot}
	}
	t := task.Task{
		ID:       id,
		Priority: task.P2,
		Status:   task.StatusPending,
		Summary:  summary,
		Deps:     deps,
		Scope:    defaultScope,
	}
	if len(deps) == 0 {
		t.Status = task.StatusReady
	}
	_, err := r.emit(ctx, event.TypeTaskCreated, "runtime", &id, nil, struct {
		Task task.Task `json:"task"`
	}{Task: t})
	return id, err
}

func (r *Runtime) PatchTask(ctx context.Context, tid task.TaskID, patch task.Patch) error {
	// Emit requested for audit/replay friendliness.
	_, _ = r.emit(ctx, event.TypePatchRequested, "runtime", &tid, nil, event.PatchRequestedPayload{Patch: patch})

	// Validate by applying to the current graph (will enforce acyclic).
	if err := r.store.Graph.PatchTask(tid, patch); err != nil {
		_, _ = r.emit(ctx, event.TypePatchRejected, "runtime", &tid, nil, event.PatchRejectedPayload{Patch: patch, Reason: err.Error()})
		return err
	}

	// Persist as event so replay can re-apply.
	_, err := r.emit(ctx, event.TypePatchApplied, "runtime", &tid, nil, event.PatchAppliedPayload{Patch: patch})
	if err != nil {
		return err
	}

	// Push updated graph snapshot to relevant agents.
	r.pushTaskSnapshotForTask(tid)
	return nil
}

func (r *Runtime) SayTask(ctx context.Context, tid task.TaskID, message string) error {
	pl := event.SayRequestedPayload{TargetTaskID: uint64(tid), Message: message}
	_, _ = r.emit(ctx, event.TypeSayRequested, "runtime", &tid, nil, pl)

	aid, ok := r.store.AgentForTask(tid)
	if !ok {
		return fmt.Errorf("no agent bound to task %d", tid)
	}
	r.bus.Deliver(aid, event.Event{Type: event.TypeSayRequested, Payload: event.MustMarshalPayload(pl)})

	_, err := r.emit(ctx, event.TypeSayDelivered, "runtime", &tid, &aid, pl)
	return err
}

func (r *Runtime) StopTask(ctx context.Context, tid task.TaskID, reason string) error {
	_, _ = r.emit(ctx, event.TypeStopRequested, "runtime", &tid, nil, event.StopRequestedPayload{Reason: reason})

	// Block the task on stop.
	_, _ = r.emit(ctx, event.TypeTaskBlocked, "runtime", &tid, nil, event.TaskBlockedPayload{Reason: "stopped"})

	if aid, ok := r.store.AgentForTask(tid); ok {
		// Best effort: notify the agent, then cancel.
		r.bus.Deliver(aid, event.Event{Type: event.TypeStopRequested, Payload: event.MustMarshalPayload(event.StopRequestedPayload{Reason: reason})})

		r.mu.Lock()
		cancel := r.agents[aid]
		r.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}

	_, err := r.emit(ctx, event.TypeStopApplied, "runtime", &tid, nil, event.StopRequestedPayload{Reason: reason})
	return err
}

func (r *Runtime) KillTask(ctx context.Context, tid task.TaskID, reason string) error {
	_, _ = r.emit(ctx, event.TypeKillRequested, "runtime", &tid, nil, event.KillRequestedPayload{Reason: reason})

	// Drop the task.
	from := ""
	if t, ok := r.store.Graph.Get(tid); ok {
		from = string(t.Status)
	}
	to := string(task.StatusDropped)
	_, _ = r.emit(ctx, event.TypeTaskStatusChanged, "runtime", &tid, nil, event.TaskStatusChangedPayload{From: from, To: to})

	if aid, ok := r.store.AgentForTask(tid); ok {
		r.bus.Deliver(aid, event.Event{Type: event.TypeKillRequested, Payload: event.MustMarshalPayload(event.KillRequestedPayload{Reason: reason})})

		r.bus.Unregister(aid)
		r.mu.Lock()
		cancel := r.agents[aid]
		if cancel != nil {
			cancel()
		}
		delete(r.agents, aid)
		delete(r.agentObjs, aid)
		if r.runningAgents > 0 {
			r.runningAgents--
		}
		r.mu.Unlock()
	}

	_, err := r.emit(ctx, event.TypeKillApplied, "runtime", &tid, nil, event.KillRequestedPayload{Reason: reason})
	return err
}

func (r *Runtime) SpawnAgent(ctx context.Context, tid task.TaskID) (agent.AgentID, error) {
	// Enforce idempotency: one agent per task.
	if aid, ok := r.store.AgentForTask(tid); ok && aid != 0 {
		return aid, nil
	}

	// Only ready tasks should be spawned.
	if t, ok := r.store.Graph.Get(tid); ok {
		if t.Status != task.StatusReady {
			return 0, fmt.Errorf("task %d is not ready (status=%s)", tid, t.Status)
		}
	}

	r.mu.Lock()
	// Strict concurrency gate.
	if !r.scheduler.CanSpawn(r.runningAgents) {
		r.mu.Unlock()
		return 0, fmt.Errorf("agent concurrency limit reached")
	}
	aid := r.nextAID
	r.nextAID++
	r.runningAgents++
	r.mu.Unlock()

	// Transition task to running.
	from := ""
	if t, ok := r.store.Graph.Get(tid); ok {
		from = string(t.Status)
	}
	to := string(task.StatusRunning)
	if _, err := r.emit(ctx, event.TypeTaskStatusChanged, "runtime", &tid, &aid, event.TaskStatusChangedPayload{From: from, To: to}); err != nil {
		// Rollback the runningAgents counter best-effort.
		r.mu.Lock()
		if r.runningAgents > 0 {
			r.runningAgents--
		}
		r.mu.Unlock()
		return 0, err
	}

	// Unified agent: cheap loop + conditional expensive (LLM) loop.
	// Prompt/messages are assembled by the agent.
	a := agent.NewAgentWithTools(aid, tid, r.tools)
	r.bus.Register(aid, a.Mailbox())

	// Store the instance in runtime (not in EventBus).
	r.mu.Lock()
	if r.agentObjs == nil {
		r.agentObjs = map[agent.AgentID]agent.MicroAgent{}
	}
	r.agentObjs[aid] = a
	r.mu.Unlock()

	ctxA, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.agents[aid] = cancel
	r.mu.Unlock()

	if _, err := r.emit(ctx, event.TypeAgentSpawned, "runtime", &tid, &aid, event.AgentSpawnedPayload{TaskID: uint64(tid)}); err != nil {
		return 0, err
	}

	// Immediately push a snapshot so the agent can build prompts right away.
	r.pushTaskSnapshotToAgent(aid)

	go a.Run(ctxA, func(act llmreply.Action) {
		_ = r.handleAction(context.Background(), aid, tid, act)
	})

	return aid, nil
}

func (r *Runtime) enqueuePermission(req permissionRequest) {
	r.permMu.Lock()
	defer r.permMu.Unlock()
	r.permQueue = append(r.permQueue, req)
}

// GrantPermission is the minimal control-plane hook to resolve a blocked task.
// MVP semantics: approve the oldest pending request for (task,agent) and update scope + unblock.
func (r *Runtime) GrantPermission(ctx context.Context, tid task.TaskID, aid agent.AgentID, reason string, scope task.Scope) error {
	// Patch scope first (validated by DAG/scope checks in PatchTask path).
	p := task.Patch{Scope: &scope}
	if err := r.PatchTask(ctx, tid, p); err != nil {
		return err
	}

	var resume *toolRequest
	var idx = -1
	r.permMu.Lock()
	for i := 0; i < len(r.permQueue); i++ {
		q := r.permQueue[i]
		if q.Target != permissionTargetSupervisor {
			continue
		}
		if q.TaskID == tid && (aid == 0 || q.AgentID == aid) {
			resume = q.ToolRequest
			idx = i
			break
		}
	}
	if idx >= 0 {
		r.permQueue = append(r.permQueue[:idx], r.permQueue[idx+1:]...)
	}
	r.permMu.Unlock()

	_, _ = r.emit(ctx, event.TypePermissionGranted, "runtime", &tid, &aid, event.PermissionGrantedPayload{Reason: reason, GrantedScope: scope, RequestID: toolRequestIDOf(resume), Tool: toolRequestNameOf(resume)})
	_, _ = r.emit(ctx, event.TypeTaskUnblocked, "runtime", &tid, &aid, event.TaskUnblockedPayload{Reason: "permission granted"})
	if resume != nil {
		go r.execTool(context.Background(), tid, aid, *resume)
	}
	return nil
}

func (r *Runtime) ApproveUserTool(ctx context.Context, tid task.TaskID, requestID, reason string) error {
	aid, ok := r.store.AgentForTask(tid)
	if !ok {
		return fmt.Errorf("no agent bound to task %d", tid)
	}

	var resume *toolRequest
	var idx = -1
	r.permMu.Lock()
	for i := 0; i < len(r.permQueue); i++ {
		q := r.permQueue[i]
		if q.Target != permissionTargetUser || q.ToolRequest == nil {
			continue
		}
		if q.TaskID != tid {
			continue
		}
		if aid != 0 && q.AgentID != aid {
			continue
		}
		if strings.TrimSpace(requestID) != "ALL" && q.ToolRequest.RequestID != requestID {
			continue
		}
		resume = q.ToolRequest
		idx = i
		break
	}
	if idx >= 0 {
		r.permQueue = append(r.permQueue[:idx], r.permQueue[idx+1:]...)
	}
	r.permMu.Unlock()
	if resume == nil {
		return fmt.Errorf("no pending user approval for task %d", tid)
	}
	if reason == "" {
		reason = "user approved dangerous tool"
	} else {
		reason = "user approved dangerous tool: " + reason
	}
	_, _ = r.emit(ctx, event.TypeUserApprovalGranted, "runtime", &tid, &aid, event.UserApprovalGrantedPayload{RequestID: resume.RequestID, Tool: resume.Name, Reason: strings.TrimSpace(reason)})
	r.bus.Deliver(aid, event.Event{Type: event.TypeUserApprovalGranted, Payload: event.MustMarshalPayload(event.UserApprovalGrantedPayload{RequestID: resume.RequestID, Tool: resume.Name, Reason: strings.TrimSpace(reason)})})
	_, _ = r.emit(ctx, event.TypeTaskUnblocked, "runtime", &tid, &aid, event.TaskUnblockedPayload{Reason: reason})
	go r.execTool(context.Background(), tid, aid, *resume)
	return nil
}

func (r *Runtime) RejectUserTool(ctx context.Context, tid task.TaskID, requestID string, reason string) error {
	aid, ok := r.store.AgentForTask(tid)
	if !ok {
		return fmt.Errorf("no agent bound to task %d", tid)
	}

	var reject *toolRequest
	var idx = -1
	r.permMu.Lock()
	for i := 0; i < len(r.permQueue); i++ {
		q := r.permQueue[i]
		if q.Target != permissionTargetUser || q.ToolRequest == nil {
			continue
		}
		if q.TaskID != tid {
			continue
		}
		if aid != 0 && q.AgentID != aid {
			continue
		}
		if strings.TrimSpace(requestID) != "ALL" && q.ToolRequest.RequestID != requestID {
			continue
		}
		reject = q.ToolRequest
		idx = i
		break
	}
	if idx >= 0 {
		r.permQueue = append(r.permQueue[:idx], r.permQueue[idx+1:]...)
	}
	r.permMu.Unlock()
	if reject == nil {
		return fmt.Errorf("no pending user approval for task %d", tid)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "user rejected dangerous tool without reason"
	} else {
		reason = "user rejected dangerous tool: " + reason
	}
	_, _ = r.emit(ctx, event.TypeUserApprovalRejected, "runtime", &tid, &aid, event.UserApprovalRejectedPayload{RequestID: reject.RequestID, Tool: reject.Name, Reason: reason})
	r.bus.Deliver(aid, event.Event{Type: event.TypeUserApprovalRejected, Payload: event.MustMarshalPayload(event.UserApprovalRejectedPayload{RequestID: reject.RequestID, Tool: reject.Name, Reason: reason})})
	_, _ = r.emit(ctx, event.TypePermissionRejected, "runtime", &tid, &aid, event.PermissionRejectedPayload{RequestID: reject.RequestID, Tool: reject.Name, Reason: reason})
	_, _ = r.emit(ctx, event.TypeTaskUnblocked, "runtime", &tid, &aid, event.TaskUnblockedPayload{Reason: "user rejected dangerous tool"})
	payload := event.ToolFailedPayload{RequestID: reject.RequestID, Tool: reject.Name, Reason: reason}
	_, _ = r.emit(ctx, event.TypeToolFailed, "runtime", &tid, &aid, payload)
	r.bus.Deliver(aid, event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(payload)})
	return nil
}

func (r *Runtime) execTool(ctx context.Context, tid task.TaskID, aid agent.AgentID, tr toolRequest) {
	exec, ok := r.tools.Get(tr.Name)
	if !ok {
		payload := event.ToolFailedPayload{RequestID: tr.RequestID, Tool: tr.Name, Reason: "unknown tool"}
		_, _ = r.emit(ctx, event.TypeToolFailed, "runtime", &tid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(payload)})
		return
	}

	_, _ = r.emit(ctx, event.TypeToolStart, "runtime", &tid, &aid, event.ToolStartPayload{Tool: tr.Name})
	ctxTool, cancel := context.WithTimeout(ctx, tr.Timeout)
	defer cancel()

	res, err := exec.Run(ctxTool, tool.Request{ID: tr.RequestID, Name: tr.Name, Input: tr.Input, TimeoutMS: int64(tr.Timeout / time.Millisecond)}, func(delta string) {
		_, _ = r.emit(context.Background(), event.TypeToolLogDelta, "tool", &tid, &aid, struct {
			RequestID string `json:"request_id"`
			Tool      string `json:"tool"`
			Delta     string `json:"delta"`
		}{RequestID: tr.RequestID, Tool: tr.Name, Delta: delta})
	})
	if err != nil {
		reason := err.Error()
		if errorsIsDeadlineExceeded(err) {
			_, _ = r.emit(ctx, event.TypeToolTimeout, "runtime", &tid, &aid, struct {
				RequestID string `json:"request_id"`
				Tool      string `json:"tool"`
				Reason    string `json:"reason"`
			}{RequestID: tr.RequestID, Tool: tr.Name, Reason: reason})
		} else {
			_, _ = r.emit(ctx, event.TypeToolError, "runtime", &tid, &aid, struct {
				Tool   string `json:"tool"`
				Reason string `json:"reason"`
			}{Tool: tr.Name, Reason: reason})
		}
		payload := event.ToolFailedPayload{RequestID: tr.RequestID, Tool: tr.Name, Reason: reason}
		_, _ = r.emit(ctx, event.TypeToolFailed, "runtime", &tid, &aid, payload)
		r.bus.Deliver(aid, event.Event{Type: event.TypeToolFailed, Payload: event.MustMarshalPayload(payload)})
		_, _ = r.emit(ctx, event.TypeToolEnd, "runtime", &tid, &aid, event.ToolEndPayload{Tool: tr.Name, Status: "error"})
		return
	}

	summary := res.Summary
	if !res.OK && strings.TrimSpace(summary) == "" {
		summary = strings.TrimSpace(res.Error)
	}
	toolResultPayload := event.ToolResultPayload{RequestID: tr.RequestID, Tool: tr.Name, OK: res.OK, Output: res.Output, Summary: summary}
	_, _ = r.emit(ctx, event.TypeToolResult, "runtime", &tid, &aid, toolResultPayload)
	r.bus.Deliver(aid, event.Event{Type: event.TypeToolResult, Payload: event.MustMarshalPayload(toolResultPayload)})
	_, _ = r.emit(ctx, event.TypeToolEnd, "runtime", &tid, &aid, event.ToolEndPayload{Tool: tr.Name, Status: "ok"})
	r.bus.Deliver(aid, event.Event{Type: event.TypeToolEnd, Payload: event.MustMarshalPayload(event.ToolEndPayload{Tool: tr.Name, Status: "ok"})})
}

func (r *Runtime) pushTaskSnapshotForTask(tid task.TaskID) {
	aid, ok := r.store.AgentForTask(tid)
	if !ok || aid == 0 {
		return
	}
	r.pushTaskSnapshotToAgent(aid)
}

func (r *Runtime) pushTaskSnapshotToAgent(aid agent.AgentID) {
	snap := r.Snapshot()
	r.bus.Deliver(aid, event.Event{Type: event.TypeTaskSnapshot, Payload: event.MustMarshalPayload(event.TaskSnapshotPayload{Graph: snap.Graph})})
}

type Snapshot struct {
	Seq     event.Seq
	Graph   task.Graph
	Agents  map[agent.AgentID]task.TaskID
	Now     time.Time
	LogPath string
}

// Snapshot returns a copy of the current in-memory state for inspection/debugging.
func (r *Runtime) Snapshot() Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Copy graph
	g := task.Graph{Tasks: map[task.TaskID]*task.Task{}}
	for id, t := range r.store.Graph.Tasks {
		cp := *t
		g.Tasks[id] = &cp
	}

	agents := map[agent.AgentID]task.TaskID{}
	for aid, tid := range r.store.Agents {
		agents[aid] = tid
	}

	return Snapshot{
		Seq:    r.seq,
		Graph:  g,
		Agents: agents,
		Now:    time.Now(),
	}
}

func (r *Runtime) initIDsFromStoreLocked() {
	var maxT task.TaskID
	for id := range r.store.Graph.Tasks {
		if id > maxT {
			maxT = id
		}
	}
	var maxA agent.AgentID
	for id := range r.store.Agents {
		if id > maxA {
			maxA = id
		}
	}
	if maxT > 0 {
		r.nextTID = maxT + 1
	}
	if maxA > 0 {
		r.nextAID = maxA + 1
	}
}

func (r *Runtime) Replay(ctx context.Context, eventsPath string) (*store.MemStore, error) {
	_ = ctx
	evts, err := event.ReadFile(eventsPath)
	if err != nil {
		return nil, err
	}

	s := store.NewMemStore()
	llmReplay := map[string]event.LLMRespondedPayload{}
	var lastSeq event.Seq
	for _, e := range evts {
		if err := s.Apply(e); err != nil {
			return nil, err
		}
		if e.Seq > lastSeq {
			lastSeq = e.Seq
		}
		if e.Type == event.TypeLLMResponded {
			var p event.LLMRespondedPayload
			if err := json.Unmarshal(e.Payload, &p); err == nil {
				if p.RequestID != "" {
					llmReplay[p.RequestID] = p
				}
			}
		}
	}

	r.mu.Lock()
	r.store = s
	r.seq = lastSeq
	r.initIDsFromStoreLocked()
	r.replayNoLLM = true
	r.llmReplay = llmReplay
	r.mu.Unlock()

	return s, nil
}

const defaultRootTaskSummary = "满足用户需求。若无需求，等待用户提出"

// EnsureRootTask creates a single root task when the graph is empty.
//
// This is meant for cold start: agents are always bound to tasks, so we need
// a bootstrap task to attach the first agent to.
//
// Idempotent: if any task already exists, it does nothing.
func (r *Runtime) EnsureRootTask(ctx context.Context, summary string) (task.TaskID, bool, error) {
	if strings.TrimSpace(summary) == "" {
		summary = defaultRootTaskSummary
	}

	r.mu.Lock()
	empty := r.store == nil || r.store.Graph == nil || len(r.store.Graph.Tasks) == 0
	r.mu.Unlock()

	if !empty {
		return 0, false, nil
	}

	id, err := r.CreateTask(ctx, summary, nil)
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (r *Runtime) SubscribeActions(buffer int) (<-chan actionlog.Entry, func()) {
	if r == nil {
		ch := make(chan actionlog.Entry)
		close(ch)
		return ch, func() {}
	}
	if buffer <= 0 {
		buffer = 64
	}
	ch := make(chan actionlog.Entry, buffer)

	r.mu.Lock()
	r.actionSubs = append(r.actionSubs, ch)
	r.mu.Unlock()

	return ch, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, sub := range r.actionSubs {
			if sub == ch {
				r.actionSubs = append(r.actionSubs[:i], r.actionSubs[i+1:]...)
				close(ch)
				break
			}
		}
	}
}

func (r *Runtime) publishAction(entry actionlog.Entry) {
	if r == nil {
		return
	}
	r.mu.Lock()
	subs := append([]chan actionlog.Entry(nil), r.actionSubs...)
	r.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- entry:
		default:
		}
	}
}

type toolTerminalBundle struct {
	manager any
}

func toolRequestIDOf(tr *toolRequest) string {
	if tr == nil {
		return ""
	}
	return tr.RequestID
}

func toolRequestNameOf(tr *toolRequest) string {
	if tr == nil {
		return ""
	}
	return tr.Name
}

func errorsIsDeadlineExceeded(err error) bool {
	return err != nil && errors.Is(err, context.DeadlineExceeded)
}

func toolTerminalManagerNew() any                    { return tool.NewTerminalManagerForRuntime() }
func toolTerminalNew(manager any) tool.Executor      { return tool.NewTerminalForRuntime(manager) }
func toolTerminalInputNew(manager any) tool.Executor { return tool.NewTerminalInputForRuntime(manager) }
func toolTerminalCloseAll(manager any)               { tool.CloseAllTerminalsForRuntime(manager) }

func (r *Runtime) Tick(ctx context.Context) error {
	for _, t := range r.store.ReadyTasks() {
		if t.Status != task.StatusReady {
			continue
		}
		if aid, ok := r.store.AgentForTask(t.ID); ok && aid != 0 {
			continue
		}
		r.mu.Lock()
		can := r.scheduler.CanSpawn(r.runningAgents)
		r.mu.Unlock()
		if !can {
			break
		}
		if _, err := r.SpawnAgent(ctx, t.ID); err != nil {
			continue
		}
	}
	return r.log.Flush()
}

func (r *Runtime) CheckTask(_ context.Context, tid task.TaskID) error {
	if tid == 0 {
		return fmt.Errorf("task id is 0")
	}
	if _, ok := r.store.Graph.Get(tid); !ok {
		return fmt.Errorf("task %d not found", tid)
	}
	aid, ok := r.store.AgentForTask(tid)
	if !ok || aid == 0 {
		return nil
	}
	requestID := fmt.Sprintf("check-%d-%d-%d", tid, aid, time.Now().UnixNano())
	r.bus.Deliver(aid, event.Event{Type: event.TypeAgentDiagnosticRequested, Payload: event.MustMarshalPayload(event.AgentDiagnosticRequestedPayload{RequestID: requestID})})
	return nil
}
