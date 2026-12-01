# Takumi — AI Coding Harness (design v1.0)

> **Takumi** (Japanese: master craftsman/artisan). CLI-first AI coding harness in Go.
> Goal: like Claude Code, but better — multi-provider, local-first single binary, MCP-extensible.
> Status: FINAL — informed by opencode, Codex CLI, goose, aider, Cline, REA research (see docs/research-*.md).

## Non-goals (v1)

- IDE extension, desktop app, cloud service. CLI + TUI only.
- Full OS sandboxing (Landlock/seccomp) — stretch goal; v1 = approval policies + git checkpoints.

## Architecture

```
cmd/takumi/            CLI entry: `takumi` (TUI), `takumi run`, `takumi exec`
internal/
  core/                Headless agent engine (Codex-style Op/Event separation)
    session.go         Session state, message history, compaction
    loop.go            ReAct turn loop: stream → tool calls → dispatch → repeat
    events.go          Typed event bus (UI-agnostic)
  tools/               Tool registry + native tools + MCP client
    registry.go        Tool definitions (JSON schema), dispatch, parallel exec
    read.go write.go edit.go   (edit = apply_patch semantics, from Codex)
    bash.go grep.go glob.go webfetch.go
    mcp/               MCP client (stdio/SSE) — REA plugs in here
  providers/           LLM provider abstraction (Goose-style)
    provider.go        Interface: Stream(model, system, messages, tools) -> events
    anthropic.go openai.go google.go   (+ OpenAI-compat: OpenRouter, DeepSeek, Ollama)
    roles.go           Model roles: planner (cheap/fast) vs coder (strong)
  policy/              Approval engine (Codex execpolicy + Goose sticky perms)
    rules.go           allow / prompt / deny per tool + command patterns
    store.go           Sticky "always allow" memory per tool/principal
  safety/
    checkpoint.go      Git shadow-commit before each mutation (Cline-style undo)
  context/
    repomap.go         Cheap whole-repo map (file tree + symbol index, aider-style)
    compact.go         Summarize history when context fills
  tui/                 bubbletea TUI: chat, tool rendering, diffs, approval dialogs
  recipes/             Shareable YAML workflows (Goose-style)
  config/              ~/.takumi/config.yaml — providers, API keys, modes, rules
```

## Agent loop (ReAct)

1. Build request: system prompt + repo map + conversation + tool schemas
2. Stream provider response; accumulate text + tool calls
3. Dispatch tool calls (parallel where dependency-free)
4. Each mutating tool → policy check (allow/prompt/deny) → git checkpoint → execute
5. Feed results back; repeat until final answer, user interrupt, or max turns
6. Subagents: spawn child with fresh context, returns summary only (boomerang, depth-1 guard)

## Tool catalog (native v1)

| Tool | Purpose |
|---|---|
| read | Read file (with line ranges) |
| write | Create/overwrite file |
| edit | Structured patch edit (apply_patch semantics: atomic, verifiable) |
| bash | Run shell command (policy-gated) |
| grep | Regex search across files |
| glob | File pattern matching |
| webfetch | Fetch URL → markdown |

MCP tools appear alongside native tools, namespaced by server (e.g. `rea_analyze_binary`).

## Permissions

- Modes: `auto` (rules decide), `approve` (prompt on every mutation), `plan` (read-only research)
- Rule engine: per-tool + per-command-pattern → allow/prompt/deny (declarative, Codex execpolicy-style)
- Sticky memory: "always allow `go test ./...`" persists (Goose-style)
- Headless `run` mode refuses `approve` (fail-closed, Goose-style)

## Providers

- Anthropic (native), OpenAI (native, Responses-style), Google (native)
- OpenAI-compatible base: OpenRouter, DeepSeek, Ollama (local), LM Studio
- API keys via env / config; no account, no login wall
- Roles: `planner` (fast/cheap), `coder` (strong), `reviewer` (for Guardian-style LLM approval review — v2)

## TUI (bubbletea)

- Streaming chat, syntax-highlighted diffs, per-action approval cards
- Slash commands: `/add`, `/mode`, `/model`, `/checkpoint`, `/undo`, `/recipe`
- Interrupt mid-turn (Esc), steer turn, compact history

## "Better than Claude Code" — concrete differentiators

1. **Provider freedom** — not locked to one vendor; local models via Ollama
2. **Instant startup** — single static Go binary, no Node runtime
3. **MCP-everything** — REA and 70+ MCP servers plug in as tools
4. **Undo anything** — git checkpoint before every mutation
5. **Model roles** — cheap planner + strong coder = lower cost, same quality
6. **Recipes** — shareable YAML workflows for repeatable tasks
7. **Local-first** — no account, keys stay on machine

## Build order

1. config + provider (Anthropic + OpenAI-compat) with streaming — DONE
2. tool registry + native tools (read/write/edit/bash/grep/glob) — DONE
3. agent loop (headless `takumi run "task"`) — DONE
4. policy engine + approval dialog — DONE
5. TUI (`takumi` interactive) — DONE
6. MCP client, subagents, recipes, repomap — ROADMAP

## Research notes folded in (opencode v2)

