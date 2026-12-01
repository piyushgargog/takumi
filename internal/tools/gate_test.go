package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteRejectsBadGo(t *testing.T) {
	tctx, dir := testCtx(t)
	_, err := runTool(t, &WriteTool{}, tctx, map[string]any{
		"path":    "bad.go",
		"content": "package main\n\nfunc broken( {\n",
	})
	if err == nil {
		t.Fatal("expected syntax error to reject the write")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "bad.go")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected write must not create the file, stat err = %v", statErr)
	}
}

func TestWriteFormatsGo(t *testing.T) {
	tctx, dir := testCtx(t)
	if _, err := runTool(t, &WriteTool{}, tctx, map[string]any{
		"path":    "main.go",
		"content": "package main\n\nfunc  main() {}\n",
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "package main\n\nfunc main() {}\n" {
		t.Fatalf("written Go was not gofmt-formatted:\n%s", data)
	}
}

func TestEditRejectsBadGo(t *testing.T) {
	tctx, dir := testCtx(t)
	orig := "package main\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runTool(t, &EditTool{}, tctx, map[string]any{
		"path":       "main.go",
		"old_string": "func main() {}",
		"new_string": "func main( {}",
	})
	if err == nil {
		t.Fatal("expected syntax error to reject the edit")
	}
	data, readErr := os.ReadFile(filepath.Join(dir, "main.go"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != orig {
		t.Fatalf("rejected edit changed the file:\n%s", data)
	}
}

func TestWriteNonGoUnchanged(t *testing.T) {
	tctx, dir := testCtx(t)
	content := "func broken( { this is a note, not Go\n"
	if _, err := runTool(t, &WriteTool{}, tctx, map[string]any{
		"path":    "notes.txt",
		"content": content,
	}); err != nil {
		t.Fatalf("non-Go write must pass through: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Fatalf("non-Go content changed:\n%s", data)
	}
}

func TestTruncateKeepsHeadAndTail(t *testing.T) {
	s := strings.Repeat("a", MaxOutputBytes) + strings.Repeat("b", 5000) + "ENDMARKER"
	out := truncateOutput(s)
	if !strings.HasPrefix(out, "aaaa") {
		t.Fatal("truncated output lost its head")
	}
	if !strings.HasSuffix(out, "ENDMARKER") {
		t.Fatal("truncated output lost its tail")
	}
	if !strings.Contains(out, "omitted from the middle") {
		t.Fatal("truncated output is missing the elision marker")
	}
	if len(out) >= len(s) {
		t.Fatalf("truncated output not shorter: %d vs %d", len(out), len(s))
	}
}
