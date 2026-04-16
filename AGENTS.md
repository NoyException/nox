# NOX / AGENTS.md (Concurrency-Native Agent Runtime Specification)

项目代号：nox

nox 的目标不是“做一个智能体”，而是构建一个 **Agent Runtime Kernel**。  
它类似一个操作系统：调度 worker、管理事件、保证一致性，并让执行过程可以被暂停、修改、回放和审计。

核心理念：

Execution is a Live Program

在 nox 中：

- **Session Tree 是程序结构**
- **Agent 是 worker**
- **Event 是系统事实**
- **Runtime 是调度内核**
- **LLM 是昂贵的推理协处理器**

---

# 1. 系统核心模型

nox 由五个基础层组成：

|层级|概念|作用|
|---|---|---|
|结构层|Session Tree / Dependency DAG|表达任务语义结构与执行依赖|
|执行层|MicroAgent|并发 worker|
|状态层|State Store|全局一致性状态|
|能力层|Tool|外部能力|
|事实层|Event|系统发生的事实|

执行数据流：

```
Session Tree / Dependency Graph
↓
Scheduler
↓
MicroAgents
↓
Actions
↓
Tools
↓
Event Bus
↓
State Store
```

Runtime 负责：

- 并发调度
- 权限管理
- Agent 生命周期
- Event Sourcing
- LLM 调度

Runtime 可以被视为系统的 **执行内核（execution kernel）**。所有 Agent、Session、Tool 和 Event 都在 Runtime 的统一调度之下运行。

Runtime **不直接参与决策**。它的职责是保证：

- 系统状态一致
- 并发执行安全
- 执行过程可观测
- 行为可重放

因此 nox 更像一个 **Agent Operating System**，而不是单一的智能体框架。

---

# 2. Session System

nox 使用两个结构表达任务：

1. **Session Tree**（语义分解）
2. **Dependency DAG**（执行依赖）

Session Tree 负责表达任务如何被逐步细化：

```
Root Session
├─ Subsession A
├─ Subsession B
└─ Subsession C
```

Session Tree 是一种 **语义结构（semantic structure）**。

它描述的是问题如何被理解与拆分，而不是执行顺序。

---

Dependency DAG 决定调度：

```
所有 deps 完成 → Session 才能被调度运行
```

DAG 表示 **真实执行依赖关系**。

一个 Session 可能在 Tree 中属于某个父任务，但它的执行依赖可能来自 Tree 的其他分支。

Runtime 必须保证 DAG **无环（acyclic）**。

任何 PATCH 操作如果引入循环依赖，必须被拒绝。

Session Tree 与 Dependency DAG 的组合使得系统既能够表达语义结构，又能表达执行约束。

---

## 2.1 Session 字段

```
id
priority
status
summary
acceptance
scope
deps
parent
children
notes
```

字段说明：

### summary

Session 的简要描述，用于让 Agent 快速理解当前任务目标。

summary 应该表达 **任务意图（intent）**，而不是完整执行步骤。

---

### acceptance

任务完成的判定标准。

Agent 在结束任务前应验证 acceptance 是否满足。

acceptance 的设计目标是避免：

- 提前结束
- 任务漂移
- 不可验证结果


---

### deps

当前 Session 的依赖 Session 列表。

只有当 deps 中所有任务完成后，当前 Session 才能被调度执行。

---

### notes

任务执行过程中的补充信息，例如：

- 调试信息
- 策略说明
- 失败原因
- 中间结果


notes 不影响调度，但对人类观察系统行为非常重要。

---

status：

```
pending
running
finished
aborted
```

状态说明：

- pending：等待 deps 中
- running：运行中
- finished：任务被标记为完成
- aborted：任务被 stopped / interrupted 中止

重要区分：

- `session.status` 只描述**任务级**生命周期，上述四种之外不再引入额外 session status
  - Session Tree 中当 `session.status == running` 时，会被 agent 状态覆盖显示
- LLM 提供的 `working | idle | request_decision` 只能更新 agent 状态，**不能直接回写 `session.status` 或 `session.summary`**
- session lifecycle 进入 `aborted` 时，agent semantic status 应被保留，不应被覆盖为额外的 `aborted` agent status

