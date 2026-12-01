# Google Antigravity — Technical Deep-Dive (Reverse Engineering Report)

**Date:** 2026-10-15
**Analyst:** Muse (subagent)
**Method:** Static analysis of shipped artifacts + public SDK source. No authentication, no Google API traffic, binary executed only for `--help`/`changelog`/`--version` (read-only).

## 1. What was obtained and analyzed

| Artifact | Source | Size | Notes |
|---|---|---|---|
| `agy` CLI v1.3.5 (linux-x64) | Official manifest `antigravity-cli-auto-updater-*.run.app/manifests/linux_amd64.json`, SHA512-verified | 215 MB ELF, stripped | Go binary (flag-package help format, `google3/` build paths) |
| `antigravity-sdk-python` | `github.com/google-antigravity/antigravity-sdk-python` (public, Apache-2.0) | 73 Python files | Reveals the agent architecture: layered API, hooks, policies, workflows |
| CLI install script | `antigravity.google/cli/install.sh` | 7.6 KB | Manifest-based download with SHA512 verification |
| Official CLI docs | `antigravity.google/docs/cli/reference` | — | Slash commands, keybindings, `settings.json` keys |

The Electron IDE (`.tar.gz`/`.deb`) was **not** downloaded — the CLI is the more relevant artifact for a Go harness, and it shares what Google calls the "Shared Core Agent Engine" with the IDE and desktop app.

## 2. Findings

### 2.1 Distribution & runtime

- The CLI is a **Go binary** built inside Google's monorepo (`google3/third_party/golang/...` paths in strings).
- It vendors `github.com/openai/openai-go/v3` — the agent talks to an **OpenAI-compatible backend** (Responses API shapes: `local_shell`, `compaction_trigger`, `apply_patch` item types appear as SDK constants).
- Auth is Google OAuth (`antigravity.google/auth-success`, keyring token storage); model/agent listing requires sign-in (not attempted).
- Internal codename for the harness: **`cortex`** (`third_party/jetski/cortex/...` — agent core, permissions, tools, handlers). A second harness, `oneharness`, appears as an integration target.
- Update channel: version manifest per platform (`linux_amd64.json` → version, URL, SHA512); the CLI self-updates in background.

### 2.2 Agent architecture (from the public Python SDK)

The SDK documents a **layered architecture**:

```
Agent (Layer 1 API)
  └─ Strategy (model interaction policy)
      └─ Conversation (turn/step state, history, compaction)
          └─ Connection (transport: local gRPC "interactions" or LiteRT)
```

- **Event-driven step assembly**: `InteractionsStepAssembler` builds `Step` objects from a streaming event protocol (`step_start` / `step_delta` / `step_stop`). `InteractionsEventProcessor.reset_for_turn()` scopes per-turn state (usage, hooks, elicitations).
- **Capabilities-gated tools**: tools are enabled by capability flags (`enable_write_tools`, `enable_subagent_tools`, `enable_mcp_tools` — the same strings appear in the CLI binary). The model only sees tools its capabilities allow.
- **Deny-by-default for writes**: constructing an `Agent` with write tools or MCP servers and **no safety policy raises `ValueError`**. Safety is explicit, never opt-in.
- **Three hook kinds** with a hierarchical context (`SessionContext > TurnContext > OperationContext`, all state stores):
  - `InspectHook` — observe only (OnSessionStart/End, PostTurn, PostToolCall, OnCompaction)
  - `DecideHook` — approve/deny (PreTurn, PreToolCallDecide)
  - `TransformHook` — modify (OnToolError: exception → recovery; Stop: stop args → result)
- **BudgetConfig** — independent budgets, each raising its own `StopReason`: `max_model_calls`, `max_tool_calls`, `max_input_tokens` (**net uncached** — cache-aware accounting), `max_output_tokens`, `max_total_tokens`.
- **OS-level sandbox** for `run_command` (`RunCommandConfig(enable_sandbox=True)`). If the sandbox is unavailable, the SDK **logs a warning at startup rather than failing silently** — "an unenforced sandbox is never a surprise."
- **Elicitation**: the agent asking the user questions is a first-class protocol (`elicitation_call` steps, grouped by `group_key`, flushed as a batch) — the generalized form of AskUserQuestion.

### 2.3 Tool catalog (CLI binary strings)

Core tools observed: `file_search`, `spawn_agent`, `list_agents`, `update_file`, `output_text`, `local_shell`, `tool_search`, `apply_patch`, `code_interpreter`, `image_generation`, `generate_summary`, plus `*_call`/`*_output` Responses-API variants.

Notable:

