# REA and the Claude Code / Codex targets, 8 Nov 2026

## Premise correction

REA (github.com/morluto/rea, "Reverse Engineer Anything") is not a repo of
published findings about Claude Code or Codex. It is an MIT licensed
TypeScript MCP server and CLI (npm package `rea-agents`) that plugs INTO
agents such as Claude Code, Codex, Cursor and Gemini CLI, and gives them
reverse engineering tools: bridges to Ghidra, IDA, Hopper, Cutter/Rizin and
JADX, plus built in no-engine readers for JavaScript/Electron bundles, .NET,
Go/Rust metadata, WASM and more. A hands on test of v6.7.0 found 207 MCP
tools and 153 CLI commands. Its Evidence v2 records bind a target by
content hash and carry source locations, coverage, confidence and explicit
unknowns; partial coverage can never prove absence. Full web research:
see the Takumi Research Brief page and
~/workspace/research_notes/takumi-coding-agents-rea-research-20261108-1032/report.md

## Local targets on this machine

- Claude Code: native linux x64 binary, version 2.1.300, at
  ~/workspace/cc-re/package/claude. Strings corpus extracted Oct 2026
  (about 897k lines) at ~/workspace/cc-re/strings.txt. TUI findings from
  that binary are in research-claude-code-tui.md and
  research-claude-code-visual.md in this folder.
- Codex: ELF binary, codex-cli 0.164.0-alpha.9, shipped in this VM image.
  Strings corpus extracted 8 Nov 2026 (about 442k lines) at
  ~/workspace/codex-re/strings.txt.
- No Ghidra, Hopper or IDA is installed on this VM, so local work is
  static strings level evidence. REA's own JavaScript and bundle readers
  are the practical route for deeper bundle level work.

## What the Codex strings actually show

- Sandbox and approval are evaluated per command segment: the binary
  carries the text "Each resulting segment is evaluated independently for
  sandbox restrictions and approval requirements." This matches the public
  Codex design where the OS sandbox (Seatbelt, bubblewrap plus seccomp,
  Windows sandbox) is a separate dial from the approval policy.
- Escalation is a first class concept: embedded guidance says to request
  escalation for network using scripts, and to use full escalation only
  when sandboxed permissions cannot satisfy the task.
- Tool names visible in the corpus include apply_patch and exec; source
  paths in the binary (core/src, app-server/src, codex-mcp/src) confirm
  the Rust workspace layout of the open source Codex CLI.

## Applied to Takumi in v0.2.0

1. Summary first tool output (REA pattern): truncateOutput now keeps the
   head and the tail of oversized output and states how many bytes and
   lines were omitted from the middle, instead of a head only cut that hid
   trailing errors.
2. Lint on save edit gate (SWE-agent pattern): write and edit reject Go
   content that does not parse, leaving the file unchanged, and valid Go
   is gofmt formatted on the way in.
3. Format error guard (mini-swe-agent pattern): three consecutive batches
   in which every tool call failed on malformed arguments or an unknown
   tool name abort the run with a clear error.

## Queued from the shortlist

Shadow git checkpoints per tool call (Cline, Gemini CLI), a real OS
sandbox dial kept separate from approvals (Codex), deferred MCP tool
loading with compact schemas (REA), a PageRank repo map (aider), post
edit LSP diagnostics inside tool results (Crush, opencode), budget caps
on steps, cost and wall time (mini-swe-agent), and shareable task recipes
(Goose).
