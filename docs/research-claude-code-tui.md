# Claude Code TUI — UI/UX Research (from shipped binary v2.1.300)

**Source:** static analysis of `@anthropic-ai/claude-code` shipped Bun binary (`~/workspace/cc-re/`).
**Purpose:** UI/UX facts to inform Takumi's TUI design. Interface facts only — no code reproduced.

---

## 1. Slash commands (complete list with descriptions)

Format in binary: `{type:"local-jsx"|"prompt"|"local", name:"...", aliases:[...], description:"..."}`.
Descriptions below are verbatim from the binary.

### Session / context
| Command | Aliases | Description |
|---|---|---|
| `/clear` | — | "Start a new session with empty context; previous session stays on disk (resumable with /resume)" |
| `/compact` | — | "Free up context by summarizing the conversation so far" |
| `/autocompact` | — | "Set how full the context gets before auto-summarizing" |
| `/context` | — | "Visualize current context usage as a colored grid" |
| `/resume` | — | "Resume a previous conversation" |
| `/branch` | — | "Create a branch of the current conversation at this point" |
| `/fork` | — | "Copy this session into a new background session and keep working here" (also: "Spawn a background agent that inherits the full conversation") |
| `/rename` | `name` | "Rename the current conversation" |
| `/export` | — | "Export the current conversation to a file or clipboard" |
| `/recap` | — | "Generate a one-line session recap now" |
| `/exit` | — | (quit) |
| `/stop` | — | "Stop this background session; transcript and worktree are kept" |

### Model / mode
| Command | Aliases | Description |
|---|---|---|
| `/model` | — | "Set model for new sessions from this window (not saved)" |
| `/plan` | — | "Enable plan mode or view the current session plan" |
| `/effort` | — | "Set effort level for model usage" |
| `/brief` | — | "Toggle brief-only mode" |
| `/focus` | — | "Toggle focus view: just your prompt, summary, and response" |
| `/advisor` | — | "Let Claude consult a stronger model at key moments" |
| `/init` | — | "Initialize a new CLAUDE.md file with codebase documentation" (variant: "Initialize new CLAUDE.md file(s) and optional skills/hooks with codebase documentation") |
| `/ultraplan` | — | "A cloud session drafts a plan you can edit and approve" |
| `/ultrareview` | — | "Find and verify bugs in your branch using a cloud session" |

### Permissions / config
| Command | Aliases | Description |
|---|---|---|
| `/permissions` | `allowed-tools` | "Manage allow and deny tool permission rules" |
| `/config` | — | "Open settings" |
| `/hooks` | — | "View hook configurations for tool events" |
| `/mcp` | — | "Manage MCP servers" |
| `/memory` | — | "Edit CLAUDE.md files and memory settings" |
| `/plugin` | `plugins`, `marketplace` | "Manage Claude Code plugins" |
| `/keybindings` | — | "Open your keyboard shortcuts file" |
| `/theme` | — | "Change the theme" |
| `/color` | — | "Set the prompt bar color for this session" |
| `/tui` | — | "Set the terminal UI renderer (default \| fullscreen)" |
| `/scroll-speed` | — | "Adjust mouse wheel scroll speed" |
| `/privacy-settings` | — | "View and update your privacy settings" |
| `/import` | — | "Import config from another AI coding agent" |

### Status / usage
| Command | Aliases | Description |
|---|---|---|
| `/status` | — | "Show Claude Code status including version, model, account, API connectivity, and tool statuses" |
| `/usage` | `cost`, `stats` | "Show session cost, plan usage, and activity stats" |
| `/usage-credits` | — | "Configure usage credits or request them from your admin when you hit a limit" |
| `/doctor` | — | "Check the health of your Claude Code installation. Reads settings files in the current directory without a trust prompt." |
| `/version` | — | "Print the version this session is running (not what autoupdate downloaded)" |
| `/upgrade` | — | "Upgrade to Max for higher rate limits and more Opus" |
| `/rate-limit-options` | — | "Manage usage limits and upgrade options" |
| `/insights` | — | "Generate a report analyzing your Claude Code sessions" |

### Working directory / background
| Command | Aliases | Description |
|---|---|---|
| `/add-dir` | — | "Add a new working directory" |
| `/cd` | — | "Move this session to a new working directory" |
| `/background` | `bg` | "Send this session to the background and free the terminal" |
| `/tasks` | `bashes` | "View and manage everything running in the background" |
| `/teleport` | — | "Send this session to the cloud, or resume one from claude.ai" |
| `/session` | `remote` | "Show cloud session URL and QR code" |
| `/subtask` | — | "Send a subagent off with your full context; its result comes back here" |
| `/list-agents` | `peers` | "List subagents, teammates, and other Claude sessions you can message" |

