package compact

import (
	"strings"
	"testing"

	"takumi/internal/providers"
)

func mkmsg(role providers.Role, size int) providers.Message {
	return providers.Message{Role: role, Content: strings.Repeat("x", size)}
}

func TestEstimateTokens(t *testing.T) {
	msgs := []providers.Message{
		mkmsg(providers.RoleUser, 400),      // ~100 tokens
		mkmsg(providers.RoleAssistant, 400), // ~100 tokens
	}
	if got := EstimateTokens(msgs); got != 200 {
		t.Errorf("EstimateTokens = %d, want 200", got)
	}
	// Tool calls count too.
	msgs = []providers.Message{{
		Role:      providers.RoleAssistant,
		ToolCalls: []providers.ToolCall{{Name: "read", Arguments: strings.Repeat("y", 400)}},
	}}
	if got := EstimateTokens(msgs); got < 100 {
		t.Errorf("tool call tokens = %d, want >= 100", got)
	}
}

func TestFindCutPointFits(t *testing.T) {
	msgs := []providers.Message{
		mkmsg(providers.RoleUser, 400),
		mkmsg(providers.RoleAssistant, 400),
	}
	if got := FindCutPoint(msgs, 20000); got != 0 {
		t.Errorf("FindCutPoint (fits) = %d, want 0", got)
	}
}

func TestFindCutPointCutsAtUserBoundary(t *testing.T) {
	// 10 turns of 4000 chars each (~1000 tokens/msg, 10k total).
	var msgs []providers.Message
	for i := 0; i < 10; i++ {
		msgs = append(msgs, mkmsg(providers.RoleUser, 4000))
		msgs = append(msgs, mkmsg(providers.RoleAssistant, 4000))
	}
	// keepRecent = 3000 tokens -> keep ~3 messages (~3000 tokens).
	cut := FindCutPoint(msgs, 3000)
	if cut <= 0 || cut >= len(msgs) {
		t.Fatalf("cut = %d, want in (0, %d)", cut, len(msgs))
	}
	if msgs[cut].Role != providers.RoleUser {
		t.Errorf("cut at index %d with role %q, want user boundary", cut, msgs[cut].Role)
	}
	// Kept tail should be roughly keepRecentTokens.
	kept := EstimateTokens(msgs[cut:])
	if kept < 2000 || kept > 5000 {
		t.Errorf("kept tail = %d tokens, want ~3000", kept)
	}
}

func TestFindCutPointKeepsLastMessage(t *testing.T) {
	// All-assistant messages (no user boundary): must still keep the last one.
	var msgs []providers.Message
	for i := 0; i < 5; i++ {
		msgs = append(msgs, mkmsg(providers.RoleAssistant, 4000))
	}
	cut := FindCutPoint(msgs, 1000)
	if cut != len(msgs)-1 {
		t.Errorf("cut = %d, want %d (last message)", cut, len(msgs)-1)
	}
}

func TestShouldCompact(t *testing.T) {
	if !ShouldCompact(190000, 200000, 16000) {
		t.Error("190000 > 200000-16000 should compact")
	}
	if ShouldCompact(100000, 200000, 16000) {
		t.Error("100000 should not compact")
	}
	if ShouldCompact(999999, 0, 16000) {
		t.Error("unknown window should not compact")
	}
}
