// Package mcp implements a minimal MCP (Model Context Protocol) client over
// stdio: JSON-RPC 2.0 with newline-delimited messages. It supports the
// lifecycle (initialize/initialized) and the tools primitives (tools/list,
// tools/call) — enough to plug any MCP server (e.g. REA) into Takumi as a
// dynamic tool provider.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sync"
	"sync/atomic"
)

// protocolVersion is the MCP protocol version we negotiate.
const protocolVersion = "2024-11-05"

// rpcRequest is a JSON-RPC 2.0 request.
type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// rpcResponse is a JSON-RPC 2.0 response.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is a JSON-RPC 2.0 error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("mcp: rpc error %d: %s", e.Code, e.Message)
}

// rpcNotification is a JSON-RPC 2.0 notification (no id).
type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// Tool is an MCP tool definition from tools/list.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations *Annotations   `json:"annotations,omitempty"`
}

// Annotations carries MCP tool annotations (hints, not guarantees).
type Annotations struct {
	ReadOnlyHint bool `json:"readOnlyHint"`
}

// ContentBlock is one content block in a tools/call result.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// CallResult is the result of tools/call.
type CallResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError"`
}

// Text flattens the result content to a string for the agent.
func (r *CallResult) Text() string {
	var sb []string
	for _, b := range r.Content {
		if b.Type == "text" && b.Text != "" {
			sb = append(sb, b.Text)
		}
	}
	if len(sb) == 0 {
		return "(no text content)"
	}
	out := ""
	for i, s := range sb {
		if i > 0 {
			out += "\n"
		}
		out += s
	}
	return out
}

// ServerConfig describes one MCP server to launch.
type ServerConfig struct {
	Command string            `yaml:"command"`
	Args    []string          `yaml:"args"`
	Env     map[string]string `yaml:"env"`
}

// Client is a connected MCP client for one server process.
type Client struct {
	name   string
	cmd    *exec.Cmd
	stdin  *bufio.Writer
	stdout *bufio.Scanner

	mu      sync.Mutex
	seq     int64
	pending map[int64]chan rpcResponse
	closed  atomic.Bool
	wg      sync.WaitGroup
}

// NewClient launches the server process and performs the MCP handshake.
func NewClient(ctx context.Context, name string, cfg ServerConfig) (*Client, error) {
	if cfg.Command == "" {
		return nil, fmt.Errorf("mcp: server %q has no command", name)
	}
	cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)
	setProcessGroup(cmd)
	if len(cfg.Env) > 0 {
		env := append([]string{}, cmd.Environ()...)
		for k, v := range cfg.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: %s stdin: %w", name, err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: %s stdout: %w", name, err)
	}
	cmd.Stderr = nil // inherit nothing; servers log to stderr which we discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mcp: start %s: %w", name, err)
	}
	c := &Client{
		name:    name,
		cmd:     cmd,
		stdin:   bufio.NewWriter(stdinPipe),
		stdout:  bufio.NewScanner(stdoutPipe),
		pending: map[int64]chan rpcResponse{},
	}
	c.stdout.Buffer(make([]byte, 1024*1024), 1024*1024)
	c.wg.Add(1)
	go c.readLoop()

	// initialize handshake
	var initResult struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "takumi", "version": "0.1.0"},
	}, &initResult); err != nil {
		c.Close()
		return nil, fmt.Errorf("mcp: %s initialize: %w", name, err)
	}
	// initialized notification (no response expected)
	_ = c.notify(rpcNotification{JSONRPC: "2.0", Method: "notifications/initialized"})
	return c, nil
}

// readLoop dispatches incoming responses to waiting callers.
func (c *Client) readLoop() {
	defer c.wg.Done()
	for c.stdout.Scan() {
		line := c.stdout.Bytes()
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		// Notifications from server (no id) are ignored for now.
		if resp.ID == 0 && resp.Result == nil && resp.Error == nil {
			continue
		}
		c.mu.Lock()
		ch, ok := c.pending[resp.ID]
		if ok {
			delete(c.pending, resp.ID)
		}
		c.mu.Unlock()
		if ok {
			ch <- resp
		}
	}
	// stdout closed: fail all pending calls.
	c.mu.Lock()
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- rpcResponse{Error: &rpcError{Code: -32000, Message: "mcp: server closed stdout"}}
	}
	c.mu.Unlock()
}

// call performs one JSON-RPC request/response round trip.
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	id := atomic.AddInt64(&c.seq, 1)
	req := rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ch := make(chan rpcResponse, 1)
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		return fmt.Errorf("mcp: %s client closed", c.name)
	}
	c.pending[id] = ch
	c.mu.Unlock()

	c.mu.Lock()
	_, werr := c.stdin.Write(append(data, '\n'))
	ferr := c.stdin.Flush()
	c.mu.Unlock()
	if werr != nil || ferr != nil {
		return fmt.Errorf("mcp: %s write: %v %v", c.name, werr, ferr)
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("mcp: %s decode %s result: %w", c.name, method, err)
			}
		}
		return nil
	}
}

// notify sends a JSON-RPC notification (no response).
func (c *Client) notify(n rpcNotification) error {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.stdin.Write(append(data, '\n')); err != nil {
		return err
	}
	return c.stdin.Flush()
}

// ListTools returns the server's tool catalog.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var result struct {
		Tools []Tool `json:"tools"`
	}
	if err := c.call(ctx, "tools/list", map[string]any{}, &result); err != nil {
		return nil, err
	}
	return result.Tools, nil
}

// CallTool invokes a tool and returns its result.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (*CallResult, error) {
	var result CallResult
	if err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Close shuts down the client and the server process.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	// Kill the whole process group first: the read loop only exits when
	// stdout closes, and child processes (e.g. sh -c -> python) would
	// otherwise keep it open.
	if c.cmd.Process != nil {
		killProcessGroup(c.cmd)
		_, _ = c.cmd.Process.Wait()
	}
	c.wg.Wait()
	return nil
}

// Name returns the configured server name.
func (c *Client) Name() string { return c.name }