---

### priority：

```
P0 P1 P2 P3
```

优先级影响 Scheduler 的调度顺序，但不会打破依赖关系。

---

## 2.2 Scope（权限边界）

Session 定义权限：

```
scope:
  paths: []
  perms: ro | rw | exec
  network: allow | deny
```

Scope 定义了 Session 可以访问的资源边界。

Scope 的存在是为了：

- 防止 Agent 意外修改不相关文件
- 防止 Tool 被滥用
- 允许 Runtime 做权限审计

ToolAction 执行前必须由 runtime 校验 scope。

如果 Agent 请求的操作超出 scope，Runtime 会拒绝执行，并生成 `permission_denied` 事件。

Scope 可以通过 PATCH 请求修改，但必须经过 Permission Queue 串行验证。

---

# 3. MicroAgent

每个 MicroAgent 必须绑定一个 Session。

结构：

```
SessionBinding
LocalContext
Mailbox
DecisionLoop
```

### SessionBinding

Agent 当前负责的 Session。

### LocalContext

Agent 的局部记忆，例如：

- 最近工具输出
- 子任务状态
- 推理缓存
- `StatusState` / `StatusTarget`：当前 agent 对外暴露的状态对象，供父 agent 或 user 观察

对外状态至少包含：

```
state: working | idle | request_decision
target: string   # 一句话说明当前目标、阻塞原因或所需决策
```

父 agent 或 user 不需要等待额外控制消息；它们通过读取子 agent 的 `LocalContext.StatusState` 与 `LocalContext.StatusTarget` 来理解子 agent 当前处于工作中、空转等待，还是请求上级决策。

LocalContext 不属于全局状态，因此可以被安全丢弃或重建；但 `StatusState/StatusTarget` 必须在事件中可重建，以便调度、观测与 replay。

### Mailbox

事件队列，用于接收 Event Bus 发送的事件。

### DecisionLoop

Agent 的主执行循环。

生命周期：

```
spawn
loop
exit
```

DecisionLoop：

```
read events
update target
reason (optional LLM)
produce action
execute action
schedule next wake
```

Agent 使用 **Actor Model**：

```
Actor = MicroAgent
Mailbox = Event Queue
```

Agent 之间不直接调用，只通过 Event Bus 通信。

这种设计避免共享状态导致的并发复杂性。

---

# 4. 层级 Agent 模型

nox 的控制模型是 **递归的**。

系统结构：

```
Human
↓
Root Agent
↓
Supervisor Agent
↓
Leaf Agent
```

系统不区分：

```
human → agent
agent → sub-agent
```

每个 agent 都把自己的 **父 agent 当作用户**。

因此控制协议是统一的。

这种递归结构允许系统逐层抽象任务，同时保持控制路径清晰。

---

# 5. Agent Control Protocol (HACP)

控制协议是**单向控制、状态上行可见**的。

父 / user → 子：

```
STOP
PATCH
SAY
INTERRUPT
```

子 agent **不再**通过独立控制流向父 agent 发送 `ASK`。

子 agent 如果需要等待、空转、请求上级决策，或等待危险操作审批，必须通过自身状态与事实事件暴露原因；Runtime 与父 agent 基于这些事实进行调度和干预。

解释：

### STOP

请求 agent 在当前 LLM 请求结束后暂停，并阻止后续自动触发下一次 LLM 请求。

`STOP` 不会立即取消当前 in-flight LLM 请求，也不会立即取消已经在运行中的 detached action。
它的效果是在当前请求/步骤自然收敛后，把 agent 置为状态型 blocked，等待新的 `SAY`。

### PATCH

修改子任务树。

Runtime 必须验证：

- DAG 无环
- scope 合法
- deps 合法

### SAY

父 agent 或 user 对子 agent 的回复消息。

`SAY` 可以提供补充信息、策略选择或简单确认；它**只解除状态型阻塞**（`idle` / `request_decision`），**不能解除危险操作审批阻塞**。

