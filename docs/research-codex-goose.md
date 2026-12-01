# Research: Codex CLI vs Goose architecture (agent report, 2026-10-15)

Repos: `openai/codex` (codex-rs/, 127 crates) and `block/goose` (now `aaif-goose/goose`, Linux Foundation Agentic AI Foundation). Both Rust.

## 1. Agent loop

**Codex** — `Op`/`EventMsg` protocol (`codex-rs/protocol/src/protocol.rs`, `core/src/codex_thread.rs`):
- `CodexThread` owns session; clients (TUI, IDE, exec) submit `Op`s (`StartTurn`, `Interrupt`, `SteerTurn`, `SuspendTurn`) and receive typed `EventMsg`s. Core = headless agent server; UIs are thin.
- Turn streams OpenAI Responses API (WebSocket preferred, HTTP fallback, `core/src/client.rs::stream()`), accumulates `ResponseItem::FunctionCall`, dispatches via `tools/router.rs` → `tools/orchestrator.rs` → per-tool handlers (`core/src/tools/handlers/`). Parallel tool calls (`tools/parallel.rs`), plan mode, subagents (`spawn_agent`, `core/src/thread_spawn.rs`), background terminals, mid-flight turn steering/interruption.

**Goose** — explicit state machine (`crates/goose-agent/src/machine.rs`):
- `StateMachine { steps: Vec<Step> }`, `Step::{Operation(Arc<dyn Operation>), Inference(Arc<dyn Inference>)}`; effects via `EffectHandler::apply_effects`. Trait-compositional: new capability = new `Operation`.
- Subagents via `SubagentOperation`; **recipes** (`crates/goose/src/recipe/`) = shareable YAML workflows on same machinery.

Takeaway: Codex = protocol/server-centric (IDE embedding); Goose = composable in-process state machine (extensibility).

## 2. Tool system

**Codex** — curated built-ins + MCP (`core/src/tools/`):
- Handlers: `shell`, **`apply_patch`** (structured diff editing — signature feature, `apply-patch/` crate), `update_plan`, `request_user_input`, `tool_search` (dynamic discovery), `spawn_agent`/`list_agents`, MCP tools/resources, web search. Each has `*_spec.rs` JSON schema.
- Central approval stage (`tools/approvals.rs`) + sandboxing stage (`tools/sandboxing.rs`) before execution.

**Goose** — MCP-everything (`crates/goose-mcp/`, `crates/goose-agent/src/tool.rs`):
- All capabilities are MCP tools; extensions ARE MCP servers (stdio/SSE). Built-ins: developer, computercontroller (docx/pdf/xlsx), memory, tutorial, autovisualiser.
- Native tools via `ToolProvider` trait / `ToolOperation` builder.

Takeaway: Codex = small deeply-integrated toolset + first-class patch semantics; Goose = MCP ecosystem breadth (70+ extensions), thinner native core.

## 3. Approval / permissions

**Codex** — layered, policy-driven:
- `AskForApproval::{UnlessTrusted, OnRequest (default), Granular, Never}` × `PermissionProfile::{Managed{fs,network}, Disabled, External}`.
- `safety.rs::assess_patch_safety` → `SafetyCheck::{AutoApprove, AskUser, Reject}`.
- **`execpolicy/` crate**: declarative rule engine — per-program + network rules → `Decision::{Allow, Prompt, Forbidden}`.
- **Guardian** (`core/src/guardian/`): isolated LLM reviewer (`decide_approval`, review sessions, input/request budgets) auto-adjudicating approvals.

**Goose** — user-centric, persistent:
- `Permission::{AlwaysAllow, AllowOnce, Cancel, DenyOnce, AlwaysDeny}` per principal, persisted in `ToolPermissionStore`.
- `GooseMode::{Auto, Approve, SmartApprove, Chat}`; headless refuses Approve/SmartApprove (fail-closed).
- `permission_judge.rs`: LLM judge for ambiguous cases (simpler Guardian).

Takeaway: Codex = deterministic policy engine + LLM reviewer (finer-grained); Goose = sticky per-tool permissions + mode switch (friendlier).

