package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParse(t *testing.T) {
	data := []byte(`---
name: review
description: Review code for bugs
---
# Review skill
Do the review.`)
	s, err := Parse("/x/review/SKILL.md", data)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "review" || s.Description != "Review code for bugs" {
		t.Errorf("got %+v", s)
	}
	if s.Body != "# Review skill\nDo the review." {
		t.Errorf("body = %q", s.Body)
	}
}

func TestLoadDir(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "my-skill"), 0755)
	os.WriteFile(filepath.Join(dir, "my-skill", "SKILL.md"),
		[]byte("---\ndescription: test skill\n---\nbody"), 0644)
	got := LoadDir(dir)
	if len(got) != 1 || got[0].Name != "my-skill" {
		t.Errorf("got %v", got)
	}
}

func TestFormatForPrompt(t *testing.T) {
	out := FormatForPrompt([]*Skill{{Name: "x", Description: "y"}})
	if out == "" {
		t.Error("empty")
	}
	if FormatForPrompt(nil) != "" {
		t.Error("nil should be empty")
	}
}