### APPROVE / REJECT

user 对危险操作审批队列的裁决。

`APPROVE` / `REJECT` **只解除危险操作审批阻塞**，不会替代 `SAY` 去解除 `idle` / `request_decision` 造成的状态型阻塞。

### INTERRUPT

立即中断 agent 当前行为。

`INTERRUPT` 必须：

- 立即取消当前 in-flight LLM 请求
- 立即取消当前正在进行的行为 / detached action
- 不对被取消的当前 LLM 请求做自动重试
- 将 agent 置为状态型 blocked，等待新的 `SAY`

### 状态驱动的上行协作

子 agent 与父 agent 的协作不再依赖 `ASK` 这种显式上行控制消息，而改为以下机制：

1. 子 agent 在每次关键决策点更新 `LocalContext.StatusState` 与 `LocalContext.StatusTarget`
2. 当状态为 `idle` 或 `request_decision` 时，子 agent 打开 **状态型阻塞**
3. 当 LLM 规划出需要 user 审批的危险操作时，子 agent 打开 **审批型阻塞**
4. 当 agent 已发出 LLM 请求、正在等待结果时，子 agent 打开 **LLM in-flight 阻塞**
5. agent 的有效阻塞状态为：`blocked = statusBlocked || approvalBlocked || llmInFlight`
6. runtime 将子状态转发给父 agent（例如通过 `status_updated` 事件）
7. 父 agent 或 user 读取 `StatusTarget` 并决定下一步
8. 父 agent 或 user 通过 `SAY` 解除状态型阻塞，通过 `APPROVE/REJECT` 解除审批型阻塞，通过 `LLMResultReady` 解除 LLM in-flight 阻塞
9. 只有当三类阻塞都被解除时，子 agent 才恢复 DecisionLoop

这里的 `pendingPreempt` 不再是 scheduler 维护的全局调度位，而是 agent loop 内部的“收到新事实、需要尽快进入下一次 cheap/expensive loop”的本地标志。

这种设计保持控制面简单：控制命令始终由上向下发送，而子 agent 只暴露事实状态、摘要和审批需求。

---

# 6. LLM Scheduling Model

LLM 是系统中 **最昂贵的资源**。

nox 将 LLM 视为类似 CPU 的调度资源，但**具体何时再次唤起某个 agent，不再由 scheduler 的 wake queue 决定，而由 agent loop 自行决定**。

MicroAgent 在每次 DecisionLoop 结束时必须输出：

```
next_wake
status_summary.state
status_summary.target
```

其中：

```
status_summary.state = working | idle | request_decision
status_summary.target = 一句话说明
```

语义约束：

- `working`：agent 正在推进任务，可继续设置自己的下一次 wake
- `idle`：agent 当前没有可执行工作，正在等待外部信息、子任务变化或父级提示
- `request_decision`：agent 已识别出需要父 agent 或 user 决策的分叉点、风险点或信息缺口

当 LLM 返回 `idle` 或 `request_decision` 时：

- 当前子 agent 打开 **状态型阻塞**
- agent loop 暂停自己的 wake timer
- runtime 将子状态转发给父 agent
- 父 agent 收到子状态事件后，将 `pendingPreempt = true`
- `status_summary.target` 成为父 agent / user 的主要观察界面
- 子 agent 在新的 `SAY` 到来前都不应继续 Expensive Loop

当 LLM 规划出需要 user 审批的危险操作时：

- 当前子 agent 打开 **审批型阻塞**
- agent loop 同样暂停自己的 wake timer
- Runtime 负责把审批请求交给 user，并在 `APPROVE/REJECT` 后把结果投递回 agent
- 子 agent 在审批结果返回前都不应继续 Expensive Loop

当 agent 已发出 LLM 请求、正在等待响应时：

- 当前子 agent 打开 **LLM in-flight 阻塞**
- 该阻塞只能由对应的 `LLMResultReady`（或同等 LLM 响应事件）解除
- 在该响应到达前，agent 不应再次进入新的 Expensive Loop
- wake timer 在这段等待期间同样处于暂停/保留剩余时间的语义下

