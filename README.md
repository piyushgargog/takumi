# Takumi — AI Coding Harness

**Takumi** (Japanese: master craftsman) is a CLI-first AI coding harness —
like Claude Code, but provider-free, local-first, and a single native binary.

## Project history

Takumi started as a college major project on **15 October 2026**.
The goal was to build a local-first coding agent in Go that could work with
multiple model providers from a single terminal application.

| Date | Milestone |
| --- | --- |
| 15 October 2026 | **v0.1.0** was built and tested locally on Windows. The first version brought together the Go agent loop, tool approvals, provider streaming, and an interactive terminal UI. |
| 8 November 2026 | **v0.2.0** was rebuilt for Linux, macOS, and Windows. It kept both ends of long tool output, checked and formatted Go edits before saving, and stopped after three consecutive batches of malformed tool calls. |
| 1 December 2026 | **v0.2.1** improved streaming and cancellation, kept follow-up drafts visible, made approval arguments reviewable, restored saved transcripts, and corrected first-run configuration and headless options. |

The public Git history starts with the surviving v0.2.0 source archive,
imported in December 2026. Earlier milestones are recorded here from
the project notes. The implementation details are in the design and November research notes. [Design notes](docs/DESIGN.md) · [November research notes](docs/research-rea-2026-11-08.md)

## Features

- **Multi-provider**: Anthropic, OpenAI, OpenRouter, DeepSeek, Ollama (local) — no vendor lock-in, no account wall
- **ReAct agent loop** with turn budget, streaming, and parallel-safe tool dispatch
- **Native tools**: `read`, `write`, `edit` (atomic apply_patch semantics), `bash`, `grep`, `glob`
- **Approval engine**: `auto` / `approve` / `plan` modes, dangerous-command screening (`rm -rf`, `curl|sh`, fork bombs…), interactive y/n/always/deny dialog in the TUI, fail-closed headless mode
- **Path jail**: all file tools confined to the workdir, symlink escapes blocked
- **Interactive TUI** (bubbletea): streaming chat, tool trace, slash commands, Ctrl+C interrupt, multi-turn memory
- **Headless mode**: `takumi run "task"` for scripts and CI

## Install

Build Takumi from source with Go 1.25.3 or later.

```bash
git clone https://github.com/piyushgargog/takumi.git
cd takumi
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

# 4. Use a local Ollama model, if installed
./takumi --provider ollama --model qwen3:8b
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

In Windows PowerShell, set `$env:ANTHROPIC_API_KEY` before launching
`.\takumi.exe`, or use the Ollama command above with `.\takumi.exe`.

Use `/help` for common commands and `/help all` for the full list. Use `/plan`
for read-only planning. Enter sends a task and Alt+Enter inserts a newline.
Page Up and Page Down scroll the transcript. Ctrl+C interrupts the active
turn or exits when idle. While a response is streaming, you can draft your
follow-up and send it once the status returns to Ready.

In approval prompts, choose Y to allow or A/D to remember a choice for the
tool or command in this session, then press Enter to confirm. N or Esc denies immediately.
Page Up reveals more of long arguments.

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
