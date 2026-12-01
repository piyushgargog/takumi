// Package compact implements Takumi's context compaction algorithm
// (ported from Pi's packages/coding-agent/src/core/compaction/):
// when context fills up, summarize only the OLD messages and keep the
// recent ones verbatim, cutting at a clean turn boundary.
package compact

import (
	"takumi/internal/providers"
)

const (
	// DefaultReserveTokens mirrors Pi's compaction reserve: start compacting
	// when estimated tokens exceed contextWindow - reserve.
	DefaultReserveTokens = 16000
	// DefaultKeepRecentTokens mirrors Pi's keepRecentTokens: how much of the
	// tail to keep verbatim after the cut point.
	DefaultKeepRecentTokens = 20000
	// charsPerToken is the rough estimation ratio (Pi uses a similar heuristic).
	charsPerToken = 4
)

// messageTokens estimates tokens for one message, including tool calls
// (name + arguments ride in the request too).
func messageTokens(m providers.Message) int {
	n := len(m.Content)
	for _, tc := range m.ToolCalls {
		n += len(tc.Name) + len(tc.Arguments)
	}
	n += len(m.ToolCallID) + len(m.ToolName)
	if n <= 0 {
		return 1
	}
	return n / charsPerToken
}

// EstimateTokens sums the rough token estimate over messages.
func EstimateTokens(msgs []providers.Message) int {
	total := 0
	for _, m := range msgs {
		total += messageTokens(m)
	}
	return total
}

// ShouldCompact reports whether compaction should trigger given the
// estimated token count and the model's context window.
func ShouldCompact(estimatedTokens, contextWindow, reserveTokens int) bool {
	if contextWindow <= 0 {
		return false
	}
	return estimatedTokens > contextWindow-reserveTokens
}

// FindCutPoint returns the index i such that msgs[:i] should be summarized
// and msgs[i:] kept verbatim (~keepRecentTokens worth). The cut lands on a
// user-message boundary so no turn is split in half; tool-result messages
// stay glued to their assistant turn.
//
// Returns 0 when everything fits (nothing to summarize), and len(msgs) is
// never returned — at least the final user message is always kept.
func FindCutPoint(msgs []providers.Message, keepRecentTokens int) int {
	if len(msgs) == 0 || EstimateTokens(msgs) <= keepRecentTokens {
		return 0
	}
	// Walk back from the end accumulating tokens.
	acc := 0
	cut := len(msgs)
	for i := len(msgs) - 1; i >= 0; i-- {
		acc += messageTokens(msgs[i])
		if acc > keepRecentTokens {
			cut = i
			break
		}
	}
	if cut >= len(msgs) {
		cut = len(msgs) - 1
	}
	// Snap forward to a user boundary: don't split a turn. Scan forward
	// from cut for the next user message; the summary covers everything
	// before it. Never cut past the last message.
	for i := cut; i < len(msgs); i++ {
		if msgs[i].Role == providers.RoleUser {
			// Keep at least one message after the summary point; if this
			// user message is the final one, back off one so the tail
			// isn't just the summary.
			if i == len(msgs)-1 && i > 0 {
				return i - 1
			}
			return i
		}
	}
	// No user message at/after cut: keep the last message verbatim.
	if len(msgs) > 1 {
		return len(msgs) - 1
	}
	return 0
}