这里同样强调：这是 **agent 级** blocked，而不是 session 级 blocked；session 是否 blocked 只能由任务/控制面事件决定。

Prompt 协议也必须匹配这一约束：LLM 不能只返回下一步动作，还必须显式返回自身状态与一句话 target，供 agent/runtime 写入 `LocalContext.StatusState` 与 `LocalContext.StatusTarget`。`aborted` 只属于 session lifecycle，不属于 agent semantic status。

### 6.1 Wake / Preempt 约定

- `next_wake` 是 agent-owned timer，不是 scheduler-owned queue。
- 当 agent 进入任意一种 blocked 状态时，wake timer 必须暂停，并把剩余时间保存为 paused remaining wake。
- 这里的 blocked 包括：状态型阻塞、审批型阻塞、以及 `llmInFlight` 阻塞。
- blocked 期间时间**不会继续消耗** paused remaining wake。
- 无论 agent 当前是否 blocked，只要来了一个抢占请求（例如 `SAY`、审批结果、`LLMResultReady`、子状态变化、工具结果），agent 都必须把 wake 剩余时间收敛为：`min(当前剩余时间, 250ms)`。
- 如果当时 blocked，这个收敛只更新暂停中的剩余时间；等 agent 真正解除全部阻塞后，再按该剩余时间恢复。
- 如果当时未 blocked，则直接把当前 wake timer 收敛为 `min(当前剩余时间, 250ms)`。

---

## 6.2 事件驱动的父级抢占

某些事件会让 agent loop **尽快处理新事实**：

```
SAY
APPROVE
REJECT
LLMResultReady
PATCH
STOP
INTERRUPT
tool_error
tool_timeout
permission_granted
permission_rejected
watchdog_alert
child_agent_exit
child_status_blocked
status_updated
```

但这些事件不再写入 scheduler 的 per-agent wake/preempt 队列。相反：

- runtime 只负责把事件投递到目标 agent 的 mailbox
- agent loop 在收到事件后自行把 `pendingPreempt` 设为 `true`
- 然后用 `min(当前剩余时间, 250ms)` 规则收敛 wake
- 若当前未被有效阻塞，agent 会尽快进入下一次 loop
- 若当前仍被有效阻塞，则只更新暂停中的剩余 wake，等待所有阻塞源解除后恢复

因此，**抢占语义属于 agent loop，而不是 scheduler**。

---

## 6.3 Cheap Loop vs Expensive Loop

DecisionLoop 分两层：

Cheap Loop（不调用 LLM）：

- 更新状态
- 应用 PATCH
- 检查工具进度
- 处理 STOP/INTERRUPT
- 处理 `SAY`
- 处理 `APPROVE/REJECT`
- 刷新 `StatusTarget`


Expensive Loop（调用 LLM）：

- 生成新 Action
- 规划 Session
- 决策复杂策略
- 输出 `working | idle | request_decision` 、摘要与推理过程

判定函数：

```
need_llm = f(events, state, budget, risk)
```

如果 agent 当前处于有效 `blocked`：

- `statusBlocked=true` 且尚未收到新的 `SAY` 时，`need_llm` 应为 false
- `approvalBlocked=true` 且尚未收到新的 `APPROVE/REJECT` 时，`need_llm` 应为 false
- `llmInFlight=true` 且尚未收到新的 `LLMResultReady` 时，`need_llm` 应为 false
- 只要任一阻塞源未解除，agent 都不应继续 Expensive Loop

---

# 7. Action System

Action 是 Agent 对 Runtime 或 Tools 发出的执行指令。

Action 可以被视为 **Agent 的指令集（instruction set）**。

Action Registry 根据 Action 类型分派到对应 Action Handler。
Handler 负责调用 Runtime 或 Tool 完成执行。

Action Registry 等协定的包应当尽可能0依赖，而 Action Handler 应当各自拥有各自的包且可以依赖必要的 runtime 或外部系统组件

此外：

