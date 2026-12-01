package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ToolSearchTool implements on-demand tool discovery (ported from
// Antigravity's `tool_search`): tools are NOT all stuffed into the prompt.
// The model starts with a small bootstrap set and discovers the rest
// lazily by describing what it needs. This is the single biggest
// context-window win available to a harness.
type ToolSearchTool struct {
	reg *Registry
	// onDiscover is called with the names that were returned, so the
	// agent can add their full schemas to subsequent requests.
	onDiscover func(names []string)
}

func NewToolSearchTool(reg *Registry, onDiscover func([]string)) *ToolSearchTool {
	return &ToolSearchTool{reg: reg, onDiscover: onDiscover}
}

func (t *ToolSearchTool) Name() string { return "tool_search" }
func (t *ToolSearchTool) Description() string {
	return "Discover available tools by describing what you need. Returns matching tool names and descriptions. Call this before using a tool you haven't seen yet (e.g. write, edit, bash, or MCP tools). Read-only tools (read, grep, glob) are always available."
}
func (t *ToolSearchTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "What you want to do, e.g. 'write a file', 'run a shell command', 'edit code'",
			},
		},
		"required": []string{"query"},
	}
}
func (t *ToolSearchTool) IsReadOnly() bool       { return true }
func (t *ToolSearchTool) IsConcurrencySafe() bool { return true }

func (t *ToolSearchTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", fmt.Errorf("tool_search: bad args: %w", err)
	}
	q := strings.TrimSpace(a.Query)

	var names []string
	textOf := map[string]string{}
	for _, name := range t.reg.Names() {
		if name == "tool_search" {
			continue
		}
		tool, _ := t.reg.Get(name)
		names = append(names, name)
		textOf[name] = tool.Description()
	}
	idx := newBM25Index(names, func(n string) string { return textOf[n] })

	var ranked []string
	if q == "" {
		ranked = names
	} else {
		ranked = idx.rank(q)
	}
	if len(ranked) == 0 {
		return "no tools match. Available: " + strings.Join(names, ", "), nil
	}
	if len(ranked) > 5 {
		ranked = ranked[:5]
	}
	var sb strings.Builder
	for _, name := range ranked {
		tool, _ := t.reg.Get(name)
		fmt.Fprintf(&sb, "- %s: %s\n", name, firstLine(tool.Description(), 160))
	}
	sb.WriteString("\nThese tools are now available for your next actions.")
	if t.onDiscover != nil {
		t.onDiscover(ranked)
	}
	return sb.String(), nil
}


func firstLine(s string, n int) string {
	if i := len(s); i > n {
		s = s[:n] + "…"
	}
	if i := indexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	return s
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// RegisterToolSearch adds the tool_search tool to the registry.
func RegisterToolSearch(reg *Registry, onDiscover func([]string)) {
	reg.Register(NewToolSearchTool(reg, onDiscover))
}