- **Inbox pattern**: opencode steers (interrupts at step boundary) vs queues input. Takumi v1: Ctrl+C cancels the turn; steering is roadmap.
- **Permission rulesets** (`allow|ask|deny`): Takumi's policy engine mirrors this with modes + dangerous-command screening + sticky memory.
- **Tool shape** (description + input/output schema + execute): Takumi's `Tool` interface matches; opencode's output/content/metadata split is roadmap.
- **Declines tunnel as typed defects** (ported 2026-10-15, from the deep trace): opencode raises permission declines via `Effect.die(DeclinedError)` so no tool wrapper can convert "user said no" into model-visible text; recovered at one choke point. Takumi: `policy.DeclinedError` returned from `execTool`, caught once in `Agent.Run`, which aborts remaining tool calls and emits `EventDeclined`. The model never sees a "denied" string it could argue with.
- **Retry with backoff on transient failures** (ported 2026-10-15): providers mark `StreamEvent.Retryable` (network errors, HTTP 429/5xx; never 401/400). `Agent.streamTurn` retries the same request with 2s/4s/8s backoff. Because the assistant message is only appended after a turn completes, the transcript stays clean across retries — no half-turn repair needed (opencode needs its Retry/Continue split only because it publishes message IDs incrementally).
- **Durable sessions** (SQLite): roadmap — Takumi v1 keeps history in memory per run.
- **Compaction**: roadmap — Takumi v1 relies on the turn budget.
- **Client-server split**: opencode runs a local server + thin TUI. Takumi v1 is in-process (simpler, faster startup); the `core.Event` bus already decouples engine from UI, so a server split stays possible.

## Research notes folded in (Claude Code v2.1.300 — RE'd 2026-10-15)

Full trace: `docs/research-claude-code.md` (static analysis of the shipped Bun binary).

- **Dangerous-rm guard** (ported): `hasCatastrophicRmTarget` analyzes whether an `rm -rf` target is unresolvable — `/`, `/*`, `~`, `$HOME`, or a bare `$VAR`/`${VAR}` that could be empty and collapse to `rm -rf /`. Only `rm` in command position counts (`echo rm -rf /` is not a removal). Catastrophic targets are a hard Deny with anti-circumvention coaching: "The command was NOT run. Do not work around this check by splitting, scripting, quoting differently, or re-issuing the removal through another tool or shell."
- **Deny vs decline split** (ported): policy hard-denies (catastrophic rm, plan-mode violations) are MODEL-VISIBLE with coaching so the model adapts; user declines of Prompt verdicts stay silent typed `DeclinedError`s (opencode pattern). Best of both.
- **Prompt-fatigue protection** (ported): `Policy.RecordPromptOutcome` counts consecutive unanswered/declined prompts per action; after 3, the verdict auto-upgrades to Deny. Approval resets the counter.
- **Overly-broad allow stripping** (ported): `RememberSticky` refuses to persist broad allows (`bash:*`, `*`); `Check` re-strips any broad allow found in the sticky map every session.
- **Tool metadata flags** (ported): every `Tool` now carries `IsReadOnly()` / `IsConcurrencySafe()` (Claude Code keys its permission system and parallel scheduler off these). Foundation for future parallel dispatch.
- **System prompt cache split** (ported): `ChatRequest` carries static `System` + dynamic `SystemDynamic` (workdir, platform, date). The Anthropic provider sends them as separate blocks with `cache_control: ephemeral` on the static prefix — cross-session cache hits on the static part.
- **Roadmap from the trace**: 5 compaction strategies with verbatim security preservation; subagent depth cap + model inheritance discipline; classifier-approvable permission checks; hooks system (33 hooks); auto rule proposals with execution-vector-aware validation.

## Research notes folded in (Codex CLI — RE'd 2026-10-15)

Full trace: `docs/research-codex-deepdive.md` (Rust source, `openai/codex`).

- **RwLock parallel gate** (ported): one `sync.RWMutex` is the entire scheduler — concurrency-safe tools take `RLock` (run in parallel), mutating tools take `Lock` (serialize). Results collect in call order. The `IsReadOnly`/`IsConcurrencySafe` flags ported from Claude Code now drive real parallel dispatch.
- **Batch decline** (ported): a decline cancels the remaining in-flight tools via context cancellation — one "no" aborts the whole batch, and no further tool messages are appended.
- **Serialized approvals** (ported): `approveMu` ensures parallel tools never show two approval dialogs at once.
- **Canonicalized approval keys** (ported): `normalizeCmd` unwraps shell wrappers — `bash -lc "ls"`, `/bin/bash -lc "ls"`, `sh -c "go build"` all normalize to the inner command, so sticky allows can't be bypassed with a wrapper.
- **Roadmap from the trace**: approval derived from sandbox policy (allow-rules can't escalate sandbox); mandatory heuristics fallback in policy; async background compaction with world-state kept verbatim; persistent PTY shell sessions.

## Backend hardening (ported 2026-10-15)

- **Retry with retry-after + jitter** (Claude Code SDK): honors `retry-after` / `retry-after-ms` headers (capped at 60s), exponential backoff with full jitter.
- **Hooks system** (Claude Code): `PreToolUse` / `PostToolUse` / `PostToolUseFailure` shell hooks via config. JSON in/out, `{"decision":"block"}` blocks, errors fail closed.
- **On-demand tool discovery** (Antigravity): `tool_search` — only bootstrap tools (tool_search, read, grep, glob) ship in the prompt; write/edit/bash/MCP tools are discovered lazily.
- **Per-dimension budgets** (Antigravity): max turns, max tool calls, max tokens each enforced separately.
- **MCP client**: any MCP server (REA, chrome-devtools, etc.) plugs in as `mcp__<server>__<tool>`.
