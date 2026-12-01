package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// OpenAICompatProvider talks to any OpenAI Chat Completions-compatible
// endpoint: OpenAI, OpenRouter, DeepSeek, Ollama, LM Studio, etc.
type OpenAICompatProvider struct {
	name    string
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

func openAICompatCtor(name, defaultBase, defaultModel string) func(apiKey, baseURL, model string) Provider {
	return func(apiKey, baseURL, model string) Provider {
		if baseURL == "" {
			baseURL = defaultBase
		}
		if model == "" {
			model = defaultModel
		}
		return &OpenAICompatProvider{
			name:    name,
			apiKey:  apiKey,
			baseURL: strings.TrimSuffix(baseURL, "/"),
			model:   model,
			client:  &http.Client{Timeout: 0},
		}
	}
}

func init() {
	Register("openai", openAICompatCtor("openai", "https://api.openai.com/v1", "gpt-5"))
	Register("openrouter", openAICompatCtor("openrouter", "https://openrouter.ai/api/v1", "nvidia/nemotron-3-super-120b-a12b:free"))
	Register("deepseek", openAICompatCtor("deepseek", "https://api.deepseek.com/v1", "deepseek-chat"))
	Register("ollama", openAICompatCtor("ollama", "http://localhost:11434/v1", "qwen3:8b"))
}

func (p *OpenAICompatProvider) Name() string { return p.name }

func (p *OpenAICompatProvider) Stream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	model := req.Model
	if model == "" {
		model = p.model
	}
	msgs := make([]map[string]any, 0, len(req.Messages)+1)
	if req.System != "" {
		system := req.System
		if strings.TrimSpace(req.SystemDynamic) != "" {
			system += "\n\n" + req.SystemDynamic
		}
		msgs = append(msgs, map[string]any{"role": "system", "content": system})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, openAIMessage(m))
	}
	var tools []map[string]any
	for _, t := range req.Tools {
		schema := t.Schema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		tools = append(tools, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  schema,
			},
		})
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	bodyMap := map[string]any{
		"model":       model,
		"messages":    msgs,
		"max_tokens":  maxTokens,
		"stream":      true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(tools) > 0 {
		bodyMap["tools"] = tools
		bodyMap["tool_choice"] = "auto"
	}
	body, _ := json.Marshal(bodyMap)

	httpReq, err := http.NewRequestWithContext(ctx, "POST", p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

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
			reqErr := fmt.Errorf("%s: HTTP %d: %s", p.name, resp.StatusCode, truncate(errBody.String(), 500))
			emit(StreamEvent{Type: TypeError,
				Err:        reqErr,
				Retryable:  ClassifyRetryable(reqErr, resp.StatusCode),
				RetryAfter: parseRetryAfter(resp.Header),
			})
			return
		}

		// Accumulate tool calls by index.
		type pendingTC struct {
			id        string
			name      string
			arguments strings.Builder
		}
		pending := map[int]*pendingTC{}
		order := []int{}
		usage := &Usage{}
		stopReason := "stop"

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content   *string `json:"content"`
						ToolCalls []struct {
							Index    int `json:"index"`
							ID       *string `json:"id"`
							Function struct {
								Name      *string `json:"name"`
								Arguments *string `json:"arguments"`
							} `json:"function"`
						} `json:"tool_calls"`
					} `json:"delta"`
					FinishReason *string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					PromptTokens     int `json:"prompt_tokens"`
					CompletionTokens int `json:"completion_tokens"`
				} `json:"usage"`
			}
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				continue
			}
			if chunk.Usage != nil {
				usage.InputTokens = chunk.Usage.PromptTokens
				usage.OutputTokens = chunk.Usage.CompletionTokens
			}
			for _, c := range chunk.Choices {
				if c.FinishReason != nil && *c.FinishReason != "" {
					stopReason = *c.FinishReason
				}
				if c.Delta.Content != nil && *c.Delta.Content != "" {
					if !emit(StreamEvent{Type: TypeTextDelta, TextDelta: *c.Delta.Content}) {
						return
					}
				}
				for _, tc := range c.Delta.ToolCalls {
					pt, ok := pending[tc.Index]
					if !ok {
						pt = &pendingTC{}
						pending[tc.Index] = pt
						order = append(order, tc.Index)
					}
					if tc.ID != nil {
						pt.id += *tc.ID
					}
					if tc.Function.Name != nil {
						pt.name += *tc.Function.Name
					}
					if tc.Function.Arguments != nil {
						pt.arguments.WriteString(*tc.Function.Arguments)
					}
				}
			}
		}
		if err := scanner.Err(); err != nil {
			emit(StreamEvent{Type: TypeError, Err: fmt.Errorf("%s stream read: %w", p.name, err), Retryable: true})
			return
		}
		for _, idx := range order {
			pt := pending[idx]
			args := pt.arguments.String()
			if args == "" {
				args = "{}"
			}
			if !emit(StreamEvent{Type: TypeToolCall, ToolCall: ToolCall{ID: pt.id, Name: pt.name, Arguments: args}}) {
				return
			}
		}
		emit(StreamEvent{Type: TypeDone, StopReason: stopReason, Usage: usage})
	}()
	return ch, nil
}

func openAIMessage(m Message) map[string]any {
	switch m.Role {
	case RoleTool:
		return map[string]any{
			"role":         "tool",
			"tool_call_id": m.ToolCallID,
			"content":      m.Content,
		}
	case RoleAssistant:
		out := map[string]any{"role": "assistant"}
		if m.Content != "" {
			out["content"] = m.Content
		} else {
			out["content"] = nil
		}
		if len(m.ToolCalls) > 0 {
			tcs := make([]map[string]any, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				tcs = append(tcs, map[string]any{
					"id":   tc.ID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": tc.Arguments,
					},
				})
			}
			out["tool_calls"] = tcs
		}
		return out
	default:
		return map[string]any{"role": "user", "content": m.Content}
	}
}

