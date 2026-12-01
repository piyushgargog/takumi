# Hermes Agent TUI — Visual Design Research

**Source:** https://github.com/NousResearch/hermes-agent (cloned to /tmp/hermes-re), TUI in `ui-tui/` (React 19 + custom Ink fork `@hermes/ink`).
**Purpose:** actionable visual details for a Bubble Tea (Go) TUI. Interface facts only.

---

## 1. Color scheme (exact values from `ui-tui/src/theme.ts`)

### Dark theme (default) — `DARK_SEEDS`
| Token | Hex | Role |
|---|---|---|
| `accent` | `#FFBF00` | Amber — primary brand accent |
| `primary` | `#FFD700` | Gold — brightest highlights |
| `bg` | `#101014` | Near-black background |
| `surface` | `#1a1a2e` | Navy surface (panels, overlays) |
| `border` | `#CD7F32` | Bronze — borders |
| `text` / `prompt` | `#FFF8DC` | Cornsilk — warm white text |
| `error` | `#ef5350` | Soft red |
| `ok` | `#4caf50` | Green |
| `warn` | `#ffa726` | Orange |
| `shellDollar` | `#4dabf7` | Blue (shell `$`) |
| `selection` | `#3a3a55` | Selection background |
| `activeRow` | `#333355` | Active row background |
| `statusGood` | `#8FBC8F` | Muted green |
| `statusWarn` | `#FFD700` | Gold |
| `statusBad` | `#FF8C00` | Dark orange |
| `statusCritical` | `#FF6B6B` | Light red |

### Diff colors (`DIFF_DARK`)
- `diffAdded`: `rgb(220,255,220)` (pale green wash)
- `diffRemoved`: `rgb(255,220,220)` (pale red wash)
- `diffAddedWord`: `rgb(36,138,61)` (strong green)
- `diffRemovedWord`: `rgb(207,34,46)` (strong red)

### Skins
9 built-in: `default`, `ares`, `mono`, `slate`, `daylight`, `warm-lightmode`, `poseidon`, `sisyphus`, `charizard`. YAML-based, live-preview via `/skin`. The `mono` skin is grayscale (screen-recording safe).

**What makes it beautiful:** the palette is *warm* — cornsilk text on near-black with gold/amber accents feels luxurious vs the cold blue/gray of most TUIs. The navy surface (`#1a1a2e`) gives depth. Bronze borders are unusual and distinctive.

---

## 2. Brand signatures (from `theme.ts` `BRAND`)

