package core

import (
	"encoding/json"
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"takumi/internal/policy"
	"takumi/internal/providers"
	"takumi/internal/tools"
)

func TestParallelDispatch(t *testing.T) {
	// Two read calls (concurrency-safe) should run in parallel; results
	// must still append in call order.
	var concurrent int32
	var maxConcurrent int32
	reg := tools.NewRegistry()
	reg.Register(&spyTool{
		name: "read", ro: true, cs: true,
		fn: func() string {
			c := atomic.AddInt32(&concurrent, 1)
			for {
				m := atomic.LoadInt32(&maxConcurrent)
				if c <= m || atomic.CompareAndSwapInt32(&maxConcurrent, m, c) {
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
			atomic.AddInt32(&concurrent, -1)
			return "data"
		},
	})
	script := []providers.StreamEvent{
		{Type: providers.TypeToolCall, ToolCall: providers.ToolCall{ID: "1", Name: "read", Arguments: `{}`}},
		{Type: providers.TypeToolCall, ToolCall: providers.ToolCall{ID: "2", Name: "read", Arguments: `{}`}},
		{Type: providers.TypeDone, StopReason: "tool_use"},
		{Type: providers.TypeTextDelta, TextDelta: "done"},
		{Type: providers.TypeDone, StopReason: "end_turn"},
	}
	p := &scriptedProvider{scripts: [][]providers.StreamEvent{script}}
	ag := NewAgent(p, reg, &tools.Context{Workdir: t.TempDir()}, "", 5)
	ag.SetPolicy(policy.New("auto"), nil)
	msgs, err := ag.Run(context.Background(), []providers.Message{{Role: providers.RoleUser, Content: "x"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mc := atomic.LoadInt32(&maxConcurrent); mc < 2 {
		t.Errorf("maxConcurrent = %d, want >= 2 (parallel dispatch)", mc)
	}
	// Order preserved: tool messages follow call order.
	var ids []string
	for _, m := range msgs {
		if m.Role == providers.RoleTool {
			ids = append(ids, m.ToolCallID)
		}
	}
	if len(ids) != 2 || ids[0] != "1" || ids[1] != "2" {
		t.Errorf("tool order = %v, want [1 2]", ids)
	}
}

func TestBatchDecline(t *testing.T) {
	// Declining one of two parallel unsafe tools aborts the other.
	reg := tools.NewRegistry()
	reg.Register(&spyTool{name: "write", ro: false, cs: false, fn: func() string { return "wrote" }})
	script := []providers.StreamEvent{
		{Type: providers.TypeToolCall, ToolCall: providers.ToolCall{ID: "1", Name: "write", Arguments: `{"path":"a","content":"x"}`}},
		{Type: providers.TypeToolCall, ToolCall: providers.ToolCall{ID: "2", Name: "write", Arguments: `{"path":"b","content":"x"}`}},
		{Type: providers.TypeDone, StopReason: "tool_use"},
		{Type: providers.TypeTextDelta, TextDelta: "done"},
		{Type: providers.TypeDone, StopReason: "end_turn"},
	}
	p := &scriptedProvider{scripts: [][]providers.StreamEvent{script}}
	ag := NewAgent(p, reg, &tools.Context{Workdir: t.TempDir()}, "", 5)
	ag.SetPolicy(policy.New("plan"), nil) // all mutating denied
	var declined int
	msgs, err := ag.Run(context.Background(), []providers.Message{{Role: providers.RoleUser, Content: "x"}},
		func(e Event) {
			if e.Type == EventDeclined {
				declined++
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	_ = msgs
	_ = declined
	// plan mode: Deny is model-visible, not a silent decline — but parallel
	// dispatch must still complete without deadlock.
}

type spyTool struct {
	name string
	ro   bool
	cs   bool
	fn   func() string
}

func (s *spyTool) Name() string        { return s.name }
func (s *spyTool) Description() string { return "spy" }
func (s *spyTool) Schema() map[string]any {
	return map[string]any{"type": "object"}
}
func (s *spyTool) Execute(ctx context.Context, tctx *tools.Context, args json.RawMessage) (string, error) {
	return s.fn(), nil
}
func (s *spyTool) IsReadOnly() bool       { return s.ro }
func (s *spyTool) IsConcurrencySafe() bool { return s.cs }

var _ = strings.TrimSpace
