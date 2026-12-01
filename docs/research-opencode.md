# Research: sst/opencode v2 (recovered agent report, 2026-10-15)

All four research tracks are complete and I've done extensive first-hand verification of the codebase. Here is the synthesized report.

---

# sst/opencode — Architecture Research Report

**Version studied:** 2.0.29 · **Source:** shallow clone at `/tmp/opencode-research` · **Stack:** TypeScript monorepo (turbo + bun), built on the **Effect** library for typed functional effects.

## 0. Big picture

opencode v2 is **not** a single-process CLI. It's a **client–server system that happens to run locally**:

```
┌─────────────┐   HTTP + SSE    ┌──────────────────┐
│  TUI (Solid) │◄──────────────►│  Server (Effect   │
│  packages/tui│   generated     │  HttpApi + SSE    │
└─────────────┘   TS client     │  packages/server  │
                                └────────┬─────────┘
                                         │ in-process
                                ┌────────▼─────────┐
                                │  Core (agent)    │
                                │  packages/core   │
                                │  SQLite/drizzle  │
                                └──────────────────┘
```

- **Layering rule** (from `AGENTS.md`): Schema → Core/Protocol → Server → Client/SDK. Client runtime may depend on Schema and Protocol but never Core or Server.
- **Core** (`packages/core/src`) owns agent execution, tools, sessions, providers, plugins — all as Effect services with SQLite (drizzle) persistence.
- **Server** (`packages/server/src`) exposes an OpenAPI-defined HTTP API (`packages/protocol/openapi.json`, generated client in `packages/client`) plus an SSE event feed.
- **TUI** (`packages/tui`) is a SolidJS app on **OpenTUI** (not Ink/React) that talks to the server through the generated client.
- `opencode service start/status` (`packages/cli/src/commands/handlers/service/`) manages the elected background server; the TUI attaches to it.
- Authoritative design docs live in `specs/v2/`: `session.md`, `tools.md`, `event-stream-architecture.md`, `provider-policy.md`, `catalog-config-plugin-lifecycle.md`.

## 1. Overall architecture — how the agent loop works

**Key files:** `packages/core/src/agent.ts`, `session/prompt.ts`, `session/system-prompt.ts`, `session/run-coordinator.ts`, `session/runner/{llm,step,model,retry,max-steps,to-llm-message}.ts`, `session/inbox.ts`, `session/compaction.ts`, `session/context.ts`, `session/message.ts`, `session/store.ts`, `session/subagent-job.ts`, `session/subagent-completion.ts`, `specs/v2/session.md`

**One turn, end to end:**
1. **Admission (inbox pattern).** `Session.prompt()` does *not* run the model. It publishes a durable `session.inbox.enqueued` event; a projector inserts a row into `session_inbox`. Input is either **steered** (interrupts at the next safe step boundary, delivered in enqueue order) or **queued** (waits for idle). Compaction/move use the same inbox as control items. Prompting with `resume:false` records input without waking execution.
2. **Execution ownership.** `SessionExecution` is process-global, keyed by session ID. `SessionRunCoordinator` (`session/run-coordinator.ts`) coalesces repeated wakes into one drain, runs different sessions concurrently, and handles interruption. On drain start it commits a **write-ahead claim**; success/failure/interruption releases it, unclean death preserves it — on restart, claimed sessions are resumed with a durable continuation instruction (bounded recovery attempts).
3. **Steps and physical attempts.** The runner (`session/runner/`) reloads session history, resolves agent+model, prepares instructions, materializes tools — then runs a **Step**. One step may take several *physical attempts* (generic retry, continuation-state rejection, incomplete-stream continuation, overflow-triggered compaction). Outcomes are a tagged enum in `runner/step.ts`: `Completed | Retry | Continue | RecoverFull | Compacted | OutputLimit`.
4. **Streaming + concurrent tools.** `runner/llm.ts` streams via `LLMClient`; `runner/step.ts` spawns each tool call as an **Effect fiber** (`toolRuns`), so independent calls run concurrently while terminal outcome publication stays serialized. Every local tool call is **durable before side effects begin**; interruption = `Fiber.interruptAll`. Tool calls belong to their assistant message (`assistantMessageID` carried on durable events).
5. **Retry is narrow and observable.** Initial request + max 4 retries, jittered exponential backoff (longer if the provider says so), only for rate-limits, provider-internal failures, unsent/unknown-delivery transport failures, and incomplete streams. Retries before durable output keep the same step number/assistant message ID.
6. **System prompt assembly.** Base prompt in `session/runner/prompt/system.txt` ("You are an AI agent running in OpenCode…", harness rules, `[escaped: system-reminder]` blocks) + `OPENCODE_TOOL_GUIDANCE` + **instruction deltas**: instructions are content-addressed values (SHA-256), combined per-step from built-ins, ambient discovery, selected-agent skill guidance, references, MCP guidance, and API-managed entries. An instruction *epoch* spans compactions.
7. **Context management / compaction.** Before each step, the runner estimates the full model-visible request against the model's context window + reserved output headroom. On overflow it stores a structured rolling summary + bounded recent context (`session/compaction.ts`, `buildPrompt`, `estimateContext`). `session/context.ts` tracks token usage.

