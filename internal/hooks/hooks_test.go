package hooks

import (
	"context"
	"testing"
	"time"
)

func TestFireAllow(t *testing.T) {
	m := New(map[string][]Hook{
		"PreToolUse": {{Command: `echo '{"decision":"allow"}'`}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := m.Fire(ctx, Input{Hook: PreToolUse, ToolName: "read"})
	if res.Decision != DecisionAllow {
		t.Errorf("decision = %v", res.Decision)
	}
}

func TestFireBlock(t *testing.T) {
	m := New(map[string][]Hook{
		"PreToolUse": {{Command: `echo '{"decision":"block","reason":"nope"}'`}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := m.Fire(ctx, Input{Hook: PreToolUse, ToolName: "bash"})
	if res.Decision != DecisionBlock || res.Reason != "nope" {
		t.Errorf("result = %+v", res)
	}
}

func TestFireErrorFailsClosed(t *testing.T) {
	m := New(map[string][]Hook{
		"PreToolUse": {{Command: `exit 3`}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := m.Fire(ctx, Input{Hook: PreToolUse})
	if res.Decision != DecisionBlock {
		t.Errorf("error should fail closed, got %v", res.Decision)
	}
}

func TestFireEmptyOutputAllows(t *testing.T) {
	m := New(map[string][]Hook{
		"PostToolUse": {{Command: `true`}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := m.Fire(ctx, Input{Hook: PostToolUse})
	if res.Decision != DecisionAllow {
		t.Errorf("empty output should allow, got %v", res.Decision)
	}
}

func TestNoHooks(t *testing.T) {
	m := New(nil)
	if m.Has(PreToolUse) {
		t.Error("should have no hooks")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := m.Fire(ctx, Input{Hook: PreToolUse})
	if res.Decision != DecisionAllow {
		t.Errorf("no hooks should allow, got %v", res.Decision)
	}
}