## 4. TUI

**Codex** — full ratatui + crossterm (`codex-rs/tui/`): `app.rs` (1300 lines) + `chatwidget/` (100+ files: diff rendering, approval dialogs, compaction UI, slash commands, clipboard, backtrack). Plus `app-server/` (multi-transport JSON protocol) for IDE/desktop embedding. Most polished terminal UI.

**Goose** — deliberately simple: `console` crate, streaming line-based output (`crates/goose-cli/src/session/`). No ratatui; rich UI lives in separate desktop app.

## 5. Provider abstraction

**Codex** — OpenAI-centric (`codex-rs/model-provider/`): Responses API wire protocol; `ProviderCapabilities`; providers: OpenAI, Azure, Bedrock, Ollama, custom OpenAI-compatible, ChatGPT OAuth. Narrow but deep.

**Goose** — broadest (`crates/goose-providers/`, trait in `goose-provider-types/src/base.rs:520`):
- `trait Provider { stream(...); complete(...) }` — 15+ providers: Anthropic, OpenAI, Google, Ollama, OpenRouter, Azure, Bedrock, Databricks, Snowflake, GitHub Copilot…
- **ACP providers** (`crates/goose/src/providers/`): drives other vendors' coding CLIs (Claude Code, Codex CLI, Gemini CLI) as backends via Agent Client Protocol, incl. OAuth subscription auth. `toolshim` for models lacking native tool-calling; canonical model registry.

Takeaway: Codex optimizes one wire protocol; Goose = universal adapter incl. meta-level reuse of competing agents.

## 6. Sandboxing

**Codex** — strongest OS-level sandboxing: Linux bubblewrap (bwrap, seccomp, Landlock, PID namespaces), macOS Seatbelt, Windows windows-sandbox-rs. Network policies per profile.

**Goose** — no OS-level sandboxing. Safety = permission prompts + modes. Biggest architectural gap vs Codex.

## Distinctive features

| | Codex | Goose |
|---|---|---|
| Signature | apply_patch; Guardian LLM reviewer; execpolicy rule engine | MCP-everything; ACP meta-providers; recipes |
| Distribution | CLI + IDE + desktop via app-server protocol | CLI + desktop + API + gateway (Telegram remote) |
| Automation | Cloud tasks | Scheduler (cron-like) + recipes |
| Auth | ChatGPT OAuth | 15+ providers + OAuth + ACP reuse |
| Context | Rollout/history persistence, remote compaction | goose-context-management crate |
| Weakness | OpenAI-centric; 127 crates | No sandboxing; thin TUI |

## Key file paths

**Codex** (`codex-rs/`): `core/src/codex_thread.rs`, `core/src/client.rs`, `core/src/tools/{router,orchestrator,approvals}.rs`, `core/src/tools/handlers/`, `core/src/safety.rs`, `core/src/guardian/`, `execpolicy/src/{policy,rule,decision}.rs`, `protocol/src/protocol.rs`, `protocol/src/models.rs`, `tui/src/app.rs` + `tui/src/chatwidget/`, `model-provider/src/`, `linux-sandbox/`, `sandboxing/`, `apply-patch/`, `app-server/`

**Goose** (`crates/`): `goose-agent/src/{machine,tool,subagent,inference}.rs`, `goose-provider-types/src/{base.rs,permission.rs,goose_mode.rs}`, `goose-providers/src/`, `goose/src/providers/{codex,claude_acp,gemini_cli,copilot_acp}.rs`, `goose/src/permission/`, `goose-mcp/src/`, `goose-cli/src/session/`, `goose/src/{recipe,scheduler,gateway}/`

## Steal-worthy ideas for our Go harness

- Codex's `Op`/`Event` core separation + `apply_patch` semantics + execpolicy-style rule engine + Guardian-type LLM reviewer
- Goose's MCP-first extensibility + ACP-style provider abstraction + sticky per-tool permissions + recipes/scheduler
- Goose proves trait-based provider + tool-provider design ports cleanly; Codex proves sandboxing (Landlock/seccomp via Go syscalls) is the differentiator for "better"
