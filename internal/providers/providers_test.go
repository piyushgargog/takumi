package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func collectEvents(t *testing.T, ch <-chan StreamEvent) []StreamEvent {
	t.Helper()
	var out []StreamEvent
	timeout := time.After(10 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, e)
			if e.Type == TypeDone || e.Type == TypeError {
				// drain until close
				continue
			}
		case <-timeout:
			t.Fatal("timed out waiting for stream events")
		}
	}
}

func TestAnthropicStreamTextAndTool(t *testing.T) {
	sse := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu1\",\"name\":\"read\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"/x\\\"}\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":42}}\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") == "" {
			t.Error("missing x-api-key")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sse)
	}))
	defer srv.Close()

	p := New("anthropic", "test-key", srv.URL, "test-model")
	ch, err := p.Stream(context.Background(), ChatRequest{
		System:   "sys",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []ToolDef{{Name: "read", Description: "read a file", Schema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectEvents(t, ch)

	var texts []string
	var tools []ToolCall
	var done *StreamEvent
	for _, e := range events {
		switch e.Type {
		case TypeTextDelta:
			texts = append(texts, e.TextDelta)
		case TypeToolCall:
			tools = append(tools, e.ToolCall)
		case TypeDone:
			done = &e
		case TypeError:
			t.Fatalf("stream error: %v", e.Err)
		}
	}
	if strings.Join(texts, "") != "Hello" {
		t.Errorf("text = %q, want Hello", strings.Join(texts, ""))
	}
	if len(tools) != 1 || tools[0].Name != "read" || tools[0].ID != "tu1" {
		t.Errorf("tools = %+v", tools)
	}
	if !strings.Contains(tools[0].Arguments, "/x") {
		t.Errorf("args = %q, want path /x", tools[0].Arguments)
	}
	if done == nil || done.StopReason != "tool_use" {
		t.Errorf("done = %+v", done)
	}
	if done.Usage.InputTokens != 10 || done.Usage.OutputTokens != 42 {
		t.Errorf("usage = %+v", done.Usage)
	}
}

func TestAnthropicHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()

	p := New("anthropic", "bad", srv.URL, "m")
	ch, err := p.Stream(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	events := collectEvents(t, ch)
	if len(events) != 1 || events[0].Type != TypeError {
		t.Fatalf("events = %+v, want single TypeError", events)
	}
	if !strings.Contains(events[0].Err.Error(), "401") {
		t.Errorf("err = %v, want 401", events[0].Err)
	}
}

func TestOpenAICompatStream(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc1\",\"function\":{\"name\":\"bash\",\"arguments\":\"{\\\"cmd\\\":\"}}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"ls\\\"}\"}}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":9}}\n\n" +
		"data: [DONE]\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("auth = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, sse)
	}))
	defer srv.Close()

	p := New("openai", "k", srv.URL, "m")
	ch, err := p.Stream(context.Background(), ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []ToolDef{{Name: "bash", Description: "run cmd"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectEvents(t, ch)

	var text string
	var tools []ToolCall
	var done *StreamEvent
	for _, e := range events {
		switch e.Type {
		case TypeTextDelta:
			text += e.TextDelta
		case TypeToolCall:
			tools = append(tools, e.ToolCall)
		case TypeDone:
			done = &e
		case TypeError:
			t.Fatalf("stream error: %v", e.Err)
		}
	}
	if text != "Hi" {
		t.Errorf("text = %q", text)
	}
	if len(tools) != 1 || tools[0].Name != "bash" || tools[0].ID != "tc1" {
		t.Errorf("tools = %+v", tools)
	}
	if !strings.Contains(tools[0].Arguments, "ls") {
		t.Errorf("args = %q", tools[0].Arguments)
	}
	if done == nil || done.StopReason != "tool_calls" {
		t.Errorf("done = %+v", done)
	}
	if done.Usage.InputTokens != 5 || done.Usage.OutputTokens != 9 {
		t.Errorf("usage = %+v", done.Usage)
	}
}

func TestUnknownProvider(t *testing.T) {
	if p := New("nope", "", "", ""); p != nil {
		t.Error("expected nil for unknown provider")
	}
}
