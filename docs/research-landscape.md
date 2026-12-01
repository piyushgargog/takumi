# Research: Harness landscape, mystery terms, Antigravity (agent report, 2026-10-15)

## Open-source harness comparison

| Harness | Language | Agent loop style | Tools | Providers | Interface |
|---|---|---|---|---|---|
| **aider** (~42k★, Apache 2.0) | Python | Conversational pair-programming: describe change → model edits → lint/tests run → auto-commit each change | tree-sitter repo map, SEARCH/REPLACE diff + whole-file edits, shell, web fetch | 100+ providers, incl. local Ollama | Terminal REPL with slash commands |
| **Cline** (~70k★, Apache 2.0) | TypeScript | Autonomous loop; Plan (read-only) vs Act (mutating) modes; per-action approval cards | ~9 JSON-schema tools: read/write/edit, execute_command, browser, MCP, ask_followup_question, attempt_completion, new_task (subagents), hooks | Anthropic, OpenAI, OpenRouter, Bedrock, Gemini, Ollama/LM Studio | VS Code sidebar + CLI + headless CI; shadow-git checkpoints |
| **Roo Code** (Apache 2.0, Cline fork) | TypeScript | Cline loop + custom modes (Architect/Code/Ask/Debug, per-mode tool permissions) + Orchestrator/Boomerang subtasks | ~24 native tools; multi edit strategies; semantic code search (Qdrant) | Same as Cline + per-mode API profiles | VS Code sidebar + CLI |
| **Continue** (Apache 2.0) | TypeScript | Chat + Edit + Agent modes; explicit context-gather pass before each send | Context providers, file edit, terminal, MCP; Hub for shared configs | Model roles (chat/edit/apply/autocomplete/embed/rerank) across providers | VS Code/JetBrains sidebar; config.yaml |

Note: Roo considered legacy; Kilo Code is the active superset fork. Cline's per-action approval = gold standard for safe autonomous runs.

## Mystery terms identified

- **"Hermes agent" → NousResearch/hermes-agent (~90% confidence).** Self-improving CLI agent: persistent memory, automated skill creation from corrections, sandboxed execution via Unix-socket RPC, multi-platform (Telegram/Slack/Discord/WhatsApp), 300+ models. Warp lists it alongside Claude Code/Codex/Gemini CLI.
- **"ChatGPT dots" → OpenAI "Dots" (~95%, not a typo).** Announced at DevDay Sept 29–30 2026: always-on personal agents inside ChatGPT, each with own cloud computer + browser, GPT-6 Astra, 4,000+ app connections, background work + proactive approval pings, coding tasks (watch bugs, test fixes, submit PRs). Pro/Business Premium.

## Google Antigravity (closed source) — public features

- Launched Nov 18 2025 (public preview); Gemini 3 → now Gemini 4 Argon; VS Code-derived, closed.
- Triple surface: Editor + Agent Manager (parallel agents across workspaces) + integrated browser control (screenshots/recordings as evidence).
- Artifacts: every run emits auditable artifacts (plans, diffs, test reports); project memory/learning across sessions; hooks + scheduled tasks.
- Surfaces: desktop app, IDE, terminal CLI (`agy`), Python SDK. Multi-model (Gemini-centered + Claude + GPT-OSS).

## 5 feature ideas to steal (for Go CLI harness)

1. **Repo map + lint/test self-repair loop (aider)** — tree-sitter index for cheap whole-repo context; run linter/tests after every edit, feed failures back. Biggest correctness lever.
2. **Custom modes with per-mode autonomy (Roo)** — Architect/Code/Ask/Debug roles, scoped tool permissions, own approval posture; cheap model for planning, strong for coding.
3. **Boomerang subtasks, context-isolated (Roo/Kilo)** — orchestrator spawns child with fresh context, returns only summary; depth-1 guard.
4. **Per-action approval cards + git checkpoints (Cline)** — approval as per-tool policy; auto-snapshot working tree (shadow commit) before each mutation for instant revert.
5. **Model roles + artifacts/memory (Continue + Antigravity)** — route subtasks to models by role; persist runs as auditable artifacts; accumulate project memory/learnings (Hermes-style auto-skills).
