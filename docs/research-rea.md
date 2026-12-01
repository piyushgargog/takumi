# Research: REA (morluto/rea) — Reverse Engineer Anything (2026-10-15)

- GitHub: morluto/rea, 67k+ stars, MIT, TypeScript. "One MCP for reverse engineering across binaries, applications, and runtime behavior."
- Architecture: MCP server with domain-organized tool registration (`src/server/register*Tools.ts`) — android, apktool, browser, captures, cutter, dotnet, electron, evm, firmware, flutter, frida, gdb, ghidra, go, hopper, ida, javascript, jeb, pcap, process, rizin, rust, wasm, windows, sqlite...
- Bridges to real RE tools: Ghidra, IDA Pro, Hopper, Cutter (`bridge/`), Frida, mitmproxy, pwndbg/pwntools.
- Consumed via MCP by Claude Code / Codex / Cursor (`npx rea-agents setup`).
- Docs: `docs/mcp-contracts.md` (generated tool catalog), multi-language READMEs.

## How we use it in our harness

1. **MCP interoperability (primary):** our Go harness implements an MCP client for tool providers (like Goose's MCP-everything model). REA then plugs in as an external MCP server — our agent instantly gains binary-analysis superpowers without reimplementing REA.
2. **Design inspiration:** REA's domain-organized tool catalog (`register*Tools.ts` per domain) is the pattern for our own native tool registry — small core tools + domain packs.
3. **Not reimplementing REA in Go** — it's a huge specialized codebase; interop beats rewrite.
