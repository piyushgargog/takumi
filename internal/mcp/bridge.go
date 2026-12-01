package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"takumi/internal/tools"
)

// mcpTool adapts one MCP server tool to Takumi's Tool interface.
// Names follow Claude Code's convention: mcp__<server>__<tool>.
type mcpTool struct {
	client *Client
	def    Tool
}

func (t *mcpTool) Name() string {
	return "mcp__" + sanitize(t.client.Name()) + "__" + t.def.Name
}

func (t *mcpTool) Description() string {
	return fmt.Sprintf("[mcp:%s] %s", t.client.Name(), t.def.Description)
}

func (t *mcpTool) Schema() map[string]any {
	if t.def.InputSchema != nil {
		return t.def.InputSchema
	}
	return map[string]any{"type": "object"}
}

func (t *mcpTool) Execute(ctx context.Context, tctx *tools.Context, args json.RawMessage) (string, error) {
	var argMap map[string]any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &argMap); err != nil {
			return "", fmt.Errorf("mcp: bad args: %w", err)
		}
	}
	res, err := t.client.CallTool(ctx, t.def.Name, argMap)
	if err != nil {
		return "", err
	}
	if res.IsError {
		return "error: " + res.Text(), nil
	}
	return res.Text(), nil
}

// IsReadOnly trusts the server's readOnlyHint annotation.
func (t *mcpTool) IsReadOnly() bool {
	return t.def.Annotations != nil && t.def.Annotations.ReadOnlyHint
}

// IsConcurrencySafe defaults false for MCP tools (fail closed): we don't
// know their side effects well enough to parallelize.
func (t *mcpTool) IsConcurrencySafe() bool { return false }

// sanitize makes a server name safe for tool-name composition.
func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Manager owns MCP clients and registers their tools into a registry.
type Manager struct {
	clients []*Client
}

// NewManager connects to each configured server, lists its tools, and
// registers them into reg. A server that fails to start is skipped with
// the error returned (callers decide whether it's fatal).
func NewManager(ctx context.Context, reg *tools.Registry, servers map[string]ServerConfig) (*Manager, error) {
	m := &Manager{}
	for name, cfg := range servers {
		c, err := NewClient(ctx, name, cfg)
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("mcp server %q: %w", name, err)
		}
		m.clients = append(m.clients, c)
		mcpTools, err := c.ListTools(ctx)
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("mcp server %q tools/list: %w", name, err)
		}
		for _, mt := range mcpTools {
			reg.Register(&mcpTool{client: c, def: mt})
		}
	}
	return m, nil
}

// Close shuts down all servers.
func (m *Manager) Close() {
	for _, c := range m.clients {
		_ = c.Close()
	}
	m.clients = nil
}

// ServerNames lists connected servers.
func (m *Manager) ServerNames() []string {
	var out []string
	for _, c := range m.clients {
		out = append(out, c.Name())
	}
	return out
}
