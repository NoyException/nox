# nox

nox is a concurrency-native agent runtime kernel.

It manages:
- session tree and dependency DAG
- micro-agent scheduling
- action dispatch
- detached tool execution
- event sourcing and replay
- approval and permission arbitration

The main entrypoint is `cmd/noxd`.

## Requirements

- Go 1.25.x toolchain
- Windows, macOS, or Linux

## Quick Start

Run the TUI:

```powershell
go run .\cmd\noxd
```

Run the non-interactive CLI loop:

```powershell
go run .\cmd\noxd run
```

`go run .\cmd\noxd tui` remains supported as an explicit spelling of the same TUI mode. If the TUI is started without `-log`, it uses `.nox/events.jsonl` in the working directory.

## LLM Providers

Supported providers:

- `mock`
- `human`
- `openai`
- `deepseek`

### Environment Variables

OpenAI:

```powershell
$env:NOX_LLM_PROVIDER = 'openai'
$env:NOX_LLM_MODEL = 'gpt-4o-mini'
$env:NOX_OPENAI_API_KEY = 'your_api_key'
$env:NOX_OPENAI_BASE_URL = 'https://api.openai.com/v1'
```

DeepSeek:

```powershell
$env:NOX_LLM_PROVIDER = 'deepseek'
$env:NOX_LLM_MODEL = 'deepseek-chat'
$env:NOX_DEEPSEEK_API_KEY = 'your_api_key'
$env:NOX_DEEPSEEK_BASE_URL = 'https://api.deepseek.com'
```

Terminal whitelist YAML file:

```powershell
$env:NOX_TERMINAL_WHITELIST_FILE = '.\terminal-whitelist.yaml'
```

Then run:

```powershell
go run .\cmd\noxd
```

### CLI Flags

OpenAI example:

```powershell
go run .\cmd\noxd run -llm-provider openai -llm-model gpt-4o-mini -openai-key your_api_key
```

DeepSeek example:

```powershell
go run .\cmd\noxd run -llm-provider deepseek -llm-model deepseek-chat -deepseek-key your_api_key
```

## Main CLI Flags

Common `noxd run` flags:

- `-log`: path to `events.jsonl`
- `-graph`: bootstrap sessions from `.json` or `.jsonl`
- `-root-summary`: root session summary when bootstrapping an empty graph
- `-ticks`: number of runtime ticks
- `-tick-sleep`: delay between ticks
- `-timeout`: overall command timeout
- `-dump`: print current state as JSON
- `-replay`: replay an existing event log
- `-continue-log`: continue running after replay and append new events
- `-llm-provider`: `mock|human|openai|deepseek`
- `-llm-model`: model name
- `-openai-key`, `-openai-base`
- `-deepseek-key`, `-deepseek-base`
- `-terminal-whitelist-file`: YAML file containing safe `term.exec` prefixes

Example:

```powershell
go run .\cmd\noxd run -ticks 20 -tick-sleep 200ms -log .\events.jsonl
```

Example `terminal-whitelist.yaml`:

```yaml
prefixes:
  - [go, version]
  - [gofmt]
  - [go, env]
  - [git, status]
  - [git, diff]
  - [git, log]
  - [git, show]
  - [git, ls-files]
```

## TUI Commands

The TUI supports these command families:

- `help` or `?`
- `exit` or `quit`
- `SAY <message>`
- `PATCH <json>`
- `STOP [reason]`
- `INTERRUPT [reason]`
- `CHECK`
- `APPROVE [message]`
- `REJECT [message]`

Examples:

```text
SAY 1 continue from the current plan
STOP 1 wait for my next instruction
INTERRUPT 1 cancel the current step now
CHECK 1
APPROVE 1 ALL
```

## Replay

Replay an existing log:

```powershell
go run .\cmd\noxd run -replay .\events.jsonl -dump
```

Replay and continue into a new log:

```powershell
go run .\cmd\noxd run -replay .\events.jsonl -continue-log .\events-continued.jsonl
```

## Notes

- Use `mock` for local development when you do not need a real model.
- By default, `term.exec` allows a small built-in safe whitelist for read-only and version-check commands such as `go version`, `go env`, `gofmt`, `git status`, and `git diff`.
- `openai` uses the Chat Completions API at `.../chat/completions`.
- The configured OpenAI base URL should already include any required version prefix, usually `https://api.openai.com/v1`.
- Detached tools, approvals, and agent states are all recorded through the event log and can be replayed.
