# Takumi — AI Coding Harness

**Takumi** (Japanese: master craftsman) is a CLI-first AI coding harness —
like Claude Code, but provider-free, local-first, and a single native binary.

## Features

- **Multi-provider**: Anthropic, OpenAI, OpenRouter, DeepSeek, Ollama (local) — no vendor lock-in, no account wall
- **ReAct agent loop** with turn budget, streaming, and parallel-safe tool dispatch
- **Native tools**: `read`, `write`, `edit` (atomic apply_patch semantics), `bash`, `grep`, `glob`
- **Approval engine**: `auto` / `approve` / `plan` modes, dangerous-command screening (`rm -rf`, `curl|sh`, fork bombs…), interactive y/n/always/deny dialog in the TUI, fail-closed headless mode
- **Path jail**: all file tools confined to the workdir, symlink escapes blocked
- **Interactive TUI** (bubbletea): streaming chat, tool trace, slash commands, Ctrl+C interrupt, multi-turn memory
- **Headless mode**: `takumi run "task"` for scripts and CI

## Install

Download the binary for your platform from the release, or build from source:

```bash
# needs Go 1.21+
git clone <repo> && cd takumi
go build -o takumi ./cmd/takumi
```

## Quick start

```bash
# 1. Set your API key (or edit ~/.takumi/config.yaml)
export ANTHROPIC_API_KEY=sk-...

# 2. Interactive mode
./takumi

# 3. Headless mode
./takumi run "add input validation to the login handler" --workdir ./myproject

# 4. Read-only planning
./takumi --help
```

`~/.takumi/config.yaml` is created on first run:

```yaml
default_provider: anthropic
providers:
  - name: anthropic
    api_key: ${ANTHROPIC_API_KEY}
  - name: ollama
    base_url: http://localhost:11434/v1
mode: auto        # auto | approve | plan
max_turns: 25
```

## Commands

| Command | Description |
|---|---|
| `takumi` | Interactive TUI |
| `takumi run "task"` | Headless single-task run |
| `takumi version` | Version |

TUI slash commands: `/help`, `/clear`, `/quit`. Ctrl+C interrupts the agent.

## Architecture

```
cmd/takumi/          CLI entry
internal/
  core/              ReAct agent loop, session, events
  tools/             Tool registry + native tools (jailed to workdir)
  providers/         LLM backends (Anthropic, OpenAI-compatible)
  policy/            Approval engine (modes, dangerous-command screening)
  tui/               bubbletea interactive UI
  config/            ~/.takumi/config.yaml
docs/
  DESIGN.md          Architecture design
  PENTEST.md         Pen-test report
  research-*.md      Reference research (opencode, Codex CLI, goose, REA…)
```

## Quality

- `go test ./...` — unit tests for every package, incl. adversarial cases
- `go vet ./...` clean
- Pen-tested: approval gate, path traversal, prompt-injection hardening, key handling — see `docs/PENTEST.md`

## Roadmap

- MCP client (plug in REA and other MCP servers as tools)
- Subagents with context isolation
- Model roles (cheap planner / strong coder)
- Recipes (shareable YAML workflows)
- Repo map for whole-codebase context