- `ActionRequest`、`Rendered`、action parser、以及 `Engine` 接口都属于 Action 协议层
- runtime 只应持有协议层 `Engine` 接口，而不应直接持有具体 dispatcher 实现类型
- dispatcher 负责 action id 分配、registry 分发、resume 恢复与 detached action manager 协调
- dispatcher 依赖各 handler 包；handler 再分别依赖 runtime 或 tool
- `RuntimeDeps` 这类聚合中介接口应删除，避免重新长出依赖八爪鱼
- `project root`、事件落盘/回放发射等基础设施应优先抽成独立 collaborator，而不是继续堆进 runtime 本体
- 入口层（cmd / tui / integration harness）对 runtime 的默认装配应统一收紧到 `bootstrap`，不要在多个入口各自拼装 engine / tool / llm / state

---

## 7.1 Action 类型

从执行语义上，Action 可以分为两大类：

- ToolAction: 调用 Tool 执行外部操作。
- RuntimeAction: 直接由 Runtime 执行的操作，例如修改 Session Tree、HACP 协议操作。

从生命周期上，Action 可以分为：

- Instant Action: 在当前 Agent step 内完成执行，例如 `SAY`、`PATCH`、`STOP`、`INTERRUPT`。
- Detached Action: 启动后与 Agent step 解耦，例如 ToolAction 中的 terminal。

---

## 7.2 Detached Action 执行模型

这些 Action 必须支持以下接口：

- start()：启动 Action，立即返回一个 Action ID
- cancel()：取消正在执行的 Action，同时终结相关资源
- status()：查询 Action 当前状态，例如进行中、已完成、已取消等
- update() 读取外部当前状态并写回 snapshot；默认调用策略是 consumer 在 render 前触发一次 update，runtime 也可在关键事件后主动 update。
- render()：用于渲染 Action 进度，例如工具输出、当前状态等，用于组装 prompt

## 7.3 Action 事件模型

基础事件：

```
action_start
action_end
action_error
action_timeout
```

Action 在执行过程中必须持续产生事件。

这些事件允许：

- 实时监控
- 调试
- Replay

---

# 8. Tool System

Tool 是系统与外部世界交互的能力接口。

Tool 代表所有 Runtime 无法直接完成的外部能力，例如：

- 文件系统操作
- 网络访问
- 编译与运行程序
- 数据库查询
- API 调用
- 交互式进程访问

Tool 本身只定义“可以做什么”，不定义一次调用的生命周期形态。
同一个 Tool 可以被不同类型的 Action 以不同方式使用。

---

# 9. Agent Budget

系统必须限制并发 Agent 数量。

典型配置：

```
max_leaf_agents = 4–8
max_tree_height = 2-4
```

限制 Leaf Agent 数量可以避免：

- LLM 调用爆炸
- 调度复杂度上升
- 工具资源争用

---

# 10. Scheduler

Scheduler 是 Runtime 的核心组件之一。

Scheduler 负责：

```
spawn agents
respect dependencies
limit concurrency
```

Scheduler 的目标是保持系统 **高吞吐、低冲突、可预测**。

在当前模型下，Scheduler **不再**维护：

- per-agent wake queue
- `next_wake_at`
- `preempt` 位
- 全局 wake 排序

这些都属于 agent-owned wake loop。

对于层级调度，Scheduler 当前只需要保证：

- 当任务 `ready` 时，若并发预算允许，则可 spawn agent
- 当任务依赖未满足时，不会被 spawn
- 当 agent 结束后，可释放并发额度给其他 ready session

父子之间的“尽快处理”由 mailbox 事件和 agent 本地 `pendingPreempt` 完成，而非 scheduler 的 per-agent 状态机。

---

# 11. Permission Queue

Scope 修改必须串行。

Permission Queue 是一个仲裁系统，用于处理：

- 扩展 scope
- 文件权限申请
- 网络权限申请

如果多个 Agent 同时申请权限，Runtime 必须按顺序处理。

这样可以避免死锁和竞态条件。

---

# 12. State Store

State Store 保存系统的核心状态：

```
SessionGraph
AgentRegistry
Permissions
ToolState
Summaries
```

State Store 是 Runtime 的 **Single Source of Truth**。

