// Package providers defines the LLM provider abstraction for takumi.
// Any model backend (Anthropic, OpenAI, Google, OpenAI-compatible endpoints)
// implements the Provider interface and plugs into the agent loop.
package providers

import (
	"context"
	"time"
)

// Role of a message in the conversation.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is a single conversation turn. Tool results ride as RoleTool
// messages linked to the assistant's tool call via ToolCallID.
type Message struct {
	Role       Role
	Content    string // text content (may be empty when carrying tool calls/results)
	ToolCalls  []ToolCall
	ToolCallID string // set on RoleTool messages
	ToolName   string // set on RoleTool messages
}

// ToolCall is a complete, validated tool invocation from the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string // raw JSON object string
}

// ToolDef describes a tool exposed to the model.
type ToolDef struct {
	Name        string
	Description string
	Schema      map[string]any // JSON Schema for the arguments object
}

// ChatRequest is a single streaming completion request.
type ChatRequest struct {
	Model string
	// System is the static, cacheable system prompt prefix.
	System string
	// SystemDynamic is the per-session dynamic suffix (workdir, date, etc.).
	// Providers that support prompt caching put a cache breakpoint between
	// System and SystemDynamic. (Ported from Claude Code's
	// __SYSTEM_PROMPT_DYNAMIC_BOUNDARY__ + cacheScope engineering.)
	SystemDynamic string
	Messages      []Message
	Tools         []ToolDef
	MaxTokens     int
}

// Stream events emitted by providers. Providers accumulate streaming
// fragments internally and emit complete semantic events.
type StreamEvent struct {
	Type         StreamEventType
	TextDelta    string   // TypeTextDelta
	ToolCall     ToolCall // TypeToolCall (complete)
	StopReason   string   // TypeDone: "end_turn" | "tool_use" | "max_tokens" | ...
	Err          error         // TypeError
	Retryable    bool          // TypeError: transient failure the caller may retry
	RetryAfter   time.Duration // TypeError: server's retry-after hint (0 if none)
	Usage        *Usage   // TypeDone, when reported
}

type StreamEventType int

const (
	TypeTextDelta StreamEventType = iota
	TypeToolCall
	TypeDone
	TypeError
)

// Usage reports token consumption when the provider supplies it.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// Provider streams chat completions with tool support.
type Provider interface {
	// Name identifies the provider ("anthropic", "openai", ...).
	Name() string
	// Stream opens a streaming completion. The channel is closed when the
	// turn finishes or fails; a final TypeDone (or TypeError) is always sent.
	Stream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
}

// Registry maps provider names to constructors.
var registry = map[string]func(apiKey, baseURL, model string) Provider{}

// Register adds a provider constructor under name.
func Register(name string, ctor func(apiKey, baseURL, model string) Provider) {
	registry[name] = ctor
}

// New builds a provider by name. Unknown names return nil.
func New(name, apiKey, baseURL, model string) Provider {
	ctor, ok := registry[name]
	if !ok {
		return nil
	}
	return ctor(apiKey, baseURL, model)
}

// Names lists registered providers.
func Names() []string {
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	return out
}
