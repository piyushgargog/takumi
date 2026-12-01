package providers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSystemCacheBlocks(t *testing.T) {
	var gotSystem []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		json.Unmarshal(body, &req)
		if s, ok := req["system"].([]any); ok {
			for _, b := range s {
				gotSystem = append(gotSystem, b.(map[string]any))
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
	}))
	defer srv.Close()

	p := New("anthropic", "k", srv.URL, "m")
	ch, _ := p.Stream(t.Context(), ChatRequest{System: "STATIC", SystemDynamic: "DYNAMIC"})
	for range ch {
	}
	if len(gotSystem) != 2 {
		t.Fatalf("system blocks = %d, want 2", len(gotSystem))
	}
	if gotSystem[0]["text"] != "STATIC" {
		t.Errorf("block 0 text = %v", gotSystem[0]["text"])
	}
	cc, ok := gotSystem[0]["cache_control"].(map[string]any)
	if !ok || cc["type"] != "ephemeral" {
		t.Errorf("block 0 missing cache_control: %v", gotSystem[0])
	}
	if gotSystem[1]["text"] != "DYNAMIC" {
		t.Errorf("block 1 text = %v", gotSystem[1]["text"])
	}
	if _, ok := gotSystem[1]["cache_control"]; ok {
		t.Errorf("dynamic block should not be cached")
	}
}
