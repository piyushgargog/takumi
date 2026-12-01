# Claude Code TUI — Visual Design Spec

**Sources:** static analysis of `@anthropic-ai/claude-code` v2.1.300 shipped binary (`~/workspace/cc-re/strings.txt`),
live PTY captures documented by third parties, and the community-maintained Claude Code design system.
**Purpose:** visual facts to reimplement a similar-looking terminal UI. Interface facts only — no code reproduced.

---

## 1. Color system

### Semantic tokens (not raw colors)
Claude Code styles everything through semantic tokens resolved per theme. Observed token names in the binary:

`claude` · `permission` · `warning` · `error` · `suggestion` · `subtle` · `remember` ·
`success` · `inactive` · `text` · `inverseText` · `planMode` · `ide` · `bashBorder` ·
`promptBorder` · `clawd_body` · `clawd_background` · `diffAdded` · `diffRemoved` ·
`diffAddedDimmed` · `diffRemovedDimmed` · `diffAddedWord` · `diffRemovedWord` ·
`fastMode` · `effortUltra` · `briefLabelYou` · `briefLabelClaude` · `rate_limit_fill` · `rate_limit_empty`

Each token also has a `*Shimmer` variant (used for animated/shimmering text).

### Dark theme (default) — exact values from binary

| Token | Value | Hex |
|---|---|---|
| `claude` (brand orange) | rgb(215,119,87) | `#D77757` |
| `claudeShimmer` | rgb(235,159,127) | `#EB9F7F` |
| `permission` | rgb(177,185,249) | `#B1B9F9` (periwinkle) |
| `planMode` | rgb(72,150,140) | `#48968C` |
| `text` | rgb(255,255,255) | `#FFFFFF` |
| `subtle` | rgb(80,80,80) | `#505050` |
| `inactive` | rgb(153,153,153) | `#999999` |
| `suggestion` / `remember` | rgb(177,185,249) | `#B1B9F9` |
| `success` | rgb(78,186,101) | `#4EBA65` |
| `error` | rgb(255,107,128) | `#FF6B80` |
| `warning` | rgb(255,193,7) | `#FFC107` |
| `diffAdded` | rgb(34,92,43) | `#225C2B` |
| `diffRemoved` | rgb(122,41,54) | `#7A2936` |
| `diffAddedDimmed` | rgb(71,88,74) | `#47584A` |
| `diffRemovedDimmed` | rgb(105,72,77) | `#69484D` |
| `diffAddedWord` | rgb(56,166,96) | `#38A660` |
| `diffRemovedWord` | rgb(179,89,107) | `#B3596B` |
| `bashBorder` | rgb(255,0,135) | `#FF0087` (hot pink!) |
| `promptBorder` | rgb(136,136,136) | `#888888` |
| `clawd_body` | rgb(215,119,87) | `#D77757` |
| `fastMode` | rgb(255,120,20) | `#FF7814` |

### Light theme — exact values from binary

| Token | Value | Hex |
|---|---|---|
| `claude` | rgb(215,119,87) | `#D77757` (same brand orange) |
| `text` | rgb(0,0,0) | `#000000` |
| `subtle` | rgb(175,175,175) | `#AFAFAF` |
| `permission` | rgb(87,105,247) | `#5769F7` |
| `success` | rgb(44,122,57) | `#2C7A39` |
| `error` | rgb(171,43,63) | `#AB2B3F` |
| `warning` | rgb(150,108,30) | `#966C1E` |
| `diffAdded` | rgb(105,219,124) | `#69DB7C` |
| `diffRemoved` | rgb(255,168,180) | `#FFA8B4` |

### ANSI-only themes
6 themes total: `dark`, `light`, `dark-daltonized`, `light-daltonized`, `dark-ansi`, `light-ansi`.
ANSI mapping: `claude`→redBright, `permission`→blue, `planMode`→cyan, `subtle`→blackBright, etc.

### Community-confirmed brand values
- "Claude Orange" (marketing/design system): terracotta `#C15F3C`
- `#da7756` extracted directly from the CLI binary (used for stats sparkline blocks)
- Terminal surface: warm-black `#161513`
- ANSI accents: green `#5A8E5A`, red `#C44141`, yellow `#C99B2C`, blue `#3F7CAC`, cyan `#4F9A99`