### Misc
| Command | Aliases | Description |
|---|---|---|
| `/help` | — | "Show help and available commands" |
| `/copy` | — | "Copy Claude's last response to clipboard (or /copy N for the Nth-latest)" |
| `/bug` | — | "Report a bug or share your conversation" |
| `/feedback` | — | "Send feedback to Anthropic or report a bug" |
| `/btw` | — | "Ask a quick side question without interrupting the main conversation" |
| `/goal` | — | "Set a goal Claude checks before stopping" |
| `/login` / `/logout` | — | auth |
| `/ide` | — | "Manage IDE integrations and show status" |
| `/skills` | — | "List available skills" |
| `/skill-doctor` | — | "Show which loaded skills are unused and costing context" |
| `/security-review` | — | "Complete a security review of the pending changes on the current branch" |
| `/autofix-pr` | — | "Monitor and autofix any issues with the current PR" |
| `/daemon` | — | "Manage background services and routines" |
| `/loops` | — | "List, create, and delete loops" |
| `/voice` | — | "Toggle voice mode" |
| `/chrome` | — | "Open Claude in Chrome settings" |
| `/wellbeing` | `breaks`, `break-reminder`, `downtime` | "Configure optional break reminders and quiet-hours nudges" |
| `/powerup` | — | "Discover Claude Code features through quick interactive lessons" |

Notable: `/agents` is marked "(removed)". `/vim` exists as a setting (vim mode toggle), not a slash command in the list.

---

## 2. Status bar / status line

- Claude Code has a **user-customizable status line** (`statusLine` setting): users can configure it from a shell command ("Configure my statusLine from my shell PS1 configuration", "Custom status line display configuration").
- The TUI state carries: `statusLine`, `tokenUsage`, `permissionMode`, `vimMode`, `mainLoopModel`, model, and workspace git info.
- The input prompt bar color is settable per session (`/color`: "Set the prompt bar color for this session").
- Context usage is visualized separately via `/context`: "Visualize current context usage as a colored grid".

**Design takeaway:** status line shows model + permission mode + token/context usage; it's pluggable (shell command), not hardcoded.

---

## 3. Tool call rendering

- Tool permission prompts use a **card UI**: file tools show a card titled `"Read file"` / `"Edit file"` with the question "Do you want to proceed?" and a `tool-use-line` content block showing the tool invocation.
- Diffs: edit/file-change views show line diffs; truncated with "(The rest of this diff was cut: it did not fit in the prompt.)" and "(part of the diff is unavailable)" fallbacks.
- Box-drawing characters (`─`, `│`) are used for tree/list UI chrome (e.g. `── mocks/`, `── CLAUDE.md ──` section dividers).
- Background task indicator: `"In progress ─ ${n} ${decision} open"` banner style.

---

## 4. Permission dialog

The permission question component (`question`, default text **"Do you want to proceed?"**) renders options with labels/values. Observed option labels:

- `"Yes"` (value `"yes"`, feedback type `accept`)
- `"No"` (value `"no"`, feedback type `reject`)
- `"Yes, and don't ask again for "` + scope — with variants:
  - `"Yes, and don't ask again for <commands>"` (in a project)
  - `"Yes, and don't ask again for <tool> in any project (user settings)"`
  - `"Yes, and always allow access to "` (domain-scoped)
- `"Go back"` (value `"no"`)
- `"No, keep planning"` (plan-mode variant)
- `"No ─ ask me before each command"`
- `"Allow"` / `"No"` for MCP server prompts (`"Use this MCP server"`)
- Free-form input variant: `label:"Yes"`, `placeholder:"and tell Claude what to do next"` — the "Yes + give feedback/instructions" option.
- `"Don't ask me again"` (value `"never"`) for notification-style prompts.

Permission modes are cycled with a keybinding: "to cycle permission modes. Each mode changes how much Claude asks before acting". Modes: `default`, `acceptEdits`, `dontAsk`, `auto`, `plan`, `bypassPermissions`.

Plan-mode gating message: "This makes a lasting change during plan mode, so only you can approve this." / `" Entered plan mode"` / `" Exited plan mode"` / `" You are in plan mode."`

---

## 5. Todo list rendering

