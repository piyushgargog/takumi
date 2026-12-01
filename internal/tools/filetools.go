package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
)

// ReadTool reads a file with optional line ranges.
type ReadTool struct{}

func (t *ReadTool) Name() string { return "read" }

func (t *ReadTool) IsReadOnly() bool        { return true }
func (t *ReadTool) IsConcurrencySafe() bool { return true }
func (t *ReadTool) Description() string {
	return "Read a file. Returns numbered lines. Use offset/limit for large files."
}
func (t *ReadTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":   map[string]any{"type": "string", "description": "File path, relative to workdir or absolute within it"},
			"offset": map[string]any{"type": "integer", "description": "1-based first line (default 1)"},
			"limit":  map[string]any{"type": "integer", "description": "Max lines to return (default 200, max 2000)"},
		},
		"required": []string{"path"},
	}
}

func (t *ReadTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", fmt.Errorf("read: path is required")
	}
	abs, err := resolve(tctx.Workdir, a.Path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	if !isText(data) {
		return "", fmt.Errorf("read: %s looks like a binary file", a.Path)
	}
	lines := strings.Split(string(data), "\n")
	offset := a.Offset
	if offset < 1 {
		offset = 1
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}
	if offset > len(lines) {
		return "", fmt.Errorf("read: offset %d beyond %d lines", offset, len(lines))
	}
	end := offset - 1 + limit
	if end > len(lines) {
		end = len(lines)
	}
	var sb strings.Builder
	for i := offset - 1; i < end; i++ {
		fmt.Fprintf(&sb, "%d\t%s\n", i+1, lines[i])
	}
	return truncateOutput(sb.String()), nil
}

// WriteTool creates or overwrites a file atomically.
type WriteTool struct{}

func (t *WriteTool) Name() string { return "write" }

func (t *WriteTool) IsReadOnly() bool        { return false }
func (t *WriteTool) IsConcurrencySafe() bool { return false }
func (t *WriteTool) Description() string {
	return "Create or overwrite a file with the given content. Parent directories are created."
}
func (t *WriteTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":    map[string]any{"type": "string", "description": "File path, relative to workdir or absolute within it"},
			"content": map[string]any{"type": "string", "description": "Full file content"},
		},
		"required": []string{"path", "content"},
	}
}

func (t *WriteTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", fmt.Errorf("write: path is required")
	}
	abs, err := resolve(tctx.Workdir, a.Path)
	if err != nil {
		return "", err
	}
	write := func() (string, error) {
		content, err := gateGoFile(abs, []byte(a.Content))
		if err != nil {
			return "", fmt.Errorf("write: %w", err)
		}
		if err := atomicWrite(abs, content, 0o644); err != nil {
			return "", fmt.Errorf("write: %w", err)
		}
		return fmt.Sprintf("wrote %d bytes to %s", len(content), a.Path), nil
	}
	if tctx.MutQueue != nil {
		return tctx.MutQueue.Do(ctx, abs, write)
	}
	return write()
}

// EditTool performs a precise string replacement (apply_patch semantics).
// The old_string must occur exactly once; otherwise the edit is rejected
// so the model is forced to supply more context.
type EditTool struct{}

func (t *EditTool) Name() string { return "edit" }

func (t *EditTool) IsReadOnly() bool        { return false }
func (t *EditTool) IsConcurrencySafe() bool { return false }
func (t *EditTool) Description() string {
	return "Replace old_string with new_string in a file. old_string must occur exactly once."
}
func (t *EditTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":       map[string]any{"type": "string", "description": "File path"},
			"old_string": map[string]any{"type": "string", "description": "Exact text to replace (must be unique in file)"},
			"new_string": map[string]any{"type": "string", "description": "Replacement text"},
		},
		"required": []string{"path", "old_string", "new_string"},
	}
}

func (t *EditTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Path      string `json:"path"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Path == "" || a.OldString == "" {
		return "", fmt.Errorf("edit: path and old_string are required")
	}
	abs, err := resolve(tctx.Workdir, a.Path)
	if err != nil {
		return "", err
	}
	edit := func() (string, error) {
		data, err := os.ReadFile(abs)
		if err != nil {
			return "", fmt.Errorf("edit: %w", err)
		}
		content := string(data)
		count := strings.Count(content, a.OldString)
		switch {
		case count == 0:
			return "", fmt.Errorf("edit: old_string not found in %s", a.Path)
		case count > 1:
			return "", fmt.Errorf("edit: old_string occurs %d times in %s; supply more context to make it unique", count, a.Path)
		}
		updated := strings.Replace(content, a.OldString, a.NewString, 1)
		gated, err := gateGoFile(abs, []byte(updated))
		if err != nil {
			return "", fmt.Errorf("edit: %w", err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return "", err
		}
		if err := atomicWrite(abs, gated, info.Mode().Perm()); err != nil {
			return "", fmt.Errorf("edit: %w", err)
		}
		return fmt.Sprintf("edited %s (replaced %d bytes with %d bytes)", a.Path, len(a.OldString), len(a.NewString)), nil
	}
	if tctx.MutQueue != nil {
		return tctx.MutQueue.Do(ctx, abs, edit)
	}
	return edit()
}

// gateGoFile is the SWE-agent lint-on-save pattern applied to Go files:
// content that does not parse is rejected before anything touches disk,
// and valid content is gofmt-formatted so written files are always clean.
// Non-Go files pass through unchanged.
func gateGoFile(path string, content []byte) ([]byte, error) {
	if !strings.HasSuffix(path, ".go") {
		return content, nil
	}
	formatted, err := format.Source(content)
	if err != nil {
		return nil, fmt.Errorf("rejected, %s would not parse as Go and the file was left unchanged: %w", filepath.Base(path), err)
	}
	return formatted, nil
}

// atomicWrite writes via temp file + rename so readers never see partial content.
func atomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".takumi-write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// isText heuristically rejects binary files.
func isText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	sample := data
	if len(sample) > 8000 {
		sample = sample[:8000]
	}
	for _, b := range sample {
		if b == 0 {
			return false
		}
	}
	return true
}