### Styling patterns
- `dimColor` used aggressively for secondary text — the main visual hierarchy device
- `bold` for emphasis, `italic` for hints/instructions
- Brand color (`claude`) used sparingly: logo, key highlights, prompt glyph
- No gradients, no emoji in the TUI itself

---

## 2. Layout

### Overall structure (top → bottom)
1. **Welcome box** (session start only)
2. **Transcript** — scrolling conversation: user messages, assistant text, tool calls
3. **Status/task area** — todos, background tasks (above input)
4. **Permission dialog** — appears at bottom when approval needed
5. **Input box** — always at bottom; prompt line `❯` with placeholder

### Welcome screen
- Rounded box-drawing frame: `╭─── Claude Code v2.1.218 ───...╮`
- Two columns inside:
  - **Left:** "Welcome back {name}!", pixel-art Claude mark, dim lines with model info
    (`Opus 4.8 (1M context)`), org name, cwd
  - **Right:** "Tips for getting started", divider, "What's new" bullets, `/release-notes for more`
- Below the box: warning lines like `⚠ 1 MCP server needs authentication · run /mcp`
- Full ASCII-art variant (mascot "Clawd"): Unicode block characters (`█▓▒░`), fixed **58 chars wide**,
  dot-separator lines (`...` × 58), version shown dimmed, brand color for title

### Prompt / input
- `❯ <your prompt text>` on its own line, under a horizontal rule
- Placeholder rotates: `Type something…`, `Try "refactor <filepath>"`, `Try "how does setup.test.ts work?"`
- Border color: `promptBorder` (gray `#888888`)
- `ctrl+j` newline, `up/down` history, `ctrl+r` history search, `ctrl+_` undo, `ctrl+s` stash

### Status bar
- User-customizable `statusLine` via shell command
- TUI state shows: model + permission mode + token/context usage + vim mode
- Context visualized via `/context` as a colored grid

---

## 3. Tool call rendering

### Tool call marker
```
⏺ Bash(rm test-file.txt)
⎿  Waiting...
```
- `⏺` (U+23FA) + `ToolName(args)` on one line — bold tool name
- `⎿` (U+23BF) + two spaces, indented result line
- While running: `⎿  Waiting...`
- Resolves to: `⎿  <result>` or `⎿  Interrupted · What should Claude do instead?`

### Titles per tool (permission dialog headers)
`Bash command` · `Read file` · `Edit file` · `Create file` · `Fetch` · `Ready to code?` (plan)

### Bash output
- Bash tool border uses `bashBorder` = hot pink `#FF0087`
- Command shown with description line (e.g. `rm test-file.txt` / `Delete test-file.txt`)

### Diff rendering (Edit)
- Unified-diff style with `diffAdded`/`diffRemoved` colors
- Word-level highlighting: `diffAddedWord`/`diffRemovedWord` (brighter)
- Dimmed variants for context lines
- Truncation message: `(The rest of this diff was cut: it did not fit in the prompt.)`
- Fallback: `(part of the diff is unavailable)`
- Dashed horizontal borders (top/bottom only) for code preview boxes, `borderColor="subtle"`

---

## 4. Permission dialog (exact layout)

```
────────────────────────────────────────  ← full-width rule (U+2500)
 Bash command

   rm test-file.txt
   Delete test-file.txt
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌  ← dashed rule (U+254C) around preview
 <preview: command / numbered diff / url+prompt / Read(path) / plan>
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌

 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, and don't ask again for: npm test *
   3. No

 Esc to cancel · Tab to amend · ctrl+e to explain
```

Rules:
- Dialog occupies the **bottom portion** of the screen, opened by a full-width `─` separator
- Title = tool header (`Bash command`, `Edit file`, `Create file`, `Read file`, `Fetch`, `Ready to code?`)
- Details indented; preview wrapped in `╌` dashed rules
- Question variants: `Do you want to proceed?`, `Do you want to make this edit to notes.txt?`
- Options are a **select menu** (not text input): `❯` caret on highlighted, Enter or digit selects
- Option 2 is scope-aware: `Yes, and don't ask again for: <scope>` / `Yes, and always allow access to <dir>/ from this project` / `Yes, and switch to auto mode`
- Footer variants: `Esc to cancel · Tab to amend`, `Esc to cancel`, `ctrl+g to edit in VS Code`, none (WebFetch)
- `Tab` = amend (edit the command before approving), `ctrl+e` = explain
- Border color: `warning` semantic token for the dialog

