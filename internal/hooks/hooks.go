// Package hooks implements Takumi's hook system (ported from Claude Code):
// user-configured shell commands that fire at lifecycle points — before/after
// tool use, on permission requests, etc. Hooks receive JSON on stdin and
// return JSON on stdout; a non-zero exit or {"decision":"block"} blocks the
// action.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"
)

// Name identifies a hook point.
type Name string

const (
	PreToolUse   Name = "PreToolUse"
	PostToolUse  Name = "PostToolUse"
	PostToolFail Name = "PostToolUseFailure"
)

// Decision is a hook's verdict.
type Decision string

const (
	DecisionAllow Decision = "allow"
	DecisionBlock Decision = "block"
)

// Hook is one configured shell command.
type Hook struct {
	Command string `yaml:"command"`
	Timeout int    `yaml:"timeout"` // seconds; default 30
}

// Input is the JSON payload sent to hooks.
type Input struct {
	Hook       Name            `json:"hook"`
	ToolName   string          `json:"tool_name,omitempty"`
	ToolArgs   string          `json:"tool_args,omitempty"`
	ToolOutput string          `json:"tool_output,omitempty"`
	Extra      map[string]any  `json:"extra,omitempty"`
}

// Output is the JSON a hook may return.
type Output struct {
	Decision Decision `json:"decision,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// Result combines the decision with any error.
type Result struct {
	Decision Decision
	Reason   string
	Err      error
}

// Manager runs hooks.
type Manager struct {
	hooks map[Name][]Hook
}

// New creates a manager from config: hook name -> list of commands.
func New(cfg map[string][]Hook) *Manager {
	m := &Manager{hooks: map[Name][]Hook{}}
	for name, hs := range cfg {
		m.hooks[Name(name)] = hs
	}
	return m
}

// Has reports whether any hook is registered for the name.
func (m *Manager) Has(n Name) bool {
	return len(m.hooks[n]) > 0
}

// Fire runs all hooks for the name in order. The first block wins.
// A hook that errors is treated as block (fail closed) with the error
// as the reason.
func (m *Manager) Fire(ctx context.Context, in Input) Result {
	for _, h := range m.hooks[in.Hook] {
		res := runHook(ctx, h, in)
		if res.Decision == DecisionBlock || res.Err != nil {
			if res.Err != nil {
				return Result{Decision: DecisionBlock, Reason: fmt.Sprintf("hook error: %v", res.Err), Err: res.Err}
			}
			return res
		}
	}
	return Result{Decision: DecisionAllow}
}

func runHook(ctx context.Context, h Hook, in Input) Result {
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = 30
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	data, err := json.Marshal(in)
	if err != nil {
		return Result{Err: err}
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", h.Command)
	cmd.Stdin = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return Result{Err: fmt.Errorf("%s: %v (stderr: %s)", h.Command, err, stderr.String())}
	}
	// Empty output = allow.
	if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
		return Result{Decision: DecisionAllow}
	}
	var out Output
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return Result{Err: fmt.Errorf("hook %q bad JSON: %v", h.Command, err)}
	}
	if out.Decision == "" {
		out.Decision = DecisionAllow
	}
	return Result{Decision: out.Decision, Reason: out.Reason}
}
