# opencode v2 Agent Loop — Technical Deep-Dive (2026-10-15)

I now have the complete trace. Here is the technical deep-dive.

---

# opencode v2 Agent Loop — Technical Deep-Dive

Repo: `/tmp/opencode-research` (v2.0.29). All claims verified against source; line numbers below.

## 0. One-turn map

```
Session.prompt() ──► inbox admit ──► coordinator.wake ──► drain()
  │                                                        │
  │ admission (session.ts:145)                     advanceToStep loop (llm.ts)
  │   reconcile → SessionPrompt.prepare                   │
  │   → admit → InboxEnqueued event                        ▼
  │                                              runStep() per step:
  └────────────────────────────────►  inbox.promote → prepareContext
                                       → compaction(auto) → build request
                                       → steps.attempt() → Outcome
```

## 1. Inbox admission: steer vs queue (exact code path)

**Entry** — `packages/core/src/session/session.ts:145` `Session.prompt()`:
1. `admission.reconcile({id, sessionID, type:"user", delivery})` — idempotency; first admission wins (`inbox.ts: reconcile`).
2. `SessionPrompt.prepare(...)` — fires plugin hook `session.prompt`, materializes attachments (20 MiB cap, `prompt.ts`), resolves skills. **Default delivery is `"steer"`** (`prompt.ts`: `delivery: input.delivery ?? "steer"`).
3. `admission.admit(...)` → publishes `SessionEvent.InboxEnqueued`; the projector `projectAdmitted` (`inbox.ts`) inserts one row into `SessionInboxTable` (`onConflictDoNothing` — double-admit is a `LifecycleConflict` defect, not a duplicate row).
4. `if (input.resume !== false) yield* execution.wake(sessionID)` — `resume:false` records input **without waking execution**.

**Item types** (`@opencode/schema/session-inbox`, re-exported `inbox.ts`): `user`, `synthetic`, `compaction`, `move`. **Delivery**: `"steer" | "queue"`.

**Drain admission** — `packages/core/src/session/runner/llm.ts`, `drain()`:
- `SessionInbox.nextPromotable(db, sessionID, "input")` — if nothing pending and not forced/continuing → `DrainResult.Complete()`.
- `nextPromotable` (`inbox.ts`): **steers always win** (FIFO by `enqueued_seq`); only when `promotable==="input"` does it also take one queued item.
- `advanceToStep()` calls `SessionInbox.serialized(sessionID, …)` — a **per-session KeyedMutex** — then `nextPromotable(db, sessionID, entering||!continuing ? "input" : "steer")`. Mid-work step boundaries use `"steer"`: `if (promotable==="steer" && pending.delivery==="queue" && !control) return DrainResult.Complete()` (`llm.ts`) — queued user input waits for idle; steers interrupt at the next step boundary.
- `SessionInbox.promote(db, bus, sessionID, scope)` publishes `InboxDelivered`; the projector `projectDelivered` **deletes the row** — the table is pending-only. If the head item is `compaction`/`move`, promote returns `undefined` so the runner handles the control item first. Subtle ordering rule in `pendingSteers`: **compaction is hoisted ahead of earlier steers** ("so their text stays verbatim after the checkpoint, not inside its summary"); a `move` is never crossed by compaction.
- `steer()`/`queue()` flip delivery via `InboxDeliveryChanged`; `cancel()` via `InboxCancelled`.

**Coordinator** — `run-coordinator.ts`: generic per-key serializer with a **doorbell** (`pendingWake`). `wake(key, scope)`: idle → start execution fiber; active → coalesce (`"input"` subsumes `"steer"`). `interrupt(key)`: stops the fiber, claims pending wakes. The drain loop re-runs while the doorbell is set — this closes the race between the last eligibility check and the idle transition.

## 2. System prompt + instruction assembly per step

**Content-addressed instructions** — `packages/core/src/session/instruction-state.ts`:
- Sources (built-ins, ambient discovery like `AGENTS.md`, selected-agent skill guidance, MCP guidance, API entries) are read → each value **SHA-256 hashed** (`Instructions.Hash`); `InstructionStateTable` stores `session_id, epoch_start, through_seq, initial_values, current_values` where values are `key → hash` maps; `InstructionBlobTable` stores `hash → value` (deduplicated).
- `observe()` diffs disk state vs stored → `commit()` publishes `InstructionsUpdated` with the delta **plus the rendered text frozen into the event** ("re-rendering it later would require the original Location-scoped instruction sources").
- `initial()` renders the **epoch baseline shown at the start of every model request**; `advanceEpoch()` resets the baseline at compaction. **An instruction epoch spans compactions.**
- `prepareContext` in `runStep` calls `InstructionState.prepare` — "a blocked initial instruction baseline must leave admitted input pending."