**Subagents:** the `subagent` built-in tool (`tool/plugin/subagent.ts`) spawns a real background session (`session/subagent-job.ts`, `session/subagent-completion.ts`); the parent is told the child sessionID and explicitly instructed *not* to poll — completion is delivered automatically. A `sessionID` param continues a previous subagent conversation.

## 2. Tool system

**Key files:** `packages/core/src/tool.ts`, `tool/runtime.ts`, `tool/mcp.ts`, `tool/plugin/` (15 built-ins), `tool-output.ts`, `permission.ts`, `permission/{saved,sql}.ts`, `plugin/hooks.ts`, `specs/v2/tools.md`

**Built-in tools** (`packages/core/src/tool/plugin/`): `read`, `write`, `edit`, `patch`, `glob`, `grep`, `shell`, `webfetch`, `websearch`, `subagent`, `skill`, `question`, `file-diff`, `mcp-resource`, `opencode`. Registered as internal plugins.

**Definition shape** (`Tool.make`, per `specs/v2/tools.md`):
```ts
const read = Tool.make({
  description: "Read a file",
  input: Schema.Struct({ path: Schema.String }),   // Standard Schema V1
  output: Schema.Struct({ content: Schema.String }),
  execute: ({ path }, context) => /* Effect */,
})
```
- One tool response carries **three values**: `output` (schema-validated machine value for "Code Mode"), `content` (model-facing, stored durably), `metadata` (compact JSON for tool-specific UI). Tools without `output` return only model-visible content.
- Every call gets a concrete `Tool.Context`: `{ sessionID, agent, messageID, callID, progress }` — durable identity; the runner supplies it, the registry never infers it.
- Input/output codecs are self-contained; dependencies are captured at construction.

**Registration & execution:**
- `Tool.Service` (`tool.ts`) holds a registry: `Map<name, Tool.Info>`, namespaces, `Editor` interface (`list/get/namespace/add/update/remove`) that plugins can transform.
- `snapshot(permissions?)` materializes the model-facing `ToolDefinition[]` list plus an `execute()` closure bound to session/agent/message context.
- Execution order per call: permission evaluation → `tool.execute.before` hooks (the **only** hook that can fail — a `Tool.Error` rejects the call pre-run) → run → `tool.execute.after` hooks → output normalization (images resized/omitted with notes, truncation via `ToolOutput.Service`).

**Permissions:** rule-based, not boolean. `Permission.Ruleset` = list of `{ action, resource, effect: allow|ask|deny }` (`permission.ts`, `evaluate()`). Effects: `ask` prompts the user through the TUI and waits; `deny` fails with `Tool.Error`; feedback on deny is returned to the model. Rules merge across scopes; a missing agent permission defaults to deny-all.

**MCP:** `tool/mcp.ts` + `mcp/{client,stdio,oauth}.ts` bridge MCP servers into the same tool shape (dynamic JSON-Schema tools); namespaced per server.

## 3. Model provider abstraction

**Key files:** `packages/core/src/provider.ts`, `model.ts`, `model-resolver.ts`, `models-dev.ts`, `models-dev/snapshot.txt`, `aisdk.ts`, `aisdk-native.ts`, `credential.ts`, `credential/sql.ts`, `oauth/page.ts`, `packages/ai/src/providers/*`, `specs/v2/provider-policy.md`