- **`tool_search` — on-demand tool discovery.** Tools are NOT all placed in the prompt. The agent searches for tools when needed. Confirmed by changelog v1.3.3: *"MCP servers can mark a tool as always loaded via `_meta: {"antigravity/alwaysLoad": true}` in `tools/list`, so the agent gets that tool directly instead of discovering it on demand."* The escape hatch proves the rule.
- **`apply_patch`** — structured patch application (same concept as Codex's apply_patch), distinct from raw file editing.
- **Browser via MCP**: `chrome_devtools` MCP server auto-starts; the agent drives Chrome through MCP tools (`evaluate_script`, etc.). Browser use is just another MCP server, not a special-cased subsystem.
- **`schedule`** — one-shot timers and recurring cron jobs as an agent tool (persistent scheduled work).
- **Image generation via subagent**: a built-in `image-generator` subagent writes the prompt, checks results (up to 3 attempts), saves to conversation artifacts.
- **`finish`** — explicit finish tool returning structured output against a JSON schema.
- **`generate_summary`** — summarization exposed as a tool (compaction machinery is callable).

### 2.4 Multi-agent: swarms, subagents, workflows

- **Swarm architecture**: strings show `swarm Dispatch`, `swarm Worker`, a live `swarm board` (Alt+S shortcut), named worker membership, and Spanner-backed coordination ("this swarm's board is in Spanner"). Workers are parallel agents that must not "collide on external systems."
- **Subagent isolation**: each subagent with a `branch`/`share` workspace gets its own isolated copy **per repository** in multi-repo workspaces.
- **Model tiers for agents**: `'inherit'`, `'flash_lite'`, `'flash'`, `'pro'` — workers inherit or are explicitly tiered; the CLI models command lists available models per sign-in.
- **Workflows as code** (SDK): users write Python `async def` workflows using compile-time stubs — `agent(prompt, schema, role)`, `parallel(items, fn)`, `pipeline(items, fn)`, `phase(name)` — whose source is AST-extracted, validated (`validate_workflow_source`), and executed by the runtime. Deterministic multi-agent orchestration expressed as code, not prompts.
- **Reasoning effort**: `--effort low|medium|high|xhigh|max` maps to thinking levels (`MINIMAL`, `LOW`, …); each model has a default thinking level.
- CLI surface: `/boost` (on-demand multi-agent deep reasoning loops), `/teamwork-preview` (collaborative multi-agent teams), `/btw` (background side question that doesn't interrupt the main turn), `/fork` (clone conversation into a parallel session).

### 2.5 Permission model

`settings.json` keys (from official docs):

- **`toolPermission`**: `request-review` (default — prompts for write/bash/web), `proceed-in-sandbox` (auto-proceed inside sandbox), `always-proceed`, `strict` (prompts for all non-read tools).
- **`artifactReviewPolicy`**: `asks-for-review` (default — prompts before writing code), `agent-decides`, `always-proceed`.
- **`enableTerminalSandbox`**, **`allowNonWorkspaceAccess`** (default false — workspace containment).

Deeper findings:

- **Sandbox as trust boundary**: `proceed-in-sandbox` *"auto-approves terminal commands that run inside the secure sandbox, requesting manual approval only when a command attempts to bypass the sandbox."* Velocity comes from the sandbox, not from blanket allows.
- **Execution-vector-aware allow suggestions** (changelog v1.2.16): approving `go vet` offers to allow that subcommand *with any arguments*, while `go run` / `go test` / `go generate` still require the exact command — because the latter can execute arbitrary code. Allow granularity follows exploitability.
- **Anti-circumvention**: changelog v1.2.15 — a denied permission request *"is respected; the agent no longer tries to work around it with other commands, scripts, or tools."*
- **Permission as a tool**: `ask_permission_tool_converter` / `ask_custom_permission` — the agent itself can invoke a permission-request tool (user-facing elicitation from inside the loop).
- **Policy precedence** (SDK): specific tool rules → server-prefix rules → `auto()` assessment → wildcard catch-alls. `safe_defaults()` = allow read-only tools + ask for everything else. `workspace_only()` confines file tools to workspace dirs.
- **`auto()` policy**: risky tools (shell, URL fetch) are assessed by **pre-tool safety assessors — a Gemini model** — before execution; flagged calls are blocked or escalated to the user. (Mirrors Claude Code's classifier-approvable checks.)
- **Queued messages**: `Queue` (hold follow-ups until turn end) vs `Send Immediately` (interrupt the agent) — the steer/queue pattern.

### 2.6 Safety monitoring infrastructure

- **`agy_tool_safety`**: a heuristic safety *monitor* from Google's internal agent-monitoring stack (`gdm/security/agi_control/agent_monitoring`), configured with `mode: LOG`, 1s timeout, and a hierarchy of child "Flash-Lite" monitors with confidence/severity thresholds. Safety monitoring is a separate runtime layer from the permission system.
- **Trajectory compaction**: `TRAJECTORY_COMPACTION_LATEST_STEP_ONLY` — compaction keeps only the latest step verbatim.
- **Trajectory store**: conversations persist as migratable "trajectories" (`OnShellCommandFinished: successfully updated trajectory for workspace`).

### 2.7 Plugin/skill system

- Plugins bundle **skills, MCP servers, subagents (`agents.json`), rules (`rules.json`), and hooks**; installable from a marketplace, local directory, or imported from Gemini/Claude configs.
- Plugin sandboxing: a plugin's subagents can use the plugin's own MCP servers; plugin data lives in a per-plugin dir (`PLUGIN_DATA`); plugins can ship `bin/` CLI tools the agent runs by name.
- Skills/rules manifests (`skills.json`, `rules.json`) load from every `.agents/` directory between cwd and project root.

## 3. How it differs architecturally

| Aspect | Antigravity (`agy`) | Claude Code | opencode | Takumi (current) |
|---|---|---|---|---|
| Language | Go | JS (Bun bundle) | TS (Bun) | Go |
| Tool exposure | **On-demand via `tool_search`** | All in prompt | All in prompt | All in prompt |
| Patch application | `apply_patch` tool | Edit tool | Edit tool | Edit tool |
| Multi-agent | Swarms + workflows-as-code + `/boost` | Task subagents | — | — |
| Permissions | 4 modes; **sandbox as trust boundary** | 6 modes; rulesets | Rulesets | 3 modes |
| Safety assessment | **LLM (Gemini) pre-tool assessor** + monitor infra | Classifier-approvable flags | Static rules | Regex denylist |
| Scheduling | `schedule` tool (cron) | — | — | — |
| Browser | chrome-devtools **MCP server** | — (webfetch only) | — | — |
| Budgets | Per-dimension (calls, tokens net-uncached) | maxTurns, maxBudgetUsd | max steps | maxTurns |
| Auth | Google OAuth | Anthropic key/OAuth | BYOK | BYOK |

## 4. Top 5 design decisions worth porting to a Go harness

1. **On-demand tool discovery (`tool_search`) instead of loading all tools upfront.** Every tool definition in the system prompt costs context on every turn. Antigravity gives the model a search tool and loads definitions lazily, with an `alwaysLoad` escape hatch for critical tools. *Why:* this is the single biggest context-window win available — tool schemas are pure overhead until needed. For Takumi: keep 3–4 core tools resident, put the rest (incl. all MCP tools) behind a `tool_search`.

2. **`proceed-in-sandbox` permission mode — the sandbox as the trust boundary for auto-approval.** Instead of the binary auto/approve choice, commands inside the sandbox auto-proceed; only sandbox-*bypass* attempts prompt. *Why:* it resolves the velocity-vs-safety tradeoff structurally rather than per-prompt. For Takumi: this is the permission mode to add once any sandboxing exists — it makes "auto" safe by construction.

3. **Execution-vector-aware allow granularity.** `go vet` → allow subcommand with any args; `go run`/`go test` → exact-command only. The breadth of an "always allow" rule follows whether the subcommand can execute arbitrary code. *Why:* today's sticky allows in Takumi are all-or-nothing per normalized command. Grading allow-rules by exploitability keeps approvals non-annoying without progressive unsafety.

4. **Deny-by-default for write tools at construction time.** The SDK *raises an error* if write tools/MCP servers are enabled with no safety policy. *Why:* it makes unsafe configuration impossible rather than merely discouraged. For Takumi: `NewAgent` (or config load) should refuse a policy that allows writes with no approval mechanism — fail closed at startup, not at the first destructive call.

5. **Per-dimension budgets with cache-aware token accounting.** Separate caps for model calls, tool calls, and input/output/total tokens — with input measured *net of cache hits* — each raising its own stop reason. *Why:* a single turn cap is a blunt instrument; `max_tool_calls` stops tool-spam loops that turn caps miss, and net-uncached accounting makes budgets meaningful under prompt caching (which Takumi just added).

## 5. Honest gaps — what could NOT be verified

- The CLI binary is **stripped Go** — the agent loop's actual code (turn structure, retry logic, compaction triggering) could not be read, only inferred from strings, changelog, and SDK behavior.
- `tool_search`'s implementation (ranking, index structure, when the model is taught to use it) was not recoverable from strings.
- The swarm/Spanner coordination protocol was inferred from log strings, not observed.
- Model catalog, pricing/quotas, and the `agents` listing require Google sign-in — not attempted (would need user auth).
- The Electron IDE's `asar` bundle was deliberately not downloaded; the CLI shares the "core agent engine" per Google's docs, so IDE-specific findings (Agent Manager UI, browser preview) were out of scope.
- `apply_patch`'s exact patch format (likely unified-diff-like, Codex-compatible) could not be confirmed from strings alone.
- No network traffic was sent to Google backends; all behavioral claims come from `--help`, `changelog` output, docs, and the public SDK.

## 6. Analysis workspace

- `~/workspace/antigravity-re/` — `agy.tar.gz` (63 MB, SHA512-verified), `extracted/antigravity` (215 MB ELF), `strings.txt` (38 MB, ~566K lines), `cli-install.sh`, `antigravity-sdk-python/` (public clone).