所有调度决策都基于 State Store。

---

# 13. Event Bus

Event Bus 是系统的通信基础设施。

所有组件通过 Event Bus 通信。

Event 结构：

```
id
type
timestamp
payload
```

Event 是 **不可变事实（immutable fact）**。

一旦生成，Event 不允许被修改。

---

# 14. Failure & Watchdog Model

Agent Runtime 必须能够检测异常行为。

常见失败类型：

- tool hang
- tool timeout
- agent stall
- event storm


Runtime 必须提供 watchdog 机制。

典型 watchdog 事件：

```
watchdog_alert
agent_stall
tool_heartbeat_missing
```

当 Runtime 检测到异常时，可以：

- 向相关 agent mailbox 投递事件
- 促使父 agent 因新事件而设置 `pendingPreempt`
- 强制 STOP
- 自动 INTERRUPT

对于非异常但需要协作的情形，系统不使用 `ASK`。相反，agent 应通过 `StatusState/StatusTarget` 报告 `idle` 或 `request_decision`，由父 agent 或 user 使用 `SAY` 回复。

---

# 15. Logging, Event Sourcing & Replay

nox 使用 **Event Sourcing** 记录系统执行。

日志结构：

```
events.jsonl
agents.jsonl
sessions.json
summary.jsonl
```

所有状态都可以从事件日志重建。

---

## Deterministic Replay

LLM 是非确定性的。

为了保证 Replay 的一致性：

```
LLM_call → recorded as event
```

Replay 时 **不会重新调用 LLM**。

Runtime 直接使用日志中的 LLM 输出。

因此，LLM 返回的 `status_summary.state` 与 `status_summary.target` 也必须被记录，以保证：

- 父子协作路径可复现
- blocked / unblocked 转换可审计
- `preempt` 触发原因可分析

这样可以保证：

- 调试可复现
- 执行历史可审计
- 系统行为可分析

---

# 16. Runtime Guarantees

runtime 必须保证：

```
concurrency-native
actor-based agents
adaptive LLM scheduling
status-driven upward visibility
non-blocking tools
serial permission arbitration
editable session graph
event sourcing
replayable execution
```

Execution is a program.  
Agents are workers.  
The Session Tree is the brain of the system.

---

# 17. Action Dispatcher & Handler Dependency Rules

The Action stack must follow this dependency direction:

```
action (protocol)
<- dispatcher
<- handlers
<- runtime adapters / tool adapters
```

More concretely:

- `action` only contains protocol objects such as `Action`, `Spec`, `Rendered`, and `ActionRequest`.
- `dispatcher` owns action id allocation, registry lookup, resume dispatch, and detached action manager orchestration.
- `dispatcher` depends on handler interfaces and concrete handler packages.
- handler implementations must live as top-level packages, not under `action` and not inside the `runtime` package.
- runtime should only depend on protocol-layer `Engine` interfaces; default dispatcher wiring should be injected from outside runtime or via protocol-level registration hooks.
- `RuntimeDeps`-style aggregate dependency bags are forbidden; handlers should depend on concrete collaborators directly.
- tool-facing handlers may depend on `tool`.
- runtime-facing handlers may depend on the concrete runtime package when necessary, but event emission, workspace root, and similar infrastructure should still trend toward separate collaborators instead of expanding runtime semantics.
- runtime should stay focused on session / agent orchestration; workspace root resolution and event emission should live in separate packages and be consumed as collaborators.
- `event log append + seq + replay apply + in-memory store projection` should be treated as one state-backend layer and should evolve together.
- `cmd` and `tui` should obtain default runtime wiring from `bootstrap`, not from ad-hoc constructor logic spread across entrypoints.

Handler packages should be split by purpose to avoid dependency sprawl. At minimum:

- `handler/runtimehandler` for runtime actions such as `finish`, `patch`, `add_child`, `say`, `stop`, `interrupt`
- `handler/toolhandler` for tool-backed actions such as `filesystem`, `terminal`

If a handler package starts to accumulate unrelated dependencies, split it further by action family or even per action.