**Request assembly** — `llm.ts runStep`:
1. `context.select(sessionID)` → `prepareContext` → `context.load`.
2. `SessionModelRequest.baseTranscript({agent, model, tools, initial, messages})` builds `system` + `messages`.
3. `context.request.primary({…, system: transcript.system, messages, toolChoice, webSocket:"session", inputTokens})` → plugin hooks `session.context` / `session.compaction` / `session.generate` / `session.title` can transform the draft (`model-request.ts` `agentHook`).
4. Step cap: `stepLimitReached = agent.info.steps !== undefined && step >= agent.info.steps` → appends `MAX_STEPS_PROMPT` as an assistant message and sets `toolChoice:"none"` — "Keep tool definitions on the final Step to preserve the provider's cached prefix."

## 3. Streaming tool-call accumulation (`packages/ai`)

**Accumulator** — `packages/ai/src/protocols/utils/tool-stream.ts`:
- `State<K> = Partial<Record<K, PendingTool>>` — sparse map keyed by the **provider's stream-local identifier**: numeric content index for OpenAI Chat / Anthropic / Bedrock, string `item_id` for OpenAI Responses (`tool-stream.ts:14-24`).
- `PendingTool = { id, name, namespace, input /* raw JSON string, not parsed */, providerExecuted?, providerMetadata? }`.
- Event sequence per call: `tool-input-start` → `tool-input-delta…` (each delta carries a lazy `get input()` that parses the partial JSON via `partial-json.ts`) → `tool-input-end` → `tool-call` (full `parseToolInput`) or `tool-input-error`.
- Verbs match protocol grammars: `start` (Anthropic `content_block_start`), `appendOrStart` (OpenAI Chat: id/name may arrive only on the first delta for an index), `append`/`appendExisting`, `finish` (per-tool stop), `finishWithInput` (Responses repeats final args on `output_item.done` — final value wins), `finishAll` (OpenAI Chat has no per-tool stop; all finalize on terminal `finish_reason`).
- **Malformed local args → `tool-input-error`, never repaired.** `providerExecuted` (server-side tools like web_search): step.ts skips local execution; parse failure on provider-executed tools is a hard error.
- `LLMEvent.ToolCall` schema (`packages/ai/src/schema/events.ts:231`): `{type:"tool-call", id: ToolCallID, name, namespace?, input: Unknown, providerExecuted?, providerMetadata?}`.

**Consumption** — `step.ts:107-141`: `llm.stream(request, options).pipe(Stream.runForEach(event => …))`. On `tool-call` with `!event.providerExecuted`: push `{call, fiber}` to `toolRuns` and `Effect.forkScoped` a fiber running `executeTool(event)` → `toolOutput.truncate` → `publisher.toolExecution(id, name, outcome)`; `Tool.Error` → `publisher.failTool`. **The filesystem snapshot is forked concurrently while the provider request is in flight** (`step.ts:76` — "captured while the provider request is in flight instead of delaying it").

## 4. Concurrent dispatch and result serialization

- Each tool call runs in its own `Effect.forkScoped` fiber (`step.ts:123-138`); `interruptTools = Fiber.interruptAll(toolRuns.map(fiber))` (`step.ts:90`) on stream interrupt.
- Finalization runs inside `Effect.uninterruptibleMask` (`step.ts:143`): `Fiber.awaitAll` on tool fibers, then `classifyToolExits` (`step.ts:298`):
  - **Declines** (`Permission.DeclinedError`, `QuestionTool.CancelledError`) extracted from the typed error channel.
  - **Defects** (die) → `failure`; interrupts flagged separately.
- "Provider and tool fibers retain per-source order without a shared writer queue. A local execution starts only after its `Tool.Called` publication completes." (`step.ts:104-105`).
- **Tool result triple** (`tool/runtime.ts: execute`): `output` (schema-validated machine value for "Code Mode"), `content` (model-facing, normalized), `metadata` (compact JSON for tool-specific UI). Foreign typed failures are coerced to `Tool.Error` at this boundary ("A foreign typed failure would slip past every `catchTag("Tool.Error")` downstream and leave its call permanently unsettled" — `runtime.ts`).
- Execution order per call (`tool.ts:103-113`, `225-290`): plugin hook `tool.execute.before` (**the only hook that can fail pre-run**) → permission assert *inside the tool's own execute* → run → `tool.execute.after` → output normalization (images resized/omitted, `ToolOutput` truncation). Snapshot's `execute` resolves aliases and rejects tools not in the request's definitions.

