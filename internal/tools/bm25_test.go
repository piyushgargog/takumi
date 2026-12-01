package tools

import "testing"

func TestBM25Rank(t *testing.T) {
	names := []string{"read", "write", "edit", "bash", "grep", "glob"}
	texts := map[string]string{
		"read":  "Read a file from disk",
		"write": "Write content to a file",
		"edit":  "Edit a file with replacements",
		"bash":  "Run a shell command",
		"grep":  "Search text in files",
		"glob":  "Find files by pattern",
	}
	idx := newBM25Index(names, func(n string) string { return texts[n] })

	// "shell command" should rank bash first
	if got := idx.rank("shell command"); len(got) == 0 || got[0] != "bash" {
		t.Errorf("rank(shell command)[0] = %v, want bash", got)
	}
	// "write file" should rank write first
	if got := idx.rank("write file"); len(got) == 0 || got[0] != "write" {
		t.Errorf("rank(write file)[0] = %v, want write", got)
	}
	// vague query still returns something sensible
	if got := idx.rank("modify"); len(got) == 0 {
		t.Error("rank(modify) returned nothing")
	}
}
