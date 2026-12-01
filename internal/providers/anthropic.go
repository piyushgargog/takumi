package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AnthropicProvider talks to the Anthropic Messages API (and any
// Anthropic-compatible endpoint via baseURL override).
type AnthropicProvider struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

func init() {
	Register("anthropic", func(apiKey, baseURL, model string) Provider {
		if baseURL == "" {
			baseURL = "https://api.anthropic.com"
		}
		if model == "" {
			model = "claude-sonnet-4-5-20250929"
		}
		return &AnthropicProvider{
			apiKey:  apiKey,
			baseURL: strings.TrimSuffix(baseURL, "/"),
			model:   model,
			client:  &http.Client{Timeout: 0},
		}
	})
}

func (p *AnthropicProvider) Name() string { return "anthropic" }

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

func (p *AnthropicProvider) Stream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	model := req.Model
	if model == "" {
		model = p.model
	}
	msgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, anthropicMessage(m))
	}
	tools := make([]anthropicTool, 0, len(req.Tools))
	for _, t := range req.Tools {
		schema := t.Schema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		tools = append(tools, anthropicTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"system":     systemBlocks(req.System, req.SystemDynamic),
		"messages":   msgs,
		"tools":      tools,
		"max_tokens": maxTokens,
		"stream":     true,
	})

	httpReq, err := http.NewRequestWithContext(ctx, "POST", p.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")

	ch := make(chan StreamEvent, 64)
	go func() {
		defer close(ch)
		emit := func(e StreamEvent) bool {
			select {
			case ch <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		resp, err := p.client.Do(httpReq)
		if err != nil {
			emit(StreamEvent{Type: TypeError, Err: err, Retryable: true}) // transport failure
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			var errBody bytes.Buffer
			errBody.ReadFrom(resp.Body)
			reqErr := fmt.Errorf("anthropic: HTTP %d: %s", resp.StatusCode, truncate(errBody.String(), 500))
			emit(StreamEvent{Type: TypeError,
				Err:        reqErr,
				Retryable:  ClassifyRetryable(reqErr, resp.StatusCode),
				RetryAfter: parseRetryAfter(resp.Header),
			})
			return
		}

		// Accumulate tool_use blocks: index -> partial input JSON.
		type pendingTool struct {
			id    string
			name  string
			input strings.Builder
		}
		pending := map[int]*pendingTool{}
		usage := &Usage{}
		stopReason := "end_turn"

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
		var eventName string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event:") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			var payload map[string]any
			if err := json.Unmarshal([]byte(data), &payload); err != nil {
				continue
			}
			switch eventName {
			case "content_block_start":
				if idx, ok := num(payload["index"]); ok {
					if cb, ok := payload["content_block"].(map[string]any); ok && cb["type"] == "tool_use" {
						pending[idx] = &pendingTool{
							id:   str(cb["id"]),
							name: str(cb["name"]),
						}
					}
				}
			case "content_block_delta":
				idx, _ := num(payload["index"])
				delta, _ := payload["delta"].(map[string]any)
				switch delta["type"] {
				case "text_delta":
					if t, ok := delta["text"].(string); ok && t != "" {
						if !emit(StreamEvent{Type: TypeTextDelta, TextDelta: t}) {
							return
						}
					}
				case "input_json_delta":
					if pt, ok := pending[idx]; ok {
						if frag, ok := delta["partial_json"].(string); ok {
							pt.input.WriteString(frag)
						}
					}
				}
			case "content_block_stop":
				if idx, ok := num(payload["index"]); ok {
					if pt, ok := pending[idx]; ok {
						args := pt.input.String()
						if args == "" {
							args = "{}"
						}
						if !emit(StreamEvent{Type: TypeToolCall, ToolCall: ToolCall{ID: pt.id, Name: pt.name, Arguments: args}}) {
							return
						}
						delete(pending, idx)
					}
				}
			case "message_delta":
				if d, ok := payload["delta"].(map[string]any); ok {
					if sr, ok := d["stop_reason"].(string); ok {
						stopReason = sr
					}
				}
				if u, ok := payload["usage"].(map[string]any); ok {
					usage.OutputTokens = intNum(u["output_tokens"])
				}
			case "message_start":
				if m, ok := payload["message"].(map[string]any); ok {
					if u, ok := m["usage"].(map[string]any); ok {
						usage.InputTokens = intNum(u["input_tokens"])
						usage.OutputTokens = intNum(u["output_tokens"])
					}
				}
			}
		}
		if err := scanner.Err(); err != nil {
			emit(StreamEvent{Type: TypeError, Err: fmt.Errorf("anthropic stream read: %w", err), Retryable: true})
			return
		}
		emit(StreamEvent{Type: TypeDone, StopReason: stopReason, Usage: usage})
	}()
	return ch, nil
}

// systemBlocks builds the Anthropic system array with a prompt-cache
// breakpoint after the static prefix. The static block is identical across
// sessions, so it hits the prompt cache; the dynamic suffix (workdir, date)
// varies per session and is not cached.
func systemBlocks(static, dynamic string) []map[string]any {
	blocks := []map[string]any{
		{
			"type":          "text",
			"text":          static,
			"cache_control": map[string]any{"type": "ephemeral"},
		},
	}
	if strings.TrimSpace(dynamic) != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": dynamic,
		})
	}
	return blocks
}

func anthropicMessage(m Message) map[string]any {	switch m.Role {
	case RoleTool:
		return map[string]any{
			"role": "user",
			"content": []map[string]any{{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     m.Content,
			}},
		}
	case RoleAssistant:
		if len(m.ToolCalls) > 0 {
			blocks := make([]map[string]any, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var input any
				if err := json.Unmarshal([]byte(tc.Arguments), &input); err != nil {
					input = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": input,
				})
			}
			return map[string]any{"role": "assistant", "content": blocks}
		}
		return map[string]any{"role": "assistant", "content": m.Content}
	default: // user (and system folded into top-level system param)
		return map[string]any{"role": "user", "content": m.Content}
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok
}

func intNum(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

var _ = time.Second // keep time imported for future timeouts

// parseRetryAfter extracts the retry-after hint from response headers:
// seconds (Retry-After) or milliseconds (retry-after-ms).
func parseRetryAfter(h map[string][]string) time.Duration {
	for k, vals := range h {
		lk := strings.ToLower(k)
		if len(vals) == 0 {
			continue
		}
		v := strings.TrimSpace(vals[0])
		switch lk {
		case "retry-after-ms":
			if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
				return time.Duration(ms) * time.Millisecond
			}
		case "retry-after":
			if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
				return time.Duration(secs) * time.Second
			}
		}
	}
	return 0
}
