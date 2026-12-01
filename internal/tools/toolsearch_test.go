package tools

import (
	"context"
	"encoding/json"
	"testing"
)

func TestToolSearchDiscovery(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&stubTool{name: "write", desc: "write a file"})
	reg.Register(&stubTool{name: "bash", desc: "run shell command"})
	var discovered []string
	RegisterToolSearch(reg, func(names []string) { discovered = names })

	ts, ok := reg.Get("tool_search")
	if !ok {
		t.Fatal("tool_search not registered")
	}
	out, err := ts.Execute(context.Background(), &Context{Workdir: t.TempDir()}, []byte(`{"query":"write a file"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !contains(out, "write") {
		t.Errorf("expected write in results: %q", out)
	}
	if len(discovered) == 0 {
		t.Error("onDiscover not called")
	}
	if !ts.IsReadOnly() || !ts.IsConcurrencySafe() {
		t.Error("tool_search should be read-only and concurrency-safe")
	}
}

func TestToolSearchNoMatch(t *testing.T) {
	reg := NewRegistry()
	RegisterToolSearch(reg, nil)
	ts, _ := reg.Get("tool_search")
	out, _ := ts.Execute(context.Background(), &Context{}, []byte(`{"query":"fly to the moon"}`))
	if !contains(out, "no tools match") {
		t.Errorf("expected no-match message: %q", out)
	}
}

type stubTool struct {
	name string
	desc string
}

func (s *stubTool) Name() string        { return s.name }
func (s *stubTool) Description() string { return s.desc }
func (s *stubTool) Schema() map[string]any {
	return map[string]any{"type": "object"}
}
func (s *stubTool) Execute(ctx context.Context, tctx *Context, args json.RawMessage) (string, error) {
	return "ok", nil
}
func (s *stubTool) IsReadOnly() bool       { return false }
func (s *stubTool) IsConcurrencySafe() bool { return false }

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