## 5. Permission evaluation gating each tool call

- `Permission.evaluate(action, resource, ...rulesets)` (`permission.ts:68-76`): **last-match-wins** across flattened rulesets with wildcard matching on both action and resource; **no match → `{effect:"ask"}`** (fail-to-prompt); agent with no permissions → `missingAgentPermissions = [{action:"*",resource:"*",effect:"deny"}]`.
- `assert` flow (`permission.ts`): `denied()` (any resource → deny) → `BlockedError` (carries relevant rules + reason); else merge agent + session + **saved** (project-persisted "always allow") rules → any `ask` wins over `allow` → plugin hook `permission.evaluate` may override.
- `ask`: creates pending `Deferred`, publishes `Permission.Event.Asked`, awaits user reply. **Declines tunnel as defects** (`Effect.die(new DeclinedError())`) "so tools cannot catch them and turn a 'no' into model-visible output" — recovered at exactly one choke point, `SessionModelRequest.executeTool` (`model-request.ts:404-425`), which re-raises them as typed failures; `classifyToolExits` then surfaces them as step declines. Decline *with feedback* → `CorrectedError` stays typed → becomes model-visible `ToolFailure` so the model continues with the correction.
- `reply("reject")` **fails every pending request in the session** ("Feedback applies to the whole batch, so parallel asks don't end the step"). `reply("always")` + `request.save` persists to `PermissionSaved`, then re-evaluates other pendings and auto-approves newly-allowed ones.
- **Gating is per-tool, inside each tool's execute**, not central: `shell.ts:138` asserts with `action:"shell"` and **per-command resources parsed from the command** (`ShellParse.scan` → `parsed.commands[].resource`/`.save`); `edit.ts:275` asserts `action:"edit"`, `resources:[file]`, `save:["*"]`, with a **diff preview in metadata** for the approval dialog.

## 6. Retry: Retry vs Continue vs Compacted vs RecoverFull

**Outcome enum** (`step.ts:32-41`): `Completed{needsContinuation}`, `Retry{error, decision}`, `Continue{error, decision}`, `RecoverFull{}`, `Compacted{}`, `OutputLimit{needsContinuation}`.

**What is retryable** — `isRetryable` (`packages/ai/src/provider-error.ts:81`): `RateLimit`/`ProviderInternal` → true; `Transport` → true unless delivery was rejected (accepted + read-op still retries); `InvalidProviderOutput` → true iff `incomplete-stream`; `UnknownProvider` → true ("transient failures are exactly the ones that arrive in shapes no classifier anticipates"); `Authentication`/`QuotaExceeded`/`ContentPolicy`/`InvalidRequest`/`UnsupportedOperation`/`NoRoute`/`Timeout` → false. `x-should-retry` header overrides.

**Schedule** (`retry.ts`): exponential from 2s, capped 10s/gap, 10 recurs, jittered (~84s total); provider `retryAfterMs` honored but capped at **15 min** ("a hostile or buggy retry-after cannot stall a session"); timeouts capped at **3** retries. Plugin hook `session.retry` can override; `SessionEvent.RetryScheduled` published before sleeping.

**Branching** (`step.ts`):
- `Retry` (`step.ts:199-203`): `retry?.retry && !recorded.outputStarted` — "Retry state projects onto the existing assistant, even before it has produced output." Same `assistantMessageID` is reused (`llm.ts runStep`: `Retry` → `retry.wait(...)`, loop continues with the same ID).
- `Continue` (`step.ts:264-271`): `retry?.retry && outputStarted && no declines && !interrupted` — publishes synthetic `CONTINUE_AFTER_INCOMPLETE_STREAM` ("Continue from where you left off without repeating completed content") and mints a **new** `assistantMessageID`.
- `Compacted` (`step.ts:157-166`): provider `context-overflow` error **before any output started** + `recoverOverflow()` succeeds → compact, new message ID, `recoverOverflow=false` (one shot per step).
- `RecoverFull` (`step.ts:181-188`): `Transport` failure with `recovery: "retry-full"|"rotate-and-retry-full"` and `!outputStarted` → full request retry, `recoverContinuation=false`.
- `OutputLimit` (`step.ts:282`, `llm.ts` `OutputLimit` handler): `finish==="length"` → inspects last 3 messages; three consecutive assistant/`length` finishes → `StepFailedError("Response still truncated after two output token limit continuations")`; else synthetic `CONTINUE_AFTER_OUTPUT_LIMIT` ("Do not apologize, recap, or repeat yourself. Break the remaining work into smaller pieces.").
- `RESULT_MISSING` (`step.ts:64, 229`): "Parsers may leave unfinished calls without an execution event" → `failUnsettledTools(RESULT_MISSING, "hosted")`.

