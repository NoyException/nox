# nox

一个面向 Agent Runtime 的 Go 项目，当前提供命令行运行模式和交互式 TUI。

## 快速启动

### 1. 环境要求

- Go `1.23.7` 或兼容版本
- Windows / macOS / Linux

### 2. 启动交互界面

在项目根目录运行：

```powershell
go run .\cmd\noxd tui
```

首次启动会自动在项目下创建 `runs\时间戳\events.jsonl` 日志文件。

### 3. 启动一次性 CLI 运行

```powershell
go run .\cmd\noxd
```

常用参数：

- `-log`：指定事件日志路径
- `-graph`：从任务图文件启动
- `-root-summary`：设置默认根任务描述
- `-ticks`：运行 tick 次数
- `-tick-sleep`：tick 间隔

示例：

```powershell
go run .\cmd\noxd -ticks 20 -tick-sleep 200ms -log .\events.jsonl
```

## 配置 LLM

项目当前支持三种 provider：

- `mock`：默认值，适合本地调试，不需要 API Key
- `chatgpt`
- `deepseek`

### 方式一：用环境变量配置

#### ChatGPT / OpenAI 兼容接口

```powershell
$env:NOX_LLM_PROVIDER = 'chatgpt'
$env:NOX_LLM_MODEL = 'gpt-4o-mini'
$env:NOX_CHATGPT_API_KEY = '你的_API_Key'
# 可选：自定义兼容网关
$env:NOX_CHATGPT_BASE_URL = 'https://api.openai.com'

go run .\cmd\noxd tui
```

#### DeepSeek

```powershell
$env:NOX_LLM_PROVIDER = 'deepseek'
$env:NOX_LLM_MODEL = 'deepseek-chat'
$env:NOX_DEEPSEEK_API_KEY = '你的_API_Key'
# 可选：自定义兼容网关
$env:NOX_DEEPSEEK_BASE_URL = 'https://api.deepseek.com'

go run .\cmd\noxd tui
```

### 方式二：用命令行参数覆盖（CLI）

```powershell
go run .\cmd\noxd -llm-provider chatgpt -llm-model gpt-4o-mini -chatgpt-key 你的_API_Key
```

DeepSeek 示例：

```powershell
go run .\cmd\noxd -llm-provider deepseek -llm-model deepseek-chat -deepseek-key 你的_API_Key
```

> 当前 `tui` 子命令自身没有单独暴露 `-llm-provider` 这类参数；如果你使用 TUI，建议通过环境变量配置 LLM。主 CLI 模式同时支持环境变量和命令行参数。

## 如何使用

### 在 TUI 中操作

启动：

```powershell
go run .\cmd\noxd tui
```

TUI 中支持这些基础命令：

- `help` 或 `?`：查看帮助
- `exit` / `quit`：退出
- `SAY <task_id> <message>`：给任务发送消息
- `PATCH <task_id> <json>`：更新任务图
- `STOP <task_id>`：暂停任务
- `KILL <task_id>`：终止任务
- `CHECK <task_id>`：检查任务状态
- `APPROVE <task_id> <request_id|ALL> [message]`：批准请求
- `REJECT <task_id> <request_id|ALL> [message]`：拒绝请求

示例：

```text
SAY 1 请先分析当前任务结构
CHECK 1
APPROVE 1 ALL
```

### 从任务图启动

如果你已经有任务图文件，可以这样运行：

```powershell
go run .\cmd\noxd -graph .\your-graph.json
```

支持 `.json` 数组或 `.jsonl` 格式的任务输入。

### 回放日志

```powershell
go run .\cmd\noxd -replay .\events.jsonl -dump
```

如果要在回放后继续运行并写入新日志：

```powershell
go run .\cmd\noxd -replay .\events.jsonl -continue-log .\events-continued.jsonl
```

## 推荐用法

- 本地开发先用默认 `mock` provider 跑通流程
- 接入真实模型时，优先使用环境变量配置密钥
- 日常交互推荐使用 `tui`
- 需要批处理、回放或自动化时使用 CLI 参数

## 故障排查

- 启动失败：先确认 Go 版本与 `go.mod` 一致
- LLM 不生效：检查 `NOX_LLM_PROVIDER`、模型名和 API Key 是否设置正确
- TUI 没有任务：可通过 `-root-summary` 提供初始任务，或用 `-graph` 导入任务图
- 需要纯本地调试：不要配置任何 Key，直接使用默认 `mock`
