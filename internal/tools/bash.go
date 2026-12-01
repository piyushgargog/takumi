package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"time"
)

// BashTool runs a shell command with a timeout.
type BashTool struct{}

func (t *BashTool) Name() string { return "bash" }

func (t *BashTool) IsReadOnly() bool       { return false }
func (t *BashTool) IsConcurrencySafe() bool { return false }
func (t *BashTool) Description() string {
	return "Run a shell command. Returns combined output and exit code. Prefer read/grep/glob for inspecting files."
}
func (t *BashTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{"type": "string", "description": "Shell command to run"},
			"timeout": map[string]any{"type": "integer", "description": "Timeout in seconds (default 30, max 300)"},
		},
		"required": []string{"command"},
	}
}

func (t *BashTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Command == "" {
		return "", fmt.Errorf("bash: command is required")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 30
	}
	if timeout > 300 {
		timeout = 300
	}
	cmdCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	// Windows has no /bin/sh — use cmd.exe there.
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cmdCtx, "cmd.exe", "/C", a.Command)
	} else {
		cmd = exec.CommandContext(cmdCtx, "/bin/sh", "-c", a.Command)
	}
	cmd.Dir = tctx.Workdir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	result := truncateOutput(out.String())
	if cmdCtx.Err() == context.DeadlineExceeded {
		return result + "\n[command timed out]", nil
	}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return fmt.Sprintf("%s\nexit code %d", result, exitErr.ExitCode()), nil
		}
		return "", fmt.Errorf("bash: %w", err)
	}
	if result == "" {
		return "exit code 0 (no output)", nil
	}
	return result, nil
}