**Step-cap**: `agent.info.steps` reached → `MAX_STEPS_PROMPT` appended + `toolChoice:"none"` (definitions retained for cache prefix).

## 7. Compaction trigger and rolling summary

- Settings (`compaction.ts`): `{auto: true, keep: 15_000}` tokens verbatim; `SHRINK_STEPS=[0.7,0.5,0.35]`, `RESERVE_MIN=16_000`, `UNKNOWN_WINDOW=200_000`, `TOOL_OUTPUT_MAX_CHARS=1_250`.
- **Detection** (`compaction.ts: compact` + `due`): runs before every step (`llm.ts runStep`: `compaction.compact({reason:"auto",…})`). `due()` = `estimateContext(context) >= ceiling` where ceiling = model limit − buffer; skipped if the last message is already a completed compaction, or if the last measured prompt predates the last checkpoint. Overflow path: provider rejects → budget = `min(cap, estimate × 0.7)`.
- **Estimation** (`estimatePrompt`, `compaction.ts:880`): anchors on the last message with measured tokens (`measured = input + cache.read + cache.write + output + reasoning`); everything after the anchor is heuristically estimated; local tool results the provider never saw are counted as unmeasured.
- **Rolling checkpoint**: `splitConversation(messages, keep)` → older part summarized, newest `keep` tokens verbatim; published as **one user message**: `<conversation-checkpoint><summary>Sₙ</summary><recent-context>…</recent-context></conversation-checkpoint>`. Summaries chain (S₂ covers S₁ + older exchanges).
- **Summary template** (`SUMMARY_TEMPLATE`, `compaction.ts:104`): `## Objective, ## Requirements, ## Decisions, ## Work State (### Completed/Active/Blocked), ## Next Move, ## Relevant Files (≤15, most important first), ## Important Context`. Rules: terse single-line bullets, preserve exact paths/symbols/commands/error strings, carry forward only unanswered user questions verbatim, never mention compaction. A reply ignoring the template gets **one NUDGE retry** before failure.
- Native compaction (`model.compaction?.type === "native"`) bypasses summarization. Manual compaction arrives as an inbox control item. `settleStaleCompactions` marks orphaned `running` compactions failed on drain start (crash recovery).

---

## 5 non-obvious design decisions worth porting to a Go harness

1. **Declines tunnel as defects, recovered at one choke point.** Permission declines are raised with `Effect.die` so no tool wrapper, hook, or `catchTag("Tool.Error")` can accidentally convert "user said no" into model-visible text. Only `SessionModelRequest.executeTool` recovers them into typed step failures. In Go: model declines as a sentinel error type that bypasses normal error formatting (e.g., wrapped to skip `%v` rendering into tool results), recovered exactly once in the agent loop. This is the difference between "the model sees 'Error: denied'" (which it will argue with or route around) and a clean typed abort.

2. **Retry reuses the assistant message; Continue mints a new one — split on `outputStarted`.** Retrying before any output keeps the transcript clean (same message ID, no phantom turns); continuing after partial output gets a fresh message plus a synthetic "continue without repeating" nudge. Most harnesses retry uniformly and corrupt the transcript with half-turns. In Go: track `outputStarted bool` in the turn state and branch exactly like this.

3. **Snapshot forked concurrently with the provider request.** The filesystem snapshot (needed only before tools run) starts while the LLM streams, hiding its latency entirely. In Go: start the snapshot goroutine the moment the request is sent, `join` it lazily at first tool execution.

4. **Content-addressed instruction epochs.** Instructions are hashed, deltas diffed, blobs deduped; the epoch baseline is frozen and only advances at compaction. This makes "what was the model told?" deterministic and debuggable across sessions — and lets forks/retries reuse the baseline without re-reading sources. In Go: `map[key]sha256` + a blob store; publish the rendered baseline once per epoch.

5. **Batch reject: one "no" kills all parallel asks.** `reply("reject")` fails every pending permission request in the session with the same feedback, so N parallel tool calls don't produce N sequential dialogs. Combined with per-command `save` patterns on shell asserts (parsed, not raw strings) and diff-preview metadata on edit asserts, approvals stay both safe and non-annoying. In Go: the approver should resolve all in-flight prompts for the turn on a single reject, and persist "always allow" keyed by normalized command pattern, not the raw string.