package core

import (
	"testing"

	"takumi/internal/providers"
)

func TestBatchAllFormatErrors(t *testing.T) {
	bad := []providers.Message{
		{Role: providers.RoleTool, Content: "error: tools: bad arguments: unexpected field"},
		{Role: providers.RoleTool, Content: "error: unknown tool \"bogus\""},
	}
	if !batchAllFormatErrors(bad) {
		t.Fatal("all-malformed batch must count as a format strike")
	}
	mixed := []providers.Message{
		{Role: providers.RoleTool, Content: "error: tools: bad arguments: unexpected field"},
		{Role: providers.RoleTool, Content: "wrote 42 bytes to main.go"},
	}
	if batchAllFormatErrors(mixed) {
		t.Fatal("a batch with a successful call must reset the streak")
	}
	semantic := []providers.Message{
		{Role: providers.RoleTool, Content: "error: edit: old_string not found in main.go"},
	}
	if batchAllFormatErrors(semantic) {
		t.Fatal("semantic tool errors are feedback, not format errors")
	}
	if batchAllFormatErrors(nil) {
		t.Fatal("empty batch must not count")
	}
}
