# Pi Agent Harness — Complete Functionality Inventory

**Source:** https://github.com/earendil-works/pi (MIT), cloned to /tmp/pi-re
**Purpose:** Exhaustive porting checklist for Takumi. Every feature cataloged with file:line.
**Priority marks:** [PORT:must] = core, port first · [PORT:should] = high value · [PORT:nice] = later

---

## 1. Agent Loop (packages/agent/src/agent-loop.ts, 949 lines)

The loop works in `AgentMessage` (app-level) throughout and converts to LLM `Message[]` only at the provider boundary.

### Entry points (agent-loop.ts:40-160)
- `agentLoop(prompts, context, config, signal, streamFn)` — starts a loop with new prompt messages. Returns `EventStream<AgentEvent, AgentMessage[]>`. [PORT:must]
- `agentLoopContinue(context, config, signal, streamFn)` — continues from current context without adding a message. Throws if last message role is `assistant` (can't continue from assistant). Used for retries. [PORT:must]
- `runAgentLoop` / `runAgentLoopContinue` — async variants returning `Promise<AgentMessage[]>`. [PORT:must]

### Main loop structure (agent-loop.ts:172-330) — READ EVERY LINE
```
outer while(true):
  inner while(hasMoreToolCalls || pendingMessages):
    - if lastCompletedTurn: call config.prepareNextTurn?.() → may replace context/model/thinkingLevel
    - re-poll getSteeringMessages (only if earlier poll returned nothing — avoids double-delivery in one-at-a-time mode)
    - emit turn_start
    - declareToolChanges(): diff executable tools vs transcript-declared tools → system message with toolsAdded/toolsRemoved
    - append prepared + pending (steering) messages, emit message_start/end each
    - config.prepareRequest?.() → may replace context/model/thinking for THIS request
    - streamAssistantResponse() → AssistantMessage
    - if stopReason error/aborted: finishTurn, emit turn_end + agent_end, RETURN (hard exit)
    - filter toolCall blocks from message.content
    - if stopReason == "length": FAIL ALL tool calls (truncated args unsafe — failToolCallsFromTruncatedMessage, agent-loop.ts:430-460) [PORT:must — clever safety]
    - else executeToolCalls() → toolResults pushed to context + newMessages
    - hasMoreToolCalls = !executedToolBatch.terminate
    - lastCompletedTurn = {...}; decision = config.finishTurn?.()
    - emit turn_end
    - if decision.action == "end": emit agent_end, RETURN
    - explicitContinuation = (decision.action == "continue")
    - poll getSteeringMessages; if tool calls or steering pending → explicitContinuation = false
  // agent would stop here:
  - followUpMessages = getFollowUpMessages?.(); if any → pendingMessages = them, continue outer
  - if explicitContinuation → continue outer (one context-only turn)
  - else break → emit agent_end
```

Key design facts:
- **Steering**: `getSteeringMessages()` lets the user inject messages mid-run (typed while agent works). Two modes: "all" or "one-at-a-time" (settings.steeringMode). [PORT:should]
- **Follow-ups**: `getFollowUpMessages()` runs after the agent would stop — queued messages get processed. [PORT:should]
- **finishTurn hook**: per-turn callback returning `{action:"continue"|"end"}` — extensions can force extra turns or early exit. [PORT:should]
- **prepareRequest / prepareNextTurn**: replace context/model/thinkingLevel before any provider request. Used by compaction, model switching. [PORT:should]
- **Truncation safety**: `stopReason == "length"` → all tool calls failed with "re-issue with complete arguments" instead of executing potentially-borked args. [PORT:must]

### Streaming (agent-loop.ts:362-428)
- `streamAssistantResponse()`: applies `config.transformContext` (AgentMessage→AgentMessage, e.g. pruning), then `config.convertToLlm` (AgentMessage→LLM Message), then `normalizeContext`.
- API key resolved per-call via `config.getApiKey(provider)` — supports expiring OAuth tokens. Falls back to `config.apiKey`. [PORT:should]
- Streams `AssistantMessageEvent`s: start/text_start/text_delta/text_end/thinking_*/toolcall_*/done/error.
- Partial message is pushed into `context.messages` at "start" and mutated in place on deltas; emits `message_start` once, `message_update` per delta, `message_end` at done. Final message replaces partial. [PORT:must]
- `StreamFn` contract (types.ts:24): must NEVER throw/reject — failures encoded as AssistantMessage with stopReason "error"/"aborted". [PORT:must]

### Tool execution (agent-loop.ts:466-780)
- `executeToolCalls`: if `config.toolExecution == "sequential"` OR any tool has `executionMode == "sequential"` → sequential; else parallel. [PORT:must — we have this]
- **Sequential** (agent-loop.ts:531-580): prepare → execute → finalize per call, in order. Checks `signal.aborted` between calls.
- **Parallel** (agent-loop.ts:582-640): prepare ALL sequentially first (validation + beforeToolCall hooks run in order), then execute concurrently via `Promise.all`, preserving source order in results. `tool_execution_end` emitted in completion order; tool-result messages emitted later in assistant source order. [PORT:must]
- **Pipeline per call**: `prepareToolCall` → `executePreparedToolCall` → `finalizeExecutedToolCall`:
  1. Find tool by name; missing → immediate error result (no throw).
  2. `tool.prepareArguments(args)` — compatibility shim before validation. [PORT:nice]
  3. `validateToolArguments(tool, call)` — TypeBox schema validation. [PORT:must]
  4. `config.beforeToolCall({assistantMessage, toolCall, args, context})` → `{block, reason, terminate}` — blocks become error tool results. [PORT:must — this is the permission hook]
  5. `tool.execute(id, args, signal, onUpdate)` — onUpdate streams partial results via `tool_execution_update` events. Calls after settle are ignored. [PORT:should — streaming tool output]
  6. `config.afterToolCall({...})` → can override content/details/isError/usage/terminate field-by-field (no deep merge). [PORT:should]
  7. Thrown errors → `createErrorToolResult(message)`, isError=true. Never rejects. [PORT:must]
- `runToolCall()` (agent-loop.ts:790-810): public single-call runner through the same pipeline — used by tools that call other tools (codemode) so hooks apply. [PORT:should]
- **Terminate hint**: `result.terminate=true` on a tool result; batch terminates only if ALL results set it. [PORT:nice]
- `replay: "never"|"safe"` on tools — recovery policy for durable replays. [PORT:nice]

### Tool state declaration (transcript.ts:58-168)
- Tools live in the TRANSCRIPT as system messages with `toolsAdded`/`toolsRemoved`. `getCurrentTools()` replays them. [PORT:should — elegant]
- `declareToolChanges()` (agent-loop.ts:332-360): before each request, diff `context.tools` (executable) vs transcript-declared → emit delta as system message. Changed definition = removal + addition. `declarationsEqual` via JSON round-trip (drops TypeBox symbols). [PORT:should]
- `collapseSystemMessages()`: for APIs without mid-conversation system messages, replay into one leading system message. [PORT:should]

---

## 2. Tool System — Complete Catalog

### Core tools (packages/coding-agent/src/core/tools/)

| Tool | File | Params | Notes | Priority |
|---|---|---|---|---|
| `read` | read.ts:94 | path, offset?, limit? | Images (jpg/png/gif/webp/bmp) sent as attachments. Truncated to N lines/KB; offset/limit paging. | [PORT:must] |
| `write` | write.ts:50 | path, content | — | [PORT:must] |
| `edit` | edit.ts:149 | path, edits[] (oldText/newText) | Multi-edit in one call | [PORT:must] |
| `bash` | bash.ts:418 | command, timeout? | Output schema: {output, truncated, full_output_path, exit_code, wall_time_seconds}. Truncated output saved to temp file. Also `powershell` variant (powershell.ts:40) | [PORT:must] |
| `grep` | grep.ts:76 | pattern, path?, glob?, ignoreCase?, literal?, context?, limit? | Respects .gitignore, line truncation | [PORT:must] |
| `find` | find.ts:76 | pattern, path?, limit? | Glob file search, .gitignore-aware | [PORT:must] |
| `ls` | ls.ts:60 | path?, limit? | Sorted, dirs get `/` suffix, includes dotfiles | [PORT:should] |

Tool interface (agent/types.ts:440-490): `name, label, description, parameters (TypeBox), prepareArguments?, outputSchema?, execute(id, params, signal, onUpdate), replay?, executionMode?`. Tool results: `{content: (Text|Image)[], details, structuredContent?, usage?, isError?, terminate?}`. [PORT:must]

### Extension tools
- **tool-search** (extensions/tool-search/tool.ts:217): BM25-ranked on-demand tool discovery — `createToolSearchToolDefinition`. Tokenizer + Bm25Ranker in-file (tool.ts:72-168). [PORT:must — we have a basic version; Pi's has real BM25 ranking]
- **codemode** (extensions/codemode/): model writes JS run in QuickJS sandbox; globals: `tools.*`, `text()`, `image()`, `console`, `store()/load()` (cross-call KV), `ALL_TOOLS`, `searchTools()`, `describeTool()`, `describeNamespace()`, `models` (classifiers, image gen). No Node APIs/fs/network/timers. [PORT:should — big differentiator]
- **MCP** (extensions/mcp/): `McpServerConnection` (runtime.ts:139), tools/resources/prompts, OAuth support (oauth.ts), per-server config. Tool naming via namespaces. [PORT:must — we have basic MCP; Pi has OAuth + resources + prompts]

### Clever tool patterns
- `outputSchema` + `structuredContent`: machine-readable result separate from model-facing `content`. [PORT:should]
- Partial-result streaming via `onUpdate` callback during `execute()`. [PORT:should]
- `file-mutation-queue.ts`: serializes file mutations (prevents edit/write races). [PORT:should]
- `truncate.ts` + `output-accumulator.ts`: uniform truncation with temp-file spillover. [PORT:should]

---

## 3. State Management & Sessions

### SessionManager (packages/coding-agent/src/core/session-manager.ts, 2013 lines)
- **JSONL append-only log**: header + entries, one JSON object per line. File: `{timestamp}_{sessionId}.jsonl`. [PORT:must]
- Entry types (session-manager.ts:57-183): `message` (AgentMessage), `thinking_level_change`, `model_change`, `usage`, `compaction` (summary + firstKeptEntryId + tokensBefore + systemMessage at boundary), `branch_summary`, `custom` (extension state, NOT in LLM context), `custom_message` (extension-injected, IS in context), `label`, `session_info` (display name), `context_edit`. [PORT:must]
- **Branching**: entries form a tree via `parentId`; `SessionTreeNode`; fork/clone from any user message. `/tree` navigates branches. [PORT:should]
- `sessionEntryToContextMessages()` (session-manager.ts:439): rebuilds LLM context from entries — skips pre-compaction entries (uses compaction summary instead). [PORT:must]
- Versioned (CURRENT_SESSION_VERSION = 3) with migrations (migrations.ts). [PORT:nice]
- Session IDs: `createSessionId()` (ids.ts). [PORT:must]

### Compaction (packages/coding-agent/src/core/compaction/)
- Trigger: `shouldCompact(contextTokens, contextWindow, settings)` — true when `contextTokens > contextWindow - reserveTokens` (default reserveTokens=16384, keepRecentTokens=20000). [PORT:must]
- `findCutPoint()`: walks entries back keeping ~keepRecentTokens, cuts at turn boundary. [PORT:must]
- Summarization via LLM; failure → `getSummarizationFailure()`. [PORT:must]
- Extension hooks: `session_before_compact` (can cancel), `session_compact`, `session_compact_failed`. [PORT:should]
- Per-model overrides: `compaction.modelOverrides` keyed by provider/model. [PORT:nice]

### Durable package (packages/durable)
- Durable conversation/task/document runtime — replay-safe execution with `replay:"safe"` tools. [PORT:nice]

---

## 4. Streaming & Rendering

- Provider streams normalized to `AssistantMessageEvent` (packages/ai): text/thinking/toolcall deltas → partial AssistantMessage mutated in place. [PORT:must]
- TUI subscribes to agent `AgentEvent`s: agent_start/end, turn_start/end, message_start/update/end, tool_execution_start/update/end. [PORT:must — we have this pattern]

---

## 5. TUI (packages/tui) — Differential Rendering

### Core (tui.ts, 1517 lines)
- `Component` interface: `render(width): string[]` + input/mouse handlers. Container composes children. [PORT:nice]
- `TuiBase`: render throttling (MIN_RENDER_INTERVAL_MS = 16), overlay stack for modals, focus management, terminal color-scheme detection (OSC queries), kitty/iterm2 image support. [PORT:nice]
- **Differential render** (tui-main-screen.ts:247): renders all components to lines, diffs vs `previousLines`, only writes changed line ranges via cursor movement. Full redraw on: first render, width change, height change (except Termux), clearOnShrink. [PORT:should — big perf win vs full re-render]
- `BoundedTerminalWriter`: 1 MiB chunked writes, surrogate-pair safe. [PORT:nice]
- Synchronized output (`\x1b[?2026h/l`) wraps each render — no tearing. [PORT:should]
- Fake cursors resolved before compositing; overlays composited into lines pre-diff. [PORT:nice]
- Mouse support: press/release/move/drag/click/wheel with coordinate dispatch. [PORT:nice]

### Components (tui/src/components/)
box, h-stack, editor (multiline input with undo-stack, kill-ring, word-navigation), input, loader/cancellable-loader, image, alt-screen-flash. [PORT:nice]

### Interactive mode features (coding-agent/src/modes/interactive/)
- **Autocomplete**: fuzzy matching for slash commands, files, etc. (tui/src/autocomplete.ts, fuzzy.ts). [PORT:should]
- **Transcript search**: alt-screen search (alt-screen-search.ts). [PORT:nice]
- **Session tree view** (/tree): branch navigation UI. [PORT:should]
- **Settings UI**: settings-selector, settings-submenu. [PORT:should]
- **Model selector** UI, thinking-level selector. [PORT:should]
- **Status indicator**, footer components. [PORT:nice]
- **Prompt templates** (docs/prompt-templates.md): reusable slash-command prompts from files. [PORT:should]

### Keybindings (docs/keybindings.md) — notable
- `escape` = interrupt (not ctrl+c!) [PORT:should — we use ctrl+c]
- `ctrl+p`/`shift+ctrl+p` = cycle models forward/backward [PORT:should]
- `ctrl+t` = toggle thinking blocks [PORT:nice]
- `ctrl+shift+n` = new session, `ctrl+shift+t` = session tree [PORT:nice]
- Double-escape with empty editor → fork/tree/none (configurable) [PORT:nice]
- `ctrl+g` = external editor [PORT:nice]

---

## 6. Provider Abstraction (packages/ai)

- **~40 providers** (providers/): anthropic, openai, google, azure, bedrock, vertex, mistral, deepseek, groq, cerebras, fireworks, together, xai, moonshot, minimax, qwen, zai, kimi, openrouter, nvidia, huggingface, cloudflare, github-copilot, opencode, ollama-compat (llama-cpp), etc. Each: `<name>.ts` + `<name>.models.ts`. [PORT:should — we have 5]
- Unified `Model<Api>` type; `Models.streamSimple` satisfies agent `StreamFn`. [PORT:must]
- **Retry** (utils/retry.ts — FULLY READ):
  - `RetryPolicy {enabled, maxRetries, baseDelayMs, maxAgentDelayMs?}`; delay = `baseDelayMs * 2^(attempt-1)` capped at 60s. [PORT:must]
  - `retryAssistantCall(produce, policy, signal, callbacks)`: retries on `isRetryableAssistantError`; abort terminal; non-retryable fail fast; abort during backoff normalized to aborted message. [PORT:must]
  - `isRetryableAssistantError`: regex classifier — NON_RETRYABLE (quota/billing/insufficient_quota/subscription limits) vs RETRYABLE (overloaded/rate limit/429/5xx/network/fetch/timeout/stream-ended/websocket). ~60 patterns from real incidents. [PORT:must — port the pattern lists]
  - Callbacks: onRetryScheduled/onRetryAttemptStart/onRetryFinished. [PORT:nice]
- Auth: OAuth flows (bun-oauth.ts, oauth.ts), per-provider API key resolution, `getApiKey` for expiring tokens. [PORT:should]
- Model catalog: models.generated.ts (huge generated list), model-schema.ts, thinking-level metadata per model. [PORT:nice]
- `constrained-sampling.ts`: structured output support. [PORT:nice]
- Image models: images.ts, image-models.ts (generate/edit). [PORT:nice]

---

## 7. Extension System (coding-agent/src/core/extensions/types.ts)

TypeScript-first plugin API — extensions are functions `(pi: ExtensionAPI) => void`.

### ExtensionAPI surface
- **~40 lifecycle events** via `pi.on(event, handler)`: session_start/shutdown/before_switch/before_fork/before_compact/compact/compact_failed, mcp_servers_change, context/context_with_system, cache_warming_decision, before_provider_request/headers, after_provider_response, provider_stream_event, before_agent_start/agent_start/agent_end/before_settle/settled, ui_prompt_start/end, turn_start/end, message_start/update/end, tool_execution_start/update/end, model_select, thinking_level_select, tool_call, tool_result, user_bash, input, project_trust, resources_discover. [PORT:should — we have 3 hooks; Pi has 40 events]
- `registerTool()`, `registerCommand()`, `registerShortcut()`, `registerFlag()`. [PORT:should]
- `getAllTools/getActiveTools/setActiveTools` — dynamic tool loadout. [PORT:should]
- Commands with source info; skills as `/skill:name` commands. [PORT:should]

### Skills (core/skills.ts)
- Markdown files with frontmatter (`name`, `description`, `disable-model-invocation`); name validated `^[a-z0-9-]+$`. [PORT:should]
- `formatSkillsForPrompt()` injects into system prompt; `enableSkillCommands` registers `/skill:name`. [PORT:should]

### Themes (modes/interactive/theme/)
- JSON theme files with semantic tokens: accent/border/borderAccent/borderMuted/success/error/warning/muted/dim/text/thinkingText/scrollbar*/selectedBg/searchMatch*/userMessage*/customMessage* + fallbacks. [PORT:should]
- dark.json/light.json built in; `initTheme()`, file watcher, `isLightTheme()`. [PORT:nice]
- Terminal color-scheme auto-detection. [PORT:nice]

### Prompt templates (docs/prompt-templates.md)
- File-based reusable prompts invokable as slash commands. [PORT:should]

---

## 8. Slash Commands (core/slash-commands.ts:20-43)

| Command | Description | Priority |
|---|---|---|
| /settings | Open settings menu | [PORT:should] |
| /model <provider/model> | Select model (selector UI) | [PORT:must] |
| /tree | Navigate session tree (branches) | [PORT:should] |
| /thinking <level> | Set thinking level | [PORT:should] |
| /scoped-models | Enable/disable models for Ctrl+P cycling | [PORT:nice] |
| /export | Export session (HTML default, or .html/.jsonl path) | [PORT:should] |
| /import | Import + resume session from JSONL | [PORT:should] |
| /share | Share via Radius artifact or GitHub gist | [PORT:nice] |
| /bug <desc> | Report bug to Pi developers | [PORT:nice] |
| /copy | Copy last agent message to clipboard | [PORT:should] |
| /name | Set session display name | [PORT:should] |
| /session | Show session info + stats | [PORT:should] |
| /changelog | Show changelog entries | [PORT:nice] |
| /hotkeys | Show keyboard shortcuts | [PORT:should] |
| /fork | Fork from a previous user message | [PORT:should] |
| /clone | Duplicate session at current position | [PORT:nice] |
| /trust | Save project trust decision | [PORT:should] |
| /login <provider> | Configure provider auth | [PORT:should] |
| /logout | Remove provider auth | [PORT:nice] |
| /new | Start new session | [PORT:must] |
| /compact | Manually compact context | [PORT:must] |
| /resume | Resume a different session | [PORT:must] |
| /reload | Reload keybindings/extensions/skills/prompts/themes/context | [PORT:should] |
| /quit | Quit | [PORT:must] |

---

## 9. Configuration (core/settings-schema.ts) — Complete

Top-level settings: $schema, lastChangelogVersion, defaultProvider, defaultModel, defaultThinkingLevel, modelThinkingLevels (per-model overrides), transport (auto/sse/websocket/websocket-cached), sessionShareDestination, steeringMode, followUpMode, theme, compaction{enabled,reserveTokens,keepRecentTokens,modelOverrides}, branchSummary{reserveTokens,skipPrompt}, retry{enabled,maxRetries,baseDelayMs,maxAgentDelayMs,provider{timeoutMs,maxRetries,maxRetryDelayMs},maxDelayMs}, hideThinkingBlock, showCacheMissNotices, externalEditor, shellPath, quietStartup, defaultProjectTrust, shellCommandPrefix, npmCommand, collapseChangelog, enableInstallTelemetry, enableAnalytics, trackingId, packages[] (npm/git with resource filtering), extensions[], deviceId, skills[], prompts[], themes[], enableSkillCommands, terminal{showImages,imageWidthCells,clearOnShrink,showTerminalProgress,hyperlinks,images,trueColor}, images{autoResize,blockImages}, enabledModels[], defaultTools[] (+/- syntax), doubleEscapeAction, treeFilterMode, thinkingBudgets, editorPaddingX, outputPad, autocompleteMaxVisible, showHardwareCursor, markdown{codeBlockIndent,mermaid}, warnings{anthropicExtraUsage}, codemode{mode,inlineBudget}, sessionDir, httpProxy, httpIdleTimeoutMs. [PORT:should]

---

## 10. MCP Integration (extensions/mcp/)

- `McpServerConnection` (runtime.ts:139): implements McpToolCaller + McpResourceServer. [PORT:must]
- Transports: stdio + SSE/HTTP; OAuth per server (oauth.ts). [PORT:should]
- Tools, resources, AND prompts from servers. [PORT:should]
- `codemode` exposure modes: deferred (default) vs inline. [PORT:nice]
- MCP CLI management (cli.ts), config schema (config.ts). [PORT:nice]

---

## 11. Clever Patterns Worth Stealing (ranked)

1. **Truncation-safety on stopReason=length** (agent-loop.ts:430): never execute possibly-truncated tool args. [PORT:must]
2. **Tools declared in transcript** (transcript.ts): system messages carry toolsAdded/toolsRemoved; replay = current state. Makes tool loadout part of session history. [PORT:should]
3. **Retry error classifier** (retry.ts): 60+ real-world regex patterns separating transient vs quota errors. [PORT:must]
4. **Parallel prepare, ordered results** (agent-loop.ts:582): validate+hook all first, execute concurrently, emit in source order. [PORT:must]
5. **Steering + follow-up queues** (types.ts): mid-run user injection and post-stop follow-ups as first-class loop concepts. [PORT:should]
6. **Codemode QuickJS sandbox** (extensions/codemode): model writes JS that calls tools — parallel calls + result filtering without round-trips. [PORT:should]
7. **BM25 tool-search** (extensions/tool-search): real ranking, not substring match. [PORT:should]
8. **JSONL session log with entry types** (session-manager.ts): compaction/branch/custom entries; branches via parentId. [PORT:must]
9. **Differential TUI rendering** (tui-main-screen.ts): line-diff + synchronized output, 16ms throttle. [PORT:should]
10. **Extension event bus** (~40 events): before/after provider request, turn_end with result, tool_call/tool_result interception. [PORT:should]
11. **Per-model thinking budgets** (settings.thinkingBudgets). [PORT:nice]
12. **Structured tool outputs** (outputSchema + structuredContent separate from model content). [PORT:should]
13. **File mutation queue** (core/tools/file-mutation-queue.ts): serialize writes/edits. [PORT:should]
14. **Session tree + fork/clone** for exploring alternatives. [PORT:nice]
15. **No built-in permission system** — Pi explicitly punts to containerization (README.md:88). We already beat them here.

## Limitations / Rough Edges Spotted
- No permission system at all (documented as intentional; containerization docs instead).
- TUI is custom-built (13k lines) — heavy maintenance surface vs bubbletea.
- Extension API is huge (~40 events) — powerful but high learning curve.
- Session format v3 with migrations — complexity from append-only design.
- No subagents (only codemode scripts, not nested agent loops).
- Thinking-level abstraction is Anthropic-centric; other providers map awkwardly.
