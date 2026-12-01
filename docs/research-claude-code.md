# Claude Code v2.1.300 — Technical Deep-Dive (Reverse Engineering Report)

**Date:** 2026-10-15
**Artifact:** `@anthropic-ai/claude-code` v2.1.300 → `@anthropic-ai/claude-code-linux-x64` v2.1.300
**Method:** Static analysis of the shipped native binary (Bun-compiled ELF, 267 MB, minified but NOT obfuscated — identifiers and string literals fully readable). No authentication, no network traffic to Anthropic, no interactive runs. `strings` extraction yielded ~897K lines (`strings.txt` in analysis workspace).

> Note: findings are summarized in my own words. Short prompt fragments (a few lines) are quoted where they convey design intent. No large verbatim code blocks are reproduced.

---

## 1. Distribution architecture

- The npm package is now a **thin wrapper**. `install.cjs` detects the platform and copies the matching native binary from optionalDependencies (`@anthropic-ai/claude-code-{darwin,linux,win32}-{arm64,x64}`).
- The binary is a **Bun single-file executable** (ELF x86-64, "not stripped"). The entire JS bundle is embedded; `strings` recovers logic, prompts, and schemas.
- Bundle layout (from embedded `/$bunfs/root/chunk-*.js` references): the app is code-split into ~dozens of chunks loaded from a virtual Bun filesystem.

## 2. Tool catalog

Core built-in tools (user-facing): **Bash, Read, Edit, Write, Glob, Grep, Task, TodoWrite, WebFetch, WebSearch, NotebookRead, NotebookEdit, AskUserQuestion, BashOutput, KillShell, EnterPlanMode, ExitPlanMode, Skill**.

Notable supporting/internal tools found: `TaskCreate`, `TaskGet`, `TaskUpdate`, `TaskList`, `TaskStop` (task orchestration), `EnterWorktree`/`ExitWorktree` (git worktree isolation), `LSP`, `ReadSkill`, `BashOutput` (read background shell output), `KillShell`, `OfferChromeSetup`, `ShowOnboardingRolePicker`, `propose_skills` (render-only skill proposal card), `ReadMcpResourceTool`, `ListMcpResourcesTool`, `SearchMcpRegistry`.

Tool metadata observed in the bundle: each tool carries `isReadOnly` and `isConcurrencySafe` flags (96 occurrences across definitions) — the permission system and the parallel-execution scheduler both key off these.

## 3. Permission system

### 3.1 Modes
Six permission modes: `default`, `acceptEdits`, `dontAsk`, `auto`, `plan`, `bypassPermissions`.
- `bypassPermissions` is gated: `refuseBypassUnderRoot()` refuses it when running as root; `applyBypassPolicyGate()` applies additional policy; `isBypassPermissionsDeniedOutsideSandbox` exists.
- `plan` mode: `prepareContextForPlanMode()` rewrites the tool context (read-only posture).

### 3.2 Rule structure
Rules are stored in three buckets: `alwaysAllowRules`, `alwaysDenyRules`, `alwaysAskRules`, each keyed by category:
- `command` — Bash command patterns
- `mcpServerPolicy` — per-MCP-server tool policies

There is also `strippedDangerousRules` — dangerous allow-rules are stripped automatically, and `overlyBroadShellAllowsStrippedByEverySession` re-strips overly broad shell allows **every session** (`isOverlyBroadBashAllowRule` / `isOverlyBroadPowerShellAllowRule` detect them). This is defense-in-depth against a user allow-listing `Bash(*)` permanently.

### 3.3 Dangerous-command detection
Per-tool classifiers: `isDangerousBashPermission`, `isDangerousPowerShellPermission`, `isDangerousTaskPermission`, plus a generic `isDangerousClassifierPermission`. Path-level checks: `isDangerousRemovalPath`, `isPathAllowed`, `isPathInSandboxWriteAllowlist`, `validatePath`, `shellPathSegments`.

The `rm -rf` guard is the most carefully engineered: it blocks removals whose target "can delete far more than intended: a system, home or workspace directory, or a target it cannot resolve, such as a shell variable that, if unset or empty, turns this into `rm -rf /` or `rm -rf /*`." Two remarkable details:
1. **Prompt-fatigue protection**: "The prompt for such removals has already gone unanswered N times in this session, so it was not shown again."
2. **Anti-circumvention**: the denial message instructs the model: "The command was NOT run; do not claim it succeeded. Do not work around the check by splitting, scripting, or re-issuing the removal through another tool or shell."

### 3.4 Classifier-assisted approval
`safetyCheck` results carry `classifierApprovable` / `classifier_approvable` flags and a `circuitBreaker`. Meaning: some permission checks MAY be approved by an automated classifier instead of a person (e.g. sensitive-file reads), while others (dangerous rm, Windows path bypass) always require a person. `awaitAutomatedChecksBeforeDialog` runs automated checks before showing the dialog; `canAutoClassifierRun` gates it.

