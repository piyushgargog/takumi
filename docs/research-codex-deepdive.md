# Codex CLI Agent Loop — Technical Deep-Dive (2026-10-15)

**Repo:** `github.com/openai/codex` (cloned 2026-10-15, depth 1). **Language:** Rust.
**Method:** static source trace of the real turn loop, tool dispatch, approval, exec policy, sandboxing, retry, and compaction. All claims verified against source; line numbers below. Logic summarized in my own words; no large verbatim code blocks.

---

## 0. One-turn map

```
Codex::submit(Op) ──► tasks::spawn_task ──► RegularTask::run
  │  (codex_thread.rs:258)      (tasks/mod.rs:273)
  │
  ▼
run_turn(sess, turn_context, input, ...)          // session/turn.rs:166
  │  pre-turn: pre-sampling compact → hooks → step context capture
  │            → world-state record → skills/plugins → session-start hooks
  ▼
  loop {                                          // session/turn.rs:~438
    capture StepContext (tools, permissions, config snapshot)
    run_sampling_request(...)                     // session/turn.rs:1707
      │  loop {
      │    build_prompt(history, step_context)    // session/turn.rs:1666
      │    try_run_sampling_request(...)          // session/turn.rs:2618
      │      │  stream Responses API events
      │      │  on OutputItemDone → handle_output_item_done   // stream_events_utils.rs:315
      │      │    → ToolRouter::build_tool_call  // tools/router.rs:257
      │      │    → tool_future pushed to FuturesOrdered (concurrent)
      │      │  on stream error → handle_response_stream_error // responses_retry.rs:57
      │    } retry loop (ResponsesStreamRetryState)
    post-sampling: follow-up? → compact? → stop hooks? → break/continue
  }
```

Entry point for a user turn: `Codex::start_or_steer_turn` / `submit` (`codex-rs/core/src/codex_thread.rs:417,258`) → `tasks::spawn_task::<RegularTask>` (`tasks/mod.rs:273`) → `RegularTask::run` (`tasks/regular.rs:26`) → `run_turn` (`session/turn.rs:166`).

---

## 1. Turn structure (`session/turn.rs`)

**`run_turn`** (`turn.rs:166`) is heavily staged. Before the first model call:

