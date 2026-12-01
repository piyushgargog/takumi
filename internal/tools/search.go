package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ignoredDirs are skipped during recursive search.
var ignoredDirs = map[string]bool{
	".git": true, "node_modules": true, ".hg": true, ".svn": true,
	"__pycache__": true, ".venv": true, "venv": true, "dist": true,
	"build": true, ".next": true, ".takumi": true,
}

// GrepTool searches file contents with a regex.
type GrepTool struct{}

func (t *GrepTool) Name() string        { return "grep" }

func (t *GrepTool) IsReadOnly() bool       { return true }
func (t *GrepTool) IsConcurrencySafe() bool { return true }
func (t *GrepTool) Description() string { return "Search file contents with a regex. Returns file:line matches." }
func (t *GrepTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern": map[string]any{"type": "string", "description": "Regex pattern"},
			"path":    map[string]any{"type": "string", "description": "File or directory to search (default: workdir)"},
			"include": map[string]any{"type": "string", "description": "Glob to filter files, e.g. *.go (optional)"},
		},
		"required": []string{"pattern"},
	}
}

func (t *GrepTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
		Include string `json:"include"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Pattern == "" {
		return "", fmt.Errorf("grep: pattern is required")
	}
	re, err := regexp.Compile(a.Pattern)
	if err != nil {
		return "", fmt.Errorf("grep: bad pattern: %w", err)
	}
	root := tctx.Workdir
	if a.Path != "" {
		root, err = resolve(tctx.Workdir, a.Path)
		if err != nil {
			return "", err
		}
	}
	var matches []string
	const maxMatches = 200
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.IsDir() {
			if ignoredDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if a.Include != "" {
			ok, _ := filepath.Match(a.Include, d.Name())
			if !ok {
				return nil
			}
		}
		if len(matches) >= maxMatches {
			return filepath.SkipAll
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		data, err := os.ReadFile(path)
		if err != nil || !isText(data) {
			return nil
		}
		if len(data) > 2*1024*1024 {
			return nil // skip huge files: avoids regex blowup on minified bundles
		}
		rel, _ := filepath.Rel(tctx.Workdir, path)
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if re.MatchString(line) {
				matches = append(matches, fmt.Sprintf("%s:%d:%s", rel, i+1, strings.TrimSpace(line)))
				if len(matches) >= maxMatches {
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "no matches", nil
	}
	out := strings.Join(matches, "\n")
	if len(matches) >= maxMatches {
		out += fmt.Sprintf("\n…[%d+ matches, truncated]", maxMatches)
	}
	return truncateOutput(out), nil
}

// GlobTool finds files by pattern, supporting ** for recursion.
type GlobTool struct{}

func (t *GlobTool) Name() string        { return "glob" }

func (t *GlobTool) IsReadOnly() bool       { return true }
func (t *GlobTool) IsConcurrencySafe() bool { return true }
func (t *GlobTool) Description() string { return "Find files by glob pattern. Supports ** for recursive matching." }
func (t *GlobTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern": map[string]any{"type": "string", "description": "Glob pattern, e.g. **/*.go, src/*.ts"},
			"path":    map[string]any{"type": "string", "description": "Base directory (default: workdir)"},
		},
		"required": []string{"pattern"},
	}
}

func (t *GlobTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	var a struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Pattern == "" {
		return "", fmt.Errorf("glob: pattern is required")
	}
	base := tctx.Workdir
	if a.Path != "" {
		var err error
		base, err = resolve(tctx.Workdir, a.Path)
		if err != nil {
			return "", err
		}
	}
	matches, err := globWalk(base, a.Pattern)
	if err != nil {
		return "", err
	}
	sort.Strings(matches)
	rel := make([]string, 0, len(matches))
	for _, m := range matches {
		r, _ := filepath.Rel(tctx.Workdir, m)
		rel = append(rel, r)
	}
	if len(rel) == 0 {
		return "no matches", nil
	}
	const maxList = 500
	if len(rel) > maxList {
		rel = rel[:maxList]
	}
	return strings.Join(rel, "\n"), nil
}

// globWalk implements **-aware globbing confined under base.
func globWalk(base, pattern string) ([]string, error) {
	pattern = filepath.Clean(pattern)
	parts := strings.Split(pattern, string(filepath.Separator))
	var out []string
	var walk func(dir string, pi int) error
	walk = func(dir string, pi int) error {
		if pi >= len(parts) {
			return nil
		}
		part := parts[pi]
		last := pi == len(parts)-1
		if part == "**" {
			// ** matches zero or more directories.
			if err := walk(dir, pi+1); err != nil {
				return err
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil
			}
			for _, e := range entries {
				if !e.IsDir() || ignoredDirs[e.Name()] {
					continue
				}
				if err := walk(filepath.Join(dir, e.Name()), pi); err != nil {
					return err
				}
			}
			return nil
		}
		if last {
			matches, err := filepath.Glob(filepath.Join(dir, part))
			if err != nil {
				return err
			}
			for _, m := range matches {
				fi, err := os.Stat(m)
				if err == nil && !fi.IsDir() {
					out = append(out, m)
				}
			}
			return nil
		}
		matches, err := filepath.Glob(filepath.Join(dir, part))
		if err != nil {
			return err
		}
		for _, m := range matches {
			fi, err := os.Stat(m)
			if err == nil && fi.IsDir() {
				if ignoredDirs[fi.Name()] {
					continue
				}
				if err := walk(m, pi+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(base, 0); err != nil {
		return nil, err
	}
	return out, nil
}