- **Icon:** `☤` (caduceus) — used in goodbye (`Goodbye! ☤`), branding
- **Prompt glyph:** `❯` (same as Claude Code)
- **Tool marker:** `┊` (vertical dotted line — distinct from Claude Code's `⏺`)
- **Help header:** `(^_^)? Commands` — kaomoji in the UI, playful
- **Welcome text:** `Type your message or /help for commands.`

---

## 3. Welcome screen (`banner.ts`, `components/branding.tsx`)

- **ASCII art logo:** "HERMES AGENT" in large block letters (`█` glyphs), ~100 chars wide
- **Gradient coloring:** each logo line mapped through a gradient `[primary, accent, border, muted]` — top lines gold, fading to bronze/muted at the bottom. Per-line color, not per-character.
- **Caduceus art:** a second ASCII art piece (the `☤` staff) with its own 15-line gradient
- Custom logos supported via rich markup (`[#hex]...[/]`)

**Takeaway:** a gradient-mapped ASCII logo is cheap in Bubble Tea (lipgloss per-line colors) and instantly makes the welcome feel premium.

---

## 4. Spinner / working indicator (`components/appChrome.tsx`)

Four styles (user-configurable via `/indicator`):
- **`kaomoji`** (default): rotating faces every 2.5s + rotating verb
  - Faces: `(｡•́︿•̀｡)` `(◔_◔)` `(¬‿¬)` `( •_•)>⌐■-■` `(⌐■_■)` `(´･_･`)` `◉_◉` `(°ロ°)` `( ˘⌣˘)♡` `ヽ(>∀<☆)☆` `٩(๑❛ᴗ❛๑)۶` `(⊙_⊙)` (12 total)
- **`emoji`**: emoji frames, 600ms interval
- **`ascii`**: `|/-\` frames, 100ms
- **`unicode`**: braille spinner, no verb (minimal)

Shows: **face + verb + elapsed timer**. Verbs are per-tool: `reading`, `creating`, `patching`, `running`, `delegating`, `remembering`, `generating`, `browsing`, `asking`, `listing`, `deleting`, `executing`.

**Takeaway:** kaomoji faces are Hermes's most distinctive visual signature — playful and memorable. But note the criticism below: illegible at small font sizes on some terminals.

---

## 5. Activity feed (the transcript)

Per-event rows showing:
- State glyph (checkbox-style: pending → done `✔`)
- Kaomoji busy face (while running)
- **Verb + per-row timer** (e.g. `reading... 3s`)
- `→ model` tag (e.g. `→ ox-alpha`)
- Context tokens (`271K/1M`)
- Progress bar + percentage + elapsed (`26%`, `12m`)

**⚠️ Known weakness** (from community investigation): the feed is *noisy* — session-level metrics (tokens, %, elapsed) repeat identically on every row; ~45 identical "musing..." rows differ only in timer. Recommended fix: show session metrics once (status bar), deltas per row, collapse identical consecutive rows with `×N`.

**Takeaway for us:** do the lively per-row verbs+timers, but keep session metrics in the status bar only. Don't repeat the redundancy mistake.

---

## 6. Loaders / animations (`components/loaders.tsx`)

**Shimmer effect:** a highlight band sweeps across `▁` block runs — used for loading skeletons. Key details:
- One shared 90ms clock drives all shimmer (not per-component intervals)
- Rows offset phase for a diagonal shimmer
- 30-second animation budget, then freezes (reads as "loading" without repainting forever)
- Colors are theme-owned, never hardcoded

**Takeaway:** a shimmer is implementable in Bubble Tea with a tick + lipgloss color mixing. Great for "waiting for model" states.

---

## 7. Goal bar (`components/goalBar.tsx`)

One row above the input while a `/goal` is active:
```
⊙ goal · 3/20 turns · <title>
```
- `⊙` glyph in accent (or warn) color
- Label + detail dimmed, title in text color
- Truncates gracefully to terminal width

---

## 8. Status bar (`components/appChrome.tsx`)

**Adaptive segments** — content collapses by terminal width:
| Min cols | Segments shown |
|---|---|
| 72 | progress bar |
| 76 | + duration |
| 80 | + compressions |
| 84 | + voice |
| 88 | + background tasks |
| 92 | + subagents |
| 96 | + cache hits |
| 104 | + latency |
| 110 | + tokens/sec |

Background uses `statusBg`; subagent spawn HUD escalates muted → warn → error as depth/concurrency approaches caps.

**Takeaway:** width-adaptive status bar is a classy touch — Bubble Tea knows the width, so this is easy.

---

## 9. Pet (`components/petSprite.tsx`)

An animated pixel-art companion rendered as truecolor half-blocks (`▀`/`▄`). Decorative, toggleable. Colors wash out on some terminals (known issue).

**Takeaway:** skip the pet — it's charming but the highest-risk element for rendering issues. The kaomoji faces give 80% of the personality at 5% of the risk.

---

## 10. Typography & spacing patterns

- **Separators:** `·` between metadata items (not `|`)
- **Secondary text:** aggressively dimmed/muted — same hierarchy principle as Claude Code
- **Sentence case** throughout
- **Tool results:** `┊`-prefixed lines under the tool call
- **Overlays:** scrim background (`statusBg`), rounded boxes
- **No heavy borders** on the input — the prompt is `❯` + text, clean

---

## 11. Hermes vs Claude Code — visual comparison

| Aspect | Claude Code | Hermes |
|---|---|---|
| Brand color | Terracotta `#D77757` | Gold/amber `#FFBF00` + `#FFD700` |
| Text | White `#FFFFFF` | Warm cornsilk `#FFF8DC` |
| Background | Terminal default | Near-black `#101014` + navy `#1a1a2e` |
| Tool marker | `⏺` / `⎿` | `┊` |
| Spinner | Whimsical English gerunds (`✽ Leavening...`) | Kaomoji faces + verbs |
| Personality | Restrained, professional | Playful (kaomoji, pet, shimmer) |
| Welcome | Rounded box, two columns | Gradient ASCII art logo |
| Animations | Minimal | Shimmer, kaomoji rotation |
| Status bar | Custom shell command | Width-adaptive segments |
| Diff | Green/red backgrounds | Pale washes + strong word-level |

**What Hermes does better visually:**
1. **Warmer palette** — cornsilk + gold on near-black feels premium; Claude Code's pure white on default terminal is colder
2. **Gradient ASCII logo** — more striking than Claude Code's box
3. **Shimmer animations** — loading states feel alive
4. **Width-adaptive status bar** — graceful degradation
5. **Kaomoji personality** — memorable, though risky on some fonts

**What Claude Code does better:**
1. **Restraint** — Hermes's feed gets noisy (redundant per-row metrics)
2. **The `⏺`/`⎿` pattern** — cleaner than Hermes's `┊` for tool calls
3. **Legibility** — no font-dependent glyphs in critical paths

---

## 12. Actionable implementation notes (Bubble Tea / lipgloss)

1. **Warm palette:** adopt `#FFBF00` accent, `#FFF8DC` text, `#101014`-ish background awareness. Gold > orange for "beautiful."
2. **Gradient welcome logo:** "TAKUMI" in block letters, per-line gradient gold → amber → bronze → muted. ~10 lines of code with lipgloss.
3. **Kaomoji spinner (optional toggle):** faces + verb + timer. Default to braille/gerunds for safety, kaomoji as `/theme` option.
4. **Shimmer loading:** shared tick, `▁` runs with sweeping highlight. Use for `/compact` and model-wait states.
5. **Goal bar:** `⊙ goal · 3/20 turns · <title>` above input — we already have `/goal`.
6. **Width-adaptive status bar:** show more segments on wide terminals.
7. **`·` separators**, aggressive dimming, sentence case.
8. **Avoid:** per-row repetition of session metrics; font-fragile glyphs in critical paths; the pet (high risk, low value).
9. **Steal the warmth, keep Claude Code's restraint:** gold palette + `⏺`/`⎿` + shimmer + gradient logo = beautiful without noisy.