1. **Pre-sampling compact** (`turn.rs:196-233`): `run_pre_sampling_compact` runs *before* new input is recorded. On failure, input is preserved via `run_hooks_and_record_inputs` — compaction must never eat user input.
2. **MCP/plugin requirements** (`turn.rs:246-268`): scans user input for explicit plugin/skill mentions, resolves required MCP servers, dedups.
3. **Step context capture** (`turn.rs:270-310`): `capture_step_context_with_required_mcp_servers` snapshots tools, permissions, config for this step. The comment at `turn.rs:~438` is explicit: *"Capture once so context, advertised tools, and tool calls share one request view."* — one immutable view per model request, so a config change mid-turn can't create inconsistencies.
4. **World-state recording** (`turn.rs:312+`): `record_context_updates_and_set_reference_context_item` + `record_step_world_state_if_changed` — git status, cwd, and environment diffs are versioned per step, not re-read per tool call.
5. **Shell snapshot prewarm** (`tasks/regular.rs:~80`): `sess.prewarm_shell_snapshots` warms the shell environment *before* the model even responds, hiding snapshot latency (same idea as opencode's concurrent snapshot fork, but done eagerly at turn start).
6. **Async compaction kickoff** (`turn.rs:420-437`): `async_compaction::maybe_start` can run compaction *in the background* while the turn proceeds (`CompactionPhase::PreTurn`/`MidTurn`/`PostTurn`).

The main loop (`turn.rs:~438-850`): drain pending (steered) input → capture/reuse step context → `run_sampling_request` → post-sampling bookkeeping (follow-up detection, token status, async compaction, stop hooks) → `break` or `continue`.

**Steering:** pending user input submitted mid-turn is drained at the top of each loop iteration (`sess.input_queue.get_pending_input`, `turn.rs:~445`), recorded as `SteeredUserInput`, and a fresh step context is captured. Steers don't kill the turn; they're folded into the next sampling request.

---

## 2. Sampling request and tool dispatch (`run_sampling_request`, `turn.rs:1707`)

`run_sampling_request` wraps `try_run_sampling_request` in a **retry loop** (`turn.rs:1744-1815`):

- Builds `Prompt { input, tools, parallel_tool_calls: true, base_instructions, output_schema }` (`build_prompt`, `turn.rs:1666`). Note `parallel_tool_calls: true` is hardcoded — the model is always told parallel calls are allowed; the *runtime* decides what actually runs concurrently.
- `executed_tool_calls.attach_to_prompt` (`turn.rs:1755`): previously executed tool calls are attached to the prompt for dedup/tracking.
- On stream error: `handle_response_stream_error` (`responses_retry.rs:57`) decides retry vs terminal. `ContextWindowExceeded` and `UsageLimitReached` are terminal (no retry); everything else goes through `err.retry_delay(retry_count)` (`protocol/src/error.rs:410`).
- Retry state (`responses_retry.rs:33`): separate counters for `retries` vs `connection_retries`. Connection failures get **unbounded retries** with 5s→60s exponential backoff and a "Reconnecting... waiting for network" notice. When normal retries are exhausted, it tries **transport fallback**: WebSocket → HTTPS (`client_session.try_switch_fallback_transport`), resetting the retry counter.
- `original_input` is preserved (`turn.rs:1794`): retries rebuild the prompt from history but the *original* input is returned to the caller for accurate bookkeeping.

**`try_run_sampling_request`** (`turn.rs:2618`) streams Responses API events:

- Each completed output item goes through `handle_output_item_done` (`stream_events_utils.rs:315`).
- `ToolRouter::build_tool_call(item)` (`tools/router.rs:257`) converts `ResponseItem::FunctionCall` / `CustomToolCall` / `ToolSearchCall` into a `ToolCall { tool_name, call_id, payload, encrypted_function_args }`. Three outcomes:
  - `Ok(Some(call))` → the item is persisted immediately (`record_completed_response_item`), then `tool_runtime.handle_tool_call(call)` is boxed as an `InFlightFuture` and pushed to `in_flight: FuturesOrdered` — **tool execution starts while the stream is still being read**.
  - `Ok(None)` → non-tool item (message/reasoning): finalized into turn items.
  - `Err(FunctionCallError::RespondToModel(msg))` → "The tool request should be answered directly (or was denied)": a synthetic `FunctionCallOutput` with the message is recorded. **This is where policy denials surface — as model-visible text, not silent aborts.**
  - `Err(FunctionCallError::Fatal(msg))` → kills the turn.
- `needs_follow_up` is set whenever any tool was dispatched; the turn loop continues sampling until a response has no tool calls.

---

## 3. Parallel tool dispatch (`tools/parallel.rs`)

`ToolCallRuntime::handle_tool_call` (`parallel.rs:78`) is the concurrency core:

```text
parallel_execution: Arc<RwLock<()>>            // parallel.rs:51
```

- Each tool call spawns a tokio task (`tokio::spawn`, `parallel.rs:~190`).
- Inside the task, after readiness checks: if `router.tool_supports_parallel(&call)` → `lock.read().await` (shared); else → `lock.write().await` (**exclusive**).
- **This is the whole scheduler**: parallel-safe tools share the read lock and run concurrently; unsafe tools take the write lock and serialize against everything. No worker pool, no queue — one RwLock.
- `supports_parallel` comes from the tool registry (`router.rs:246-250`); each tool declares it.
- Cancellation: `tokio::select!` between the dispatch handle and the cancellation token. If cancelled and the tool doesn't `finish_on_cancellation`, the task is aborted and a synthetic "aborted" response is synthesized (`parallel.rs:~230-260`).
- Every dispatch is traced via `call_trace` (`received` → `result_ready`), giving a full per-tool-call timeline.

**Worth noting:** results are collected in `FuturesOrdered` — completion order, but the sampling loop only drains them after the stream ends (`drain_in_flight`, `turn.rs:2565`).

---

## 4. Tool catalog

Codex has **no read/write/edit/glob/grep tools**. File access goes through:

| Tool | Purpose |
|---|---|
| `exec_command` | Run a command in a PTY; returns output or a session ID for ongoing interaction (`handlers/shell_spec.rs:89`) |
| `write_stdin` | Write to a running exec session's stdin; doubles as a poll (`handlers/shell_spec.rs:139`) |
| `apply_patch` | Structured file patches (add/update/delete with context hunks) (`handlers/apply_patch_spec.rs:19`) |
| `update_plan` | Plan-mode task tracking |
| `tool_search` | Search the (large) tool catalog; client-executed |
| `request_user_input` | Ask the user a question mid-turn |
| `spawn_agent` / `send_message` / `list_agents` / `wait_agent` / `close_agent` / `interrupt_agent` / `resume_agent` / `followup_task` | Multi-agent orchestration (`handlers/multi_agents*.rs`) |
| `request_permissions` | Request elevated permissions |
| `web_search` (optional) | Hosted web search |
| MCP tools | `list_mcp_resources`, `read_mcp_resource`, etc. |

**Design implication:** the model does *everything* through the shell and patches. This is why Codex's sandboxing and exec policy are so elaborate — the shell is the only mutating surface, so all safety investment concentrates there. Fewer tools, deeper tool.

`exec_command` sessions are **persistent PTY sessions**: long-running commands return a session ID, and `write_stdin` interacts with them. The model can start a dev server and keep talking to it.

---

## 5. Approval system (`tools/approvals.rs`, `tools/orchestrator.rs`, `tools/sandboxing.rs`)

### 5.1 Approval precedence (`approvals.rs:479-482`)

Comment is explicit:
```
1. Hooks
2. If StrictAutoReview || Guardian enabled, then Guardian. Else, user.
```

`Session::request_approval` (`approvals.rs:451`):
1. `run_permission_request_hooks` — hooks can `Allow` or `Deny{message}` outright.
2. `request_reviewer_approval` (`approvals.rs:521`): `request_guardian_approval` (automated reviewer) if enabled, else `request_user_approval`.
3. `ReviewDecision` (`protocol/src/protocol.rs:4261`) is rich: `Approved`, `ApprovedExecpolicyAmendment{...}`, `ApprovedForSession`, `ApprovedMcpPolicyAmendment`, `NetworkPolicyAmendment{...}`, `Denied{rejection}`, `TimedOut`, `Abort`.

**Denials are model-visible with a reason**: `Denied { rejection: String }` — "the agent should not execute it, but it should continue the session and try something else" (`protocol.rs:4286-4288`). The rejection string is fed back to the model.

### 5.2 The orchestrator (`tools/orchestrator.rs:125`)

Every tool runs through `ToolOrchestrator::run`, which is a strict pipeline:

1. **Approval** (`orchestrator.rs:135-228`): compute `ExecApprovalRequirement`:
   - `Skip` → run (but under `strict_auto_review`, still routes through approval)
   - `Forbidden{reason}` → `ToolError::Rejected` immediately
   - `NeedsApproval{reason}` → build `ApprovalAction::ExecCommand{...}` (with command argv, cwd, sandbox permissions, proposed execpolicy amendment, justification) → `request_approval`
2. **First attempt under sandbox** (`orchestrator.rs:230+`): `sandbox_override_for_first_attempt` selects the sandbox. **Key rule** (`sandboxing.rs:249-254`): *"Only actual approval of an explicit escalation may widen the filesystem; a command allow rule does not authorize removing filesystem restrictions."* — allow-lists can't escalate sandbox.
3. Retry/escalation attempts follow (further down in `run`).

### 5.3 Approval cache (`sandboxing.rs:72`)

`with_cached_approval`: session-scoped cache keyed by **canonicalized** command (`ApprovalCacheKey::ExecCommand(UnifiedExecApprovalKey)`). `ApprovedForSession` decisions are cached; the cache key includes the environment ID (`unified_exec.rs:754` test: "approval_key_includes_environment_id").

### 5.4 Command canonicalization (`command_canonicalization.rs:14`)

`canonicalize_command_for_approval`: parses `bash -lc "..."` with a **real shell parser** (`codex_shell_command::bash::parse_shell_lc_plain_commands`). If the wrapper contains a single plain command, the approval is keyed on the inner command — so `bash -lc "ls"` and `/bin/bash -lc "ls"` share a cache entry. Complex scripts fall back to a canonical `__codex_shell_script__` prefix + full script text (exact match only).

### 5.5 AskForApproval policy (`protocol/src/protocol.rs:1095`)

- `UnlessTrusted` ("untrusted"): commands need approval unless an exec-policy rule allows them.
- `OnRequest` (default): "The model decides when to ask the user for approval."
- `Granular(GranularApprovalConfig)`: per-category allow/reject without prompting.
- `Never`: never ask; failures return immediately.

Note `OnRequest` — the *model* decides when to ask. The tool descriptions coach the model on what needs approval.

---

## 6. Exec policy engine (`codex-rs/execpolicy/`)

A standalone crate (also ships as a `execpolicycheck` CLI):

- `Decision` (`execpolicy/src/decision.rs:9`): `Allow` / `Prompt` / `Forbidden`.
- `Policy` (`execpolicy/src/policy.rs:28`): `rules_by_program: MultiMap<String, RuleRef>` — rules indexed by program name; `network_rules`; `host_executables`.
- `Policy::check(cmd: &[String], heuristics_fallback)` (`policy.rs:225`): matches prefix rules for the command's program; **if no rule matches, an injected heuristics fallback decides** — the policy is never silent. `Evaluation::from_matches` aggregates.
- Rules are prefix patterns over argv (`rule.rs:16-64`): `PatternToken` with alternatives, `PrefixPattern::matches_prefix`.
- Policies support overlays (`merge_overlay`, `policy.rs:178`), network rules (`add_network_rule`), and amendments proposed at approval time (`ApprovedExecpolicyAmendment`).

**The heuristics fallback is the key design**: `check` takes `F: Fn(&[String]) -> Decision` — when the rule table has no opinion, a heuristic function (which can be a model call, a denylist, etc.) decides. Explicit unknown handling instead of fail-open/fail-closed ambiguity.

---

## 7. Sandboxing

`SandboxPolicy` (`protocol/src/protocol.rs:1181`): `DangerFullAccess` / `ReadOnly{network_access}` / `ExternalSandbox{network_access}` / `WorkspaceWrite{writable_roots,...}`.

Native enforcement per OS (`codex-rs/sandboxing/src/`):
- **macOS**: Seatbelt (`seatbelt.rs`, with `.sbpl` profiles: `seatbelt_base_policy.sbpl`, `seatbelt_network_policy.sbpl`) via a **daemon** (`seatbelt_daemon.rs`) — sandbox profiles are compiled once and enforced by the kernel.
- **Linux**: bubblewrap (`bwrap.rs`, `linux-sandbox/`) + Landlock (`landlock.rs`).
- **Windows**: `windows-sandbox-rs` / `windows_mxc.rs`.
- `sandbox_integrity/` — verifies the sandbox actually confined the process.

`ensure_native_sandbox` (`sandboxing.rs:234`): escalation with denied reads *requires* a real filesystem sandbox, else rejected. `unsandboxed_execution_allowed` gates whether `DangerFullAccess` is even permitted.

**Shell snapshots** (`shell_snapshot_sandbox.rs:116`): pre-warmed, sandboxed shell environments so `exec_command` doesn't pay sandbox+shell init per call. Prewarmed at turn start (`tasks/regular.rs`).

---

## 8. Retry and error recovery

Covered in §2, plus:

- `ModelClientSession` is **turn-scoped** (`client.rs:282-312`): caches the WebSocket connection and the `x-codex-turn-state` sticky-routing token. Fresh session per turn — reusing across turns would leak routing state.
- Retry budget: `stream_max_retries` from provider info (`model-provider-info/src/lib.rs:506`), hard-capped.
- Server `retry-after` advice honored (`responses_retry.rs:88-94`); "Changing transport must not bypass the server's retry deadline."
- Content-filter errors get special handling: a guidance fragment is recorded into history before retry (`responses_retry.rs:63-80`).

---

## 9. Compaction (`core/src/compact.rs`, `session/async_compaction.rs`)

- `run_inline_auto_compact_task` (`compact.rs:118`): runs the summarization prompt (`SUMMARIZATION_PROMPT`, overridable via `config.compact_prompt`) as a **compact task** — a sub-turn with its own metadata (`CompactionTrigger::Auto`, `CompactionPhase`).
- `build_compaction_replacement_history` (`compact.rs:85`): after summarizing, history is rebuilt as **prefix (initial context) + compacted summary + fresh world-state context** (`assemble_compaction_history`, `compact.rs:97`). The world state (git status, cwd, env) is re-injected verbatim — only the *conversation* is summarized, never the environment facts.
- `insert_initial_context_before_last_real_user_or_summary` (`compact.rs:651`): placement rule keeps the summary anchored before the last real user message.
- **Async compaction** (`session/async_compaction.rs`): compaction can run *in the background* (`maybe_start` at PreTurn/MidTurn/PostTurn) while the turn continues; `take_ready` picks up the finished summary. The turn never blocks on compaction.
- Token-budget mode (`session/token_budget.rs`): an alternative to summarization — hard reset when the budget is hit.

---

## 10. Prompt construction details

- `base_instructions` from `sess.get_prompt_base_instructions()` (`turn.rs:1724`) — assembled per turn.
- `parallel_tool_calls: true` always advertised (`turn.rs:1680`); runtime gates actual parallelism.
- `incremental_tools` mode: tools sent incrementally, base instructions emptied — for constrained windows.
- History via `sess.clone_history().await.for_prompt(input_modalities)` — the full `ResponseItem` history is projected to the model's input modalities each request.

---

## 11. Five non-obvious design decisions worth porting to a Go harness

### 1. The RwLock parallel gate (tools/parallel.rs:51,213-217)
One `Arc<RwLock<()>>` is the entire scheduler: parallel-safe tools take `.read()`, unsafe tools take `.write()`. No worker pool, no semaphore counting, no dependency graph. In Go: a single `sync.RWMutex` around tool execution — `RLock` for `IsConcurrencySafe()` tools, `Lock` otherwise. Trivially portable, and strictly better than "run all concurrently" or "run all sequentially."

### 2. Approval derived from sandbox policy, and allow-rules can't escalate sandbox (tools/sandboxing.rs:196,249)
`default_exec_approval_requirement` computes the approval need from the *filesystem sandbox kind*, not from command regexes. And `sandbox_override_for_first_attempt` enforces: "a command allow rule does not authorize removing filesystem restrictions" — only an explicit, approved escalation widens the sandbox. **Why:** it kills the entire class of "allow-list bypasses sandbox" bugs. In Go: make the approval decision a function of (sandbox mode, command classification), and never let a sticky "always allow" widen the sandbox.

### 3. Canonicalized approval cache keys via real shell parsing (command_canonicalization.rs:14)
Approval cache keys are canonicalized with an actual shell parser: `bash -lc "ls"` ≡ `/bin/bash -lc "ls"`. Complex scripts get exact-text keys under a `__codex_shell_script__` prefix. **Why:** naive string-keyed "always allow" is both annoying (re-prompts for trivial wrapper differences) and unsafe (different strings, same command). In Go: normalize `bash -lc` wrappers before sticky-key computation — Takumi's `normalizeCmd` should unwrap shell wrappers.

### 4. Exec-policy with mandatory heuristics fallback (execpolicy/src/policy.rs:225)
`Policy::check(cmd, heuristics_fallback)` — the policy engine *requires* a fallback function for unmatched commands; it can never return "no opinion." **Why:** eliminates the fail-open vs fail-closed ambiguity that plagues every hand-rolled policy. Every command gets a decision, and the fallback is injectable (heuristic now, model later). In Go: `Check` should take or close over a fallback decider instead of defaulting unmatched commands to Allow.

### 5. Async (background) compaction that never blocks the turn (session/async_compaction.rs, turn.rs:420)
Compaction is kicked off with `maybe_start` at PreTurn/MidTurn/PostTurn and picked up with `take_ready` — the turn proceeds while summarization runs. Plus the history rebuild keeps **world-state verbatim** and only summarizes conversation (`compact.rs:85-110`). **Why:** compaction is the #1 latency spike in long sessions; doing it off the critical path and never summarizing environment facts (which are cheap to re-read and dangerous to hallucinate) is the right split. In Go: run compaction in a goroutine, swap history atomically when ready; always re-inject fresh env facts rather than trusting the summary.

---

## 12. What Codex does better than Claude Code / opencode

1. **Fewer, deeper tools.** No read/write/edit/grep/glob — everything through `exec_command` (PTY sessions) + `apply_patch`. All safety investment concentrates on one surface (sandbox + exec policy) instead of being spread across six tools. Claude Code and opencode both maintain parallel tool-specific permission logic.
2. **Real OS sandboxing as the primary boundary** (Seatbelt/bubblewrap/Landlock), with the approval system *derived from* the sandbox policy — not the other way around. Claude Code's sandbox is newer and less central; opencode has none.
3. **The orchestrator pipeline** (approval → sandboxed attempt → escalation attempts) is a single choke point every tool passes through, with `ToolError::Rejected` as a typed failure. Cleaner than per-tool approval checks.
4. **Persistent PTY shell sessions** (`exec_command` + `write_stdin`) — the model can run a dev server, watch logs, and interact. Neither Claude Code nor opencode has first-class interactive shell sessions.
5. **Transport fallback** (WebSocket → HTTPS) and **unbounded connection retries** with backoff — built for flaky networks. opencode/Claude Code retry but don't degrade transport.
6. **Approval cache keyed by canonicalized commands** — the shell-parser canonicalization is something neither competitor does; both use raw strings.

## 13. Honesty notes / gaps

- I traced the turn loop, dispatch, approval, policy, sandbox selection, retry, and compaction at the source level, but did not trace every tool handler (e.g., multi-agent internals) or the Guardian reviewer internals.
- `codex-rs` is a huge workspace (100+ crates); claims are limited to the files actually read, cited above.
- Behavioral claims (e.g., exact approval dialog UX) are inferred from code, not from running the CLI.