---

## 5. Spinner / working indicator

- **Not** braille dots in the main TUI — uses `✽`/`✻` glyph + whimsical gerund + elapsed + tokens:
  ```
  ✽ Leavening... (3s · ↓ 138 tokens)
  ✻ Cogitated for 8s
  ✽ Boondoggling...
  ✽ Churned for 1m 27s
  ```
- Verbs are random per session from a ~150-word list in the binary:
  `Accomplishing, Boondoggling, Julienning, Leavening, Meandering, Churned, Cogitated,
  Beboppin', Flibbertigibbeting, Prestidigitating, Razzle-dazzling, Saut\u00e9ing, ...`
  (user-configurable via `spinnerVerbs` setting)
- Special modes: `Compacting conversation`, `Running PreCompact hooks…`, `thinking with high effort`
- Contextual tips rotate underneath: `Tip: Use /memory to view and manage Claude memory`
- Braille spinner (`⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏`, 80ms, yellow) exists in component library
- Retry states shown in spinner: `retrying`, `stalled`, `low_priority_waiting`

---

## 6. Todo display

- `Ctrl+T` toggles the task list view
- Tasks appear **in the status area** with indicators for pending / in progress / complete
- Shows up to 5 tasks at a time; ask Claude for the full list
- Todo item shape: `content`, `status` (`pending`|`in_progress`|`completed`), `activeForm`
  (present-tense label shown while in progress, e.g. `Fixing the parser · 1/3`)
- Markdown GFM checkboxes (`- [ ]` / `- [x]`) render as real checkboxes in output

---

## 7. Slash command menu

- `/` triggers an autocomplete menu (`command_menu` in binary)
- Each entry: name + description (60+ commands documented in research-claude-code-tui.md)
- Selectable via keyboard; descriptions shown dimmed next to names

---

## 8. Symbols & Unicode inventory

```
✔  tick (green, success)      ✘  cross (red, error)
ℹ  info                        ⚠  warning
❯  pointer (selections, prompt) ●  bullet
…  ellipsis                     ›  small pointer
▲▼ triangles                    ◉◯ radio on/off
☒☐ checkboxes                   ─│┌┐└┘ box drawing
╭╮╰╯ rounded corners            █▓▒░ blocks (art, charts)
⏺  tool call marker (U+23FA)    ⎿  result indent (U+23BF)
⏿  hook/cmd prefix (U+23BF alt) ✽✻ spinner glyphs
╌  dashed rule (U+254C)          ─  full rule (U+2500)
·  separator in footers/stats
```

---

## 9. Distinctive visual signatures (what makes it recognizably "Claude Code")

1. **Terracotta orange `#D77757`** as the single brand accent on dark terminals
2. **`⏺ Tool(args)` + `⎿  result`** transcript pattern — the most recognizable element
3. **Whimsical spinner verbs** (`Boondoggling...`, `Julienning...`) with elapsed+token counter
4. **Bottom-anchored permission dialog** with `─` rule, `╌` preview box, numbered `❯` options
5. **`❯` prompt glyph** under a horizontal rule
6. **Aggressive dimming** — secondary info is always `dimColor`, creating the calm hierarchy
7. **58-char ASCII mascot** welcome art with dot separators
8. **Hot pink `#FF0087` Bash borders** (surprising accent, very distinctive)
9. **Periwinkle `#B1B9F9`** for permission/suggestion elements on dark theme
10. **Sentence case everywhere**; slash commands verbatim; no emoji in TUI

---

## 10. Implementation notes for Takumi

- Use semantic color tokens (map to lipgloss styles), not hardcoded colors — enables theme switching later
- The `⏺`/`⎿` pattern is cheap to implement and instantly gives the "Claude Code feel"
- Permission dialog: bottom-anchored block, `─` opener, `╌` preview box, `❯` select menu
- Spinner: pick random verb per run, show `✽ {Verb}... ({elapsed} · ↓ {tokens} tokens)`
- Diffs: green/red backgrounds with brighter word-level highlights, dimmed context
- Welcome: rounded box with two columns (greeting+model info | tips), or ASCII mascot variant
- Input: `❯` prompt, `promptBorder` gray border, rotating placeholders
