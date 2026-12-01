//go:build windows

package mcp

import (
	"os/exec"
)

// setProcessGroup is a no-op on Windows.
func setProcessGroup(cmd *exec.Cmd) {}

// killProcessGroup kills the child process on Windows.
func killProcessGroup(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}
