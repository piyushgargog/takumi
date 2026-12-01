package mcp

import (
	"context"
	"testing"
	"time"

	"takumi/internal/tools"
)

// fakeServerScript is a minimal MCP server (python) speaking JSON-RPC over stdio.
const fakeServerScript = `python3 -u -c "
import sys, json
for line in sys.stdin:
    line = line.strip()
    if not line: continue
    req = json.loads(line)
    mid, method = req.get('id'), req.get('method')
    if method == 'initialize':
        res = {'protocolVersion': '2024-11-05', 'capabilities': {}, 'serverInfo': {'name': 'fake', 'version': '1.0'}}
    elif method == 'tools/list':
        res = {'tools': [
            {'name': 'echo', 'description': 'echoes input', 'inputSchema': {'type': 'object', 'properties': {'text': {'type': 'string'}}}, 'annotations': {'readOnlyHint': True}},
            {'name': 'boom', 'description': 'fails', 'inputSchema': {'type': 'object'}},
        ]}
    elif method == 'tools/call':
        name = req['params']['name']
        if name == 'echo':
            res = {'content': [{'type': 'text', 'text': 'echo:' + req['params']['arguments']['text']}], 'isError': False}
        else:
            res = {'content': [{'type': 'text', 'text': 'kaboom'}], 'isError': True}
    else:
        res = None
    if mid is not None and res is not None:
        sys.stdout.write(json.dumps({'jsonrpc': '2.0', 'id': mid, 'result': res}) + '\n')
        sys.stdout.flush()
"
`

func startFake(t *testing.T) (*Client, context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	c, err := NewClient(ctx, "fake", ServerConfig{Command: "sh", Args: []string{"-c", fakeServerScript}})
	if err != nil {
		cancel()
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = c.Close(); cancel() })
	return c, ctx, cancel
}

func TestMCPHandshakeAndTools(t *testing.T) {
	c, ctx, _ := startFake(t)

	tools, err := c.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools) != 2 || tools[0].Name != "echo" {
		t.Fatalf("tools = %+v", tools)
	}
	if tools[0].Annotations == nil || !tools[0].Annotations.ReadOnlyHint {
		t.Error("expected readOnlyHint on echo")
	}

	res, err := c.CallTool(ctx, "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError || res.Text() != "echo:hi" {
		t.Errorf("result = %+v", res)
	}

	res, err = c.CallTool(ctx, "boom", map[string]any{})
	if err != nil {
		t.Fatalf("CallTool boom: %v", err)
	}
	if !res.IsError || res.Text() != "kaboom" {
		t.Errorf("boom result = %+v", res)
	}
}

func TestMCPBridge(t *testing.T) {
	c, ctx, _ := startFake(t)

	mt := &mcpTool{client: c, def: Tool{Name: "echo", Description: "d"}}
	if got := mt.Name(); got != "mcp__fake__echo" {
		t.Errorf("Name = %q", got)
	}
	if mt.IsReadOnly() {
		t.Error("no annotations -> not read-only")
	}
	if mt.IsConcurrencySafe() {
		t.Error("MCP tools must default to not concurrency-safe")
	}
	mt2 := &mcpTool{client: c, def: Tool{Name: "echo", Annotations: &Annotations{ReadOnlyHint: true}}}
	if !mt2.IsReadOnly() {
		t.Error("expected IsReadOnly from annotation")
	}

	// Execute through the bridge.
	out, err := mt2.Execute(ctx, nil, []byte(`{"text":"yo"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "echo:yo" {
		t.Errorf("out = %q", out)
	}
}

func TestMCPManagerRegisters(t *testing.T) {
	_, ctx, cancel := startFake(t)
	defer cancel()
	reg := tools.NewRegistry()
	mgr, err := NewManager(ctx, reg, map[string]ServerConfig{
		"fake": {Command: "sh", Args: []string{"-c", fakeServerScript}},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()
	if _, ok := reg.Get("mcp__fake__echo"); !ok {
		t.Errorf("expected mcp__fake__echo registered, got %v", reg.Names())
	}
	if len(mgr.ServerNames()) != 1 || mgr.ServerNames()[0] != "fake" {
		t.Errorf("servers = %v", mgr.ServerNames())
	}
}

func TestMCPBadServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := NewClient(ctx, "bad", ServerConfig{Command: "false"})
	if err == nil {
		t.Error("expected error for failing server")
	}
}