- Toggle: `ctrl+t` → `app:toggleTodos`.
- Todo states observed as strings: `"Pending"`, `"In progress"`, `"Completed"`.
- No emoji checkbox glyphs found in the binary strings for todos (they're likely rendered via UI components, not string literals); the state machine is the three states above.

---

## 6. Colors / styling / themes

- `/theme`: "Change the theme". Theme setting supports `"dark"`, `"light"`, and system (`"dark":"light"` toggle strings, `data-theme` attributes).
- Warning color used for permission questions (`color:"warning"` on "Do you want to proceed?").
- `dimColor` for secondary text.
- Bold rendering for emphasized spans in dialogs.
- Box-drawing dividers (`─`) for section separation.

---

## 7. Input box

- Main input placeholder: **`"Type something…"`**.
- Other observed placeholders: `"Tell Claude what to change"`, `"and tell Claude what to do differently"` (permission feedback), `"Search settings…"`, `"Filter history…"`.
- Newline handling is platform/keybinding aware: `"shift + ⏎ for newline"`, or `"\\" + ⏎`, or `"\\\\" + ⏎` depending on terminal (`pDe()`/`gGr()` checks).
- `ctrl+j` = newline in chat input; `up`/`down` = history previous/next; `ctrl+_` = undo; `ctrl+r` = history search.
- Vim mode exists (`isVimModeEnabled`, `editorMode:"normal"`).
- `ctrl+s` = chat stash, `ctrl+b` (twice?) related bindings exist.

---

## 8. Keyboard shortcuts (from keybinding registry)

| Keys | Action |
|---|---|
| `ctrl+c` | interrupt (hardcoded, cannot be rebound) |
| `ctrl+d` | exit app |
| `ctrl+t` | toggle todos |
| `ctrl+o` | toggle transcript |
| `ctrl+e` | transcript: show all |
| `ctrl+r` | history search |
| `ctrl+j` | newline in input |
| `ctrl+_` | undo |
| `ctrl+s` | chat stash |
| `escape` | cancel / exit current view |
| `ctrl+y` | default to newer model |
| `meta+t` | thinking toggle |
| `up`/`down` | history prev/next, confirmation prev/next |

Transcript mode: `q` or `escape` or `ctrl+c` exits; it's a separate list view of the conversation.

---

## 9. Other distinctive UX elements

- **Transcript mode** (`ctrl+o`): a full-screen list view of the conversation, separate from the main chat.
- **Focus view** (`/focus`): "just your prompt, summary, and response" — distraction-free rendering.
- **TUI renderer setting** (`/tui`): "Set the terminal UI renderer (default \| fullscreen)".
- **Permission mode cycling** via keybinding, with on-screen explanation of what each mode changes.
- **Auto-approve persistence note**: "A yes holds for this folder until /clear or Claude Code restarts."
- **Background sessions** are first-class: `/background`, `/tasks` ("View and manage everything running in the background"), session teleport to cloud with QR code.
- **Plan mode** has explicit enter/exit messaging and stricter approval ("only you can approve this").
- **Break reminders / wellbeing**: `/wellbeing` configures "optional break reminders and quiet-hours nudges".
- **Voice mode** toggle (`/voice`); **Claude FM lo-fi radio** (`/radio`) — playful touches.
- **Stickers** (`/stickers`: "Order Claude Code stickers") — brand playfulness.

---

## 10. Design takeaways for Takumi's TUI

1. **Slash command palette parity**: implement `/help`, `/clear`, `/compact`, `/config`, `/model`, `/permissions`, `/status`, `/usage` (cost), `/init`, `/doctor`, `/resume`, `/review`-equivalent, `/mcp`, `/hooks`, `/theme`, `/exit` with the same descriptions where sensible.
2. **Permission dialog**: 3-tier options — "Yes" / "Yes, and don't ask again for <scope>" / "No" + free-text "tell Claude what to do differently". Scope-aware "don't ask again" (project vs user settings).
3. **Status line**: model + permission mode + context %; make it customizable later.
4. **Keyboard shortcuts**: `ctrl+o` transcript, `ctrl+t` todos, `ctrl+r` history search, `ctrl+c` interrupt, `esc` cancel — match these.
5. **Tool cards**: file tools render as titled cards ("Read file"/"Edit file") with diff preview, not just log lines.
6. **Permission modes** as a first-class cycling concept (auto/plan/acceptEdits/dontAsk), not just a config flag.
7. **Input**: `ctrl+j` newline, `up/down` history, placeholder "Type something…".
