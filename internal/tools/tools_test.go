package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testCtx(t *testing.T) (*Context, string) {
	t.Helper()
	dir := t.TempDir()
	return &Context{Workdir: dir}, dir
}

func runTool(t *testing.T, tool Tool, tctx *Context, args map[string]any) (string, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	return tool.Execute(context.Background(), tctx, raw)
}

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	r.Register(&ReadTool{})
	if _, ok := r.Get("read"); !ok {
		t.Error("read not found")
	}
	if _, ok := r.Get("nope"); ok {
		t.Error("unexpected tool found")
	}
	defer func() {
		if recover() == nil {
			t.Error("expected panic on duplicate registration")
		}
	}()
	r.Register(&ReadTool{})
}

func TestDefaultRegistry(t *testing.T) {
	r := DefaultRegistry()
	for _, n := range []string{"read", "write", "edit", "bash", "grep", "glob"} {
		if _, ok := r.Get(n); !ok {
			t.Errorf("missing tool %s", n)
		}
	}
}

func TestResolveContainment(t *testing.T) {
	tctx, dir := testCtx(t)
	// relative OK
	if _, err := resolve(tctx.Workdir, "a/b.txt"); err != nil {
		t.Error(err)
	}
	// absolute inside OK
	if _, err := resolve(tctx.Workdir, filepath.Join(dir, "x.txt")); err != nil {
		t.Error(err)
	}
	// escape rejected
	if _, err := resolve(tctx.Workdir, "../../etc/passwd"); err == nil {
		t.Error("expected escape rejection")
	}
	if _, err := resolve(tctx.Workdir, "/etc/passwd"); err == nil {
		t.Error("expected absolute escape rejection")
	}
	// symlink escape rejected
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "link"))
	if _, err := resolve(tctx.Workdir, "link"); err == nil {
		t.Error("expected symlink escape rejection")
	}
}

func TestReadWrite(t *testing.T) {
	tctx, _ := testCtx(t)
	w := &WriteTool{}
	out, err := runTool(t, w, tctx, map[string]any{"path": "sub/f.txt", "content": "l1\nl2\nl3\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "wrote") {
		t.Errorf("write out = %q", out)
	}
	r := &ReadTool{}
	out, err = runTool(t, r, tctx, map[string]any{"path": "sub/f.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "1\tl1") || !strings.Contains(out, "3\tl3") {
		t.Errorf("read out = %q", out)
	}
	out, err = runTool(t, r, tctx, map[string]any{"path": "sub/f.txt", "offset": 2, "limit": 1})
	if err != nil {
		t.Fatal(err)
	}
	if out != "2\tl2\n" {
		t.Errorf("ranged read = %q", out)
	}
	// missing file
	if _, err := runTool(t, r, tctx, map[string]any{"path": "nope.txt"}); err == nil {
		t.Error("expected error for missing file")
	}
	// binary rejected
	os.WriteFile(filepath.Join(tctx.Workdir, "b.bin"), []byte{0, 1, 2, 3}, 0o644)
	if _, err := runTool(t, r, tctx, map[string]any{"path": "b.bin"}); err == nil {
		t.Error("expected error for binary file")
	}
	// escape rejected
	if _, err := runTool(t, w, tctx, map[string]any{"path": "../evil.txt", "content": "x"}); err == nil {
		t.Error("expected escape rejection on write")
	}
}

func TestEdit(t *testing.T) {
	tctx, _ := testCtx(t)
	w := &WriteTool{}
	runTool(t, w, tctx, map[string]any{"path": "e.txt", "content": "hello world\nfoo bar\n"})
	e := &EditTool{}
	out, err := runTool(t, e, tctx, map[string]any{
		"path": "e.txt", "old_string": "world", "new_string": "gopher",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "edited") {
		t.Errorf("edit out = %q", out)
	}
	r := &ReadTool{}
	out, _ = runTool(t, r, tctx, map[string]any{"path": "e.txt"})
	if !strings.Contains(out, "hello gopher") {
		t.Errorf("after edit = %q", out)
	}
	// not found
	if _, err := runTool(t, e, tctx, map[string]any{"path": "e.txt", "old_string": "zzz", "new_string": "q"}); err == nil {
		t.Error("expected not-found error")
	}
	// ambiguous
	runTool(t, w, tctx, map[string]any{"path": "a.txt", "content": "x\nx\n"})
	if _, err := runTool(t, e, tctx, map[string]any{"path": "a.txt", "old_string": "x", "new_string": "y"}); err == nil {
		t.Error("expected ambiguity error")
	}
}

func TestBash(t *testing.T) {
	tctx, _ := testCtx(t)
	b := &BashTool{}
	out, err := runTool(t, b, tctx, map[string]any{"command": "echo hi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hi") {
		t.Errorf("bash out = %q", out)
	}
	out, err = runTool(t, b, tctx, map[string]any{"command": "exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit code 3") {
		t.Errorf("bash exit = %q", out)
	}
	// runs in workdir
	out, _ = runTool(t, b, tctx, map[string]any{"command": "pwd"})
	if !strings.Contains(out, tctx.Workdir) {
		t.Errorf("bash pwd = %q, want workdir %s", out, tctx.Workdir)
	}
}

func TestGrep(t *testing.T) {
	tctx, _ := testCtx(t)
	w := &WriteTool{}
	runTool(t, w, tctx, map[string]any{"path": "a.go", "content": "package main\n// TODO fix\n"})
	runTool(t, w, tctx, map[string]any{"path": "b.txt", "content": "nothing\n"})
	g := &GrepTool{}
	out, err := runTool(t, g, tctx, map[string]any{"pattern": "TODO"})
	if err != nil {
		t.Fatal(err)
	}
	// The write gate gofmt-formats Go files, which puts a blank line after
	// the package clause, so the TODO lands on line 3.
	if !strings.Contains(out, "a.go:3:") {
		t.Errorf("grep out = %q", out)
	}
	out, _ = runTool(t, g, tctx, map[string]any{"pattern": "TODO", "include": "*.txt"})
	if out != "no matches" {
		t.Errorf("grep include = %q", out)
	}
	if _, err := runTool(t, g, tctx, map[string]any{"pattern": "([bad"}); err == nil {
		t.Error("expected bad regex error")
	}
}

func TestGlob(t *testing.T) {
	tctx, _ := testCtx(t)
	w := &WriteTool{}
	runTool(t, w, tctx, map[string]any{"path": "src/a.go", "content": "package a\n"})
	runTool(t, w, tctx, map[string]any{"path": "src/sub/b.go", "content": "package b\n"})
	runTool(t, w, tctx, map[string]any{"path": "README.md", "content": "x"})
	g := &GlobTool{}
	out, err := runTool(t, g, tctx, map[string]any{"pattern": "**/*.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "src/a.go") || !strings.Contains(out, "src/sub/b.go") {
		t.Errorf("glob ** = %q", out)
	}
	if strings.Contains(out, "README.md") {
		t.Errorf("glob leaked non-match: %q", out)
	}
	out, _ = runTool(t, g, tctx, map[string]any{"pattern": "*.md"})
	if out != "README.md" {
		t.Errorf("glob top-level = %q", out)
	}
	out, _ = runTool(t, g, tctx, map[string]any{"pattern": "**/*.zzz"})
	if out != "no matches" {
		t.Errorf("glob none = %q", out)
	}
}
