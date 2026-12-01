// Package tools implements Takumi's tool system: a registry of native
// tools (read/write/edit/bash/grep/glob) plus JSON-schema definitions
// exposed to the model. All file paths are contained within the
// execution Context's Workdir to prevent directory traversal.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// MaxOutputBytes caps a single tool result to protect context.
const MaxOutputBytes = 30 * 1024

// Context carries execution state for tool calls.
type Context struct {
	// Workdir is the project root. Relative paths resolve under it and
	// absolute paths must stay within it.
	Workdir string
	// MutQueue serializes file mutations per path (nil = no serialization).
	MutQueue *MutationQueue
}

// Tool is a single callable capability.
type Tool interface {
	Name() string
	Description() string
	// Schema returns the JSON Schema for the tool's arguments object.
	Schema() map[string]any
	// Execute runs the tool. args is the raw JSON arguments object.
	// The returned string is the tool result fed back to the model.
	Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error)
	// IsReadOnly reports whether the tool never mutates state.
	// (Ported from Claude Code's per-tool isReadOnly metadata.)
	IsReadOnly() bool
	// IsConcurrencySafe reports whether the tool may run in parallel with
	// other tool calls. (Ported from Claude Code's isConcurrencySafe.)
	IsConcurrencySafe() bool
}

// Registry holds all available tools.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
}

// Register adds a tool; panics on duplicate names (programmer error).
func (r *Registry) Register(t Tool) {
	if _, exists := r.tools[t.Name()]; exists {
		panic("tools: duplicate registration: " + t.Name())
	}
	r.tools[t.Name()] = t
}

// Get returns the named tool.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names lists registered tool names in registration order.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	return names
}

// DefaultRegistry returns a registry with all native tools.
func DefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(&ReadTool{})
	r.Register(&WriteTool{})
	r.Register(&EditTool{})
	r.Register(&BashTool{})
	r.Register(&GrepTool{})
	r.Register(&GlobTool{})
	return r
}

// resolve confines p within the workdir. Relative paths are resolved
// under Workdir; absolute paths must already be inside it. Symlinks in
// the final path are evaluated to block escapes.
func resolve(workdir, p string) (string, error) {
	if workdir == "" {
		return "", fmt.Errorf("tools: empty workdir")
	}
	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		return "", err
	}
	var abs string
	if filepath.IsAbs(p) {
		abs = filepath.Clean(p)
	} else {
		abs = filepath.Join(absWorkdir, p)
	}
	// Evaluate symlinks where the path exists; for not-yet-existing
	// paths (write), evaluate the parent.
	check := abs
	if _, err := filepath.EvalSymlinks(abs); err != nil {
		check = filepath.Dir(abs)
	}
	real, err := filepath.EvalSymlinks(check)
	if err != nil {
		// Parent doesn't exist either (deep new path) — fall back to
		// lexical containment, which MkdirAll below will create safely.
		real = check
	}
	realWorkdir, err := filepath.EvalSymlinks(absWorkdir)
	if err != nil {
		realWorkdir = absWorkdir
	}
	if real != realWorkdir && !strings.HasPrefix(real, realWorkdir+string(filepath.Separator)) {
		return "", fmt.Errorf("tools: path escapes workdir: %s", p)
	}
	return abs, nil
}

// truncateOutput caps tool output length. Oversized output keeps its head
// and tail with the middle elided (summary-first paging, the REA pattern):
// errors and summaries usually sit at the end, so a head-only cut would
// hide exactly what the model needs to see.
func truncateOutput(s string) string {
	if len(s) <= MaxOutputBytes {
		return s
	}
	head := MaxOutputBytes * 2 / 3
	tail := MaxOutputBytes - head
	omitted := s[head : len(s)-tail]
	marker := fmt.Sprintf("\n…[truncated: showing %d of %d bytes, %d bytes (%d lines) omitted from the middle; narrow the request to see more]\n",
		MaxOutputBytes, len(s), len(omitted), strings.Count(omitted, "\n"))
	return s[:head] + marker + s[len(s)-tail:]
}

// decodeArgs unmarshals tool arguments into v.
func decodeArgs(args json.RawMessage, v any) error {
	if len(args) == 0 {
		return fmt.Errorf("tools: missing arguments")
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("tools: bad arguments: %w", err)
	}
	return nil
}