### 3.5 Auto rule proposals
Claude Code **proposes permission rules itself** after tool use, under strict safety guidance (paraphrased): propose a rule only when everything it can match would pass vetted read-only validation; never propose rules with option-embedded execution vectors (e.g. `git -c core.pager=<cmd>`, `--exec-path`, env-assignment prefixes, pipes, redirections); for MCP, exact full tool names only (`mcp__<server>__<tool>`), never name-pattern wildcards like `mcp__<server>__get_*` because "tool names are server-chosen, so the `get_` prefix carries no read-only guarantee."

### 3.6 Denial UX
Denials are model-facing with explicit coaching, e.g.: "A person has to approve this call, and none did. Tell the user what you wanted to run and why." Distinct denial reasons: `matchedAskRule`, `question_too_large`, `approval_not_from_person`, `start_folder_unconfirmed`.

## 4. Agent loop

- Turn budget: `maxTurns` — "Maximum number of agentic turns (API round-trips) before stopping" (configurable per agent/session).
- **Budget guard**: `maxBudgetUsd` (`max_budget_usd`) — a dollar budget that can stop the loop.
- **Background execution**: `BashOutput`/`KillShell` plus `claude --bg` / `agents` / `attach` / `logs` / `stop` / `rm` / `respawn` CLI commands — sessions can run detached with reattach.
- **Worktrees**: `--worktree` flag and `EnterWorktree`/`ExitWorktree` tools give sessions isolated git worktrees.
- **Memory**: automatic memory subsystem — `autoMemoryEnabled` ("Enable auto-memory for this project. When false, Claude will not read from or write to the auto-memory directory"), post-turn memory sync (`every_n_turns`, `idle_flush_s`, `stale_note`, `extract_transport`).
- **Prompt caching engineering** (see §7).

## 5. Subagents (Task tool)

- Input: `subagent_type`, `run_in_background`, `name`, `isolation`, `prompt`, `description`, `cwd`, `effort`, `model`.
- Three launch shapes in the output schema: `completed` (with `worktreePath`, `worktreeBranch`, `canContinueAgent`), `async_launched` (with `agentId`, `outputFile`, `canReadOutputFile`, `sharesCwd`), `remote_launched` (with `taskId`, `sessionUrl`).
- **Nesting depth cap**: `CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH`; hitting it raises a model-facing error telling the agent to do the work directly.
- **Model inheritance**: `CLAUDE_CODE_COORDINATOR_FORCE_WORKER_INHERIT_MODEL` — workers inherit the session model; the coordinator prompt explicitly forbids downshifting ("never downshift work to a weaker model on your own initiative").
- Built-in specialist subagent prompts found: file-search specialist ("You are a file search specialist for Claude Code…"), web-reading specialist, and a coordinator ("You are Claude Code, an AI assistant that orchestrates software engineering tasks across multiple workers").
- Hooks: `SubagentStart` / `SubagentStop`.

## 6. Hooks (33 total)

`PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `PostToolBatch`, `Notification`, `UserPromptSubmit`, `UserPromptExpansion`, `SessionStart`, `SessionEnd`, `Stop`, `StopFailure`, `SubagentStart`, `SubagentStop`, `PreCompact`, `PostCompact`, `PreModelSwitch`, `PostModelSwitch`, `PermissionRequest`, `PermissionDenied`, `Setup`, `TeammateIdle`, `TaskCreated`, `TaskCompleted`, `Elicitation`, `ElicitationResult`, `ConfigChange`, `WorktreeCreate`, `WorktreeRemove`, `InstructionsLoaded`, `CwdChanged`, `FileChanged`, `DirectoryAdded`, `MessageDisplay`.

Notable: `PostToolUse` Bash hooks receive the **changed-file list** in `tool_response`; `PermissionRequest`/`PermissionDenied` are hookable; `PreCompact`/`PostCompact` bracket compaction.

## 7. Compaction

Five compaction strategies: `control`, `lean`, `short`, `short_v2`, `capped` — each with its own instruction template and reply shape.

The full summary prompt (quoted, abridged to structure) instructs:
> "Your task is to create a detailed summary of the conversation so far, paying close attention to the user's explicit requests and your previous actions… Your summary should include the following sections: 1. Primary Request and Intent… 2. Key Technical Concepts… 3. Files and Code Sections… 4. Errors and fixes… 5. Problem Solving… 6. All user messages… Preserve any security-relevant instructions or constraints verbatim so they remain in effect after compaction… 7. Pending Tasks… 8. Current Work… 9. Optional Next Step…"

Key design points: section 6 preserves **security-relevant instructions verbatim** across compaction; the worked example uses `<analysis>` + `<summary>` XML scaffolding; `short_v2` adds "If the transcript above begins with an earlier summary, copy its record of what the user asked for unchanged and add anything new"; the RECENT-portion variant keeps earlier messages intact and summarizes only new ones.

## 8. System prompt architecture

- Base identity is a single line: "You are Claude Code, Anthropic's official CLI for Claude." (Variants exist for SDK and non-interactive contexts.)
- The prompt is assembled from ordered blocks split at a `__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__` marker. A dedicated function assigns **cache scopes**: blocks before the boundary get `cacheScope: "global"`, after get `cacheScope: "org"` — i.e., the static prompt prefix is engineered for **cross-user prompt-cache hits**.
- Related setting: `excludeDynamicSections` — "omit per-user dynamic sections (working directory, auto-memory path) from the cached system prompt and re-inject them as the first user message. Lets cross-user prompt caching hit on a static system prompt prefix."
- `--system-prompt-snapshot on|off`: records the rendered system prompt once per conversation and reuses it verbatim on every request and resume until compaction.

## 9. Sandboxing

- `sandbox.enabled`, `sandbox.enabledPlatforms`, `sandbox.network.allowedDomains` settings; `failIfUnavailable` (hard gate for managed deployments); `autoAllowBashIfSandboxed`; `allowUnsandboxedCommands` (when false, the Bash tool's `dangerouslyDisableSandbox` parameter is **completely ignored**).
- This is a real OS-level sandbox around Bash execution, not just a prompt-level policy.

## 10. Miscellaneous notable findings

- Retry logic in the bundled SDK: retries on 408/409/429/5xx, honors `retry-after-ms` and `retry-after`, exponential backoff capped at 8s with jitter.
- `AskUserQuestion` supports chip-style UI with free-form fallback.
- `isBypassPermissionsModeDisabled`, `isAutoModeDisabledByPolicySettings` — enterprise policy can disable modes.
- Session resumption/teleport: `--teleport`, `--resume`, `--continue`.
- `claude import` — imports config from other AI coding agents.

---

## Top 7 design decisions worth porting to a Go harness (ranked)

1. **Overly-broad allow-rules are stripped every session.** `isOverlyBroadBashAllowRule` + `overlyBroadShellAllowsStrippedByEverySession`: even if a user allow-lists `Bash(*)`, the harness re-strips it each session. *Why:* persistent allow-rules are the #1 way users accidentally (or via prompt injection in settings) disable their own safety. A Go harness should treat broad allows as session-scoped and re-validate them.

2. **Dangerous-rm guard with unresolvable-target analysis + prompt-fatigue cap + anti-circumvention coaching.** It doesn't just block `rm -rf /`; it analyzes whether the target *could resolve* to `/` (empty vars), stops re-prompting after N unanswered prompts, and explicitly tells the model not to work around the check via other tools. *Why:* this is the difference between a denylist and a real safety system. Directly portable to Takumi's policy engine.

3. **Classifier-approvable permission checks.** Each safety check declares whether it `classifierApprovable`; low-risk asks can be auto-approved by a cheap classifier while dangerous ones always need a person. *Why:* this is how Claude Code keeps velocity high without bypass mode. A Go harness can approximate it with a small local model or heuristic tier today and a real classifier later — the key is the *per-check ap approvability flag* in the data model.

4. **System prompt engineered for cross-user prompt-cache hits** (`__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__` + `cacheScope: global/org` + `excludeDynamicSections`). *Why:* at scale, cache hits are the difference between $X and $X/10 per session. A Go harness should split its system prompt into a static cacheable prefix and dynamic suffix from day one.

5. **Auto rule proposals with execution-vector-aware guidance.** The harness proposes its own permission rules, but the proposal prompt forbids anything with hidden execution vectors (`git -c core.pager=`, env prefixes, pipes). *Why:* it makes permissions progressively less annoying *without* progressive unsafety. Portable as a prompt + rule-validation function.

6. **Five compaction strategies, not one.** `control/lean/short/short_v2/capped` with verbatim preservation of security instructions and "copy the earlier summary's record of what the user asked for unchanged." *Why:* one-size compaction loses intent; the verbatim-security-preservation rule is the key insight for Takumi's future compaction.

7. **Subagent depth cap + model inheritance discipline.** `CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH` with a model-facing "do it yourself" error, and an explicit ban on downshifting workers to weaker models. *Why:* prevents runaway recursion and quality dilution — two failure modes every subagent implementation hits. Cheap to implement, high value.

---

## Honesty notes / gaps

- The system prompt's full body text (beyond the identity line and the compaction templates) is assembled at runtime from many small blocks; I recovered its **architecture** (boundary marker, cache scopes, snapshot behavior) but did not reconstruct the entire prompt verbatim — that would require executing the assembly code path.
- Tool input schemas are defined via zod-like builders in minified code; I confirmed the catalog, metadata flags, and Task-tool schemas, but did not extract every field of every schema.
- Behavioral claims (e.g., exact approval dialog UX) are inferred from code strings, not from running the CLI.
- No network traffic was sent; no authentication was performed; the binary was never executed beyond `--help` (read-only, no session started).