- **Providers are npm packages**, lazily imported: `@opencode/ai/providers/<name>` — ~50 built-ins found in `provider.ts`: `anthropic`, `openai`, `openai/chat`, `openai/responses`, `google`, `google-vertex/*` (chat/gemini/messages/mistral/responses/interactions), `azure/*`, `amazon-bedrock/*`, `deepseek`, `groq`, `mistral`, `xai`, `openrouter`, `togetherai`, `fireworks`, `cerebras`, `alibaba/*`, `moonshot/*`, `minimax/*`, `meta/*`, `cohere/*`, `zai/*`, `venice`, `baseten`, `deepinfra`, `digitalocean`, `vercel-ai-gateway`, `cloudflare-ai-gateway`, `cloudflare-workers-ai`, plus `openai-compatible` / `anthropic-compatible` catch-alls. Protocol variants (chat vs messages vs responses vs interactions) are separate modules — the abstraction handles per-provider API shapes, not just keys.
- **BYO provider:** any npm package implementing `ProviderPackageDefinition` (`@opencode/ai/provider-package.ts`) can be registered; `aisdk:` prefix lets you point at any Vercel AI SDK provider package by name.
- **Model catalog:** `models-dev.ts` fetches from the **models.dev** API (capabilities: context limits, tool calling, reasoning, modalities, cost tiers) with a **bundled `snapshot.txt` fallback**, cached in KV. `model-resolver.ts` maps `provider/model` IDs to resolved model + provider pairs.
- **Auth:** API keys via env vars, stored credentials in SQLite (`credential/sql.ts`, value types: OAuth/Key/External), and OAuth flows (`oauth/page.ts`). Credentials are per-integration with activate/select semantics.
- **Policy separate from config** (`specs/v2/provider-policy.md`): `providers` describes endpoints/options; `experimental.policies` (allow/deny with wildcard matching, last-match-wins) decides whether `provider.use`, `tool.use`, or `integration.use` is *permitted*. A provider can be fully configured yet policy-denied. User policy overrides repo policy.
- **Request path:** `LLMClient` (`packages/ai/src/llm.ts`, `ai-client.ts`) streams via Effect; provider packages translate to/from a normalized `LLMEvent` stream; tool-call parsing is provider-aware.

## 4. TUI

**Key files:** `packages/tui/package.json`, `src/app.tsx`, `src/index.tsx`, `src/component/` (30+ dialogs), `src/prompt/`, `src/ui/`, `src/context/`, `src/routes/`; server side: `packages/server/src/{routes,api,event-feed,handlers}.ts`

- **Framework: OpenTUI + SolidJS** (`@opentui/core`, `@opentui/solid`, `solid-js`) — *not* Ink/React. Fine-grained reactivity, GPU-accelerated terminal rendering.
- **It is a thin client.** All agent state lives server-side; the TUI calls the HTTP API through the **generated** `@opencode/client` (from `packages/protocol/openapi.json`; `AGENTS.md` forbids hand-editing generated files) and subscribes to the **SSE event feed** (`server/src/event-feed.ts`, `data: {...}\n\n` framing).
- **Event fan-out design** (`specs/v2/event-stream-architecture.md`): one server-scoped encoded feed, SSE frame encoded **once**, then non-blocking-offered to per-connection bounded queues (4,096 frames). A slow client overflows *only its own* queue (`SubscriberOverflowError`) without blocking publication or healthy clients. Core owns event meaning/persistence; server owns wire encoding/delivery.
- **UX patterns worth stealing:**
  - `src/prompt/`: `@`-mentions with directory completion + frecency (`mention.ts`, `directory-completion.ts`, `frecency.tsx`), prompt history, attachments, stash.
  - `src/component/dialog-*.tsx`: model picker, agent picker, MCP manager, session list/rename/open, skill browser, theme list, permission prompts, config editor, plan/approval dialogs, command palette.
  - `src/ui/`: toast system, spinners, pane resizing, dialogs, theme tokens chosen by **semantic role** (per `AGENTS.md` — never raw colors).
  - `session-tabs`: multiple concurrent sessions in one TUI; `useConnected`/`Reconnecting`: resilient to server restarts.
  - Permission prompts are server-driven (`PermissionProvider` context) — the TUI renders what the core asks.
- **CLI** (`packages/cli/src`): `opencode` binary; commands include `run` (headless/non-interactive), `auth`, `service start|restart|status`, plus `acp` (Agent Client Protocol) support.

## 5. Configuration system

**Key files:** `packages/core/src/config.ts`, `config/{discovery,normalize,variable,watch,markdown}.ts`, `config/plugin/*.ts`

- **Files:** `opencode.json` / `opencode.jsonc`. **Discovery precedence** (`config/discovery.ts`): system dir (`/etc/opencode`, `/Library/Application Support/opencode`, `%ProgramData%`) → macOS MDM managed preferences → global (`~/.config/opencode`) → explicit `--config` → project walk-up (checks `.opencode/`, and notably also `.claude/` and `.agents/` — **cross-harness compat**).
- **Sections** (per `config/plugin/`): `agent`, `command`, `compaction`, `formatter`, `image`, `instruction`, `mcp`, `permission`, `policy`, `provider`, `reference`, `shell`, `skill`, `skill-file`, `snapshot`, `tool-output`, `websearch`, `worktree`.
- **Features:** `${...}` env-variable interpolation (`variable.ts`), file watching with live reload (`watch.ts`), normalization/validation via Effect Schema (`normalize.ts`), markdown config support.
- **Instructions:** `AGENTS.md`-style files discovered ambiently (`instruction-discovery.ts`, `instructions/`), plus per-agent skill guidance — all folded into the instruction-delta system (§1).

## 6. Standout design decisions worth stealing

1. **Event-sourced sessions.** Every state change is a durable event in SQLite; projections rebuild views. Crash recovery, session resume/transfer, and fork/revert fall out naturally. (`session/`, `database/`, `specs/v2/session.md`)
2. **Inbox admission pattern.** Prompt → durable inbox row → steer/queue delivery semantics. Interrupts, queued follow-ups, compaction and move controls all ride the same mechanism — no special cases.
3. **Process-local execution with write-ahead claims.** `SessionRunCoordinator`: concurrent sessions, coalesced wakes, crash-safe claims, bounded recovery. Lets the TUI die/restart without losing agent work.
4. **Five-domain plugin hook system** (`plugin/hooks.ts`, `packages/plugin/src/effect/`): `tool` (execute.before — can veto; execute.after), `session` (prompt, context, compaction, generate, title, model.request, http.request/response, ws.*, retry), `permission` (evaluate), `shell`, `aisdk`. Plugins get a `ToolEditor` to add/update/remove tools at runtime. Only `tool.execute.before` may fail — a deliberate, documented constraint.
5. **Three-value tool results** (machine `output` / model `content` / UI `metadata`) — separates what the next tool needs from what the model reads from what the TUI renders.
6. **Subagents as first-class tool** with session IDs, background execution, no-poll completion delivery, and continuable conversations.
7. **`question` tool** — the agent can ask the *user* structured questions mid-run (options, multi-select, recommended default), rendered natively by the TUI.
8. **Skills** (`skill/`, `skill/discovery.ts`): directory-discovered Markdown skill packs injected as `<skill_content>` blocks with file listings; permission-gated per skill ID.
9. **codemode catalog** (`codemode/catalog.ts`): a compact inventory of the tool surface (namespaces, signatures, counts) — a cheaper way to inform the model about available tools than full schemas.
10. **Provider policy vs provider config** separation (§3) — config describes, policy permits; wildcard, ordered, overridable.
11. **Server-owned SSE fan-out** with per-connection lag budgets (§4) — correct multi-client behavior without N× encoding cost.
12. **Cross-harness config compat** — reads `.claude/` and `.agents/` dirs; lowers switching cost.
13. **Credentials in SQLite** with OAuth/Key/External types and per-integration activation — no scattered env files.
14. **What they *didn't* do:** LSP integration is explicitly a TODO (`edit.ts`, `file-mutation.ts`: "TODO: Add LSP notification and diagnostics after LSP runtime exists") — diagnostics after edits come from elsewhere. Worth knowing so you don't assume it exists.

### Notable gaps / cautions for a Go port
- The whole thing leans **very** hard on Effect (typed errors, fibers, layers, schema validation). A Go port needs equivalents: structured concurrency (errgroup), code-generated API types (OpenAPI → Go client), and a schema-validation story.
- The client-server split is powerful (multi-client, crash safety) but adds real complexity: pairing/auth (`server/pairing.ts`, `server/auth.ts`), location-scoped services, event protocol versioning. A simpler v1 could run the agent loop in-process with the TUI and add the server later.
- SQLite + drizzle event store is the durability backbone — in Go, `modernc.org/sqlite` + `golang-migrate` (or `sqlc`) is the natural analogue.

**Repo left at:** `/tmp/opencode-research` (shallow clone, read-only research — no code written).