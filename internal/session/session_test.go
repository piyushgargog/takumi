package session

import (
	"os"
	"path/filepath"
	"testing"

	"takumi/internal/providers"
)

func TestSaveLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	s := New("openrouter", "test-model")
	s.Messages = append(s.Messages,
		providers.Message{Role: providers.RoleUser, Content: "hello"},
		providers.Message{Role: providers.RoleAssistant, Content: "hi"},
		providers.Message{Role: providers.RoleTool, Content: "out", ToolCallID: "1", ToolName: "read"},
	)
	s.TotalIn = 100
	s.TotalOut = 20
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Messages) != 3 {
		t.Errorf("messages = %d", len(loaded.Messages))
	}
	if loaded.Messages[2].ToolCallID != "1" || loaded.Messages[2].ToolName != "read" {
		t.Errorf("tool fields lost: %+v", loaded.Messages[2])
	}
	if loaded.TotalIn != 100 || loaded.TotalOut != 20 {
		t.Error("totals lost")
	}
}

func TestLoadByPrefix(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	s := New("p", "m")
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(s.ID[:12])
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ID != s.ID {
		t.Error("prefix load mismatch")
	}
	if _, err := Load("nonexistent"); err == nil {
		t.Error("expected error for unknown id")
	}
}

func TestListLatest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if _, err := os.Stat(filepath.Join(dir, ".takumi", "sessions")); !os.IsNotExist(err) {
		// fine either way
	}
	s1 := New("p", "m")
	s1.Messages = append(s1.Messages, providers.Message{Role: providers.RoleUser, Content: "first"})
	Save(s1)
	s2 := New("p", "m")
	s2.Messages = append(s2.Messages, providers.Message{Role: providers.RoleUser, Content: "second"})
	Save(s2)

	metas, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 2 {
		t.Fatalf("list = %d", len(metas))
	}
	if metas[0].ID != s2.ID {
		t.Error("latest should be first")
	}
	if metas[0].Preview != "second" {
		t.Errorf("preview = %q", metas[0].Preview)
	}
	latest, err := Latest()
	if err != nil || latest == nil || latest.ID != s2.ID {
		t.Error("Latest mismatch")
	}
}

func TestBranch(t *testing.T) {
	s := New("p", "m")
	s.Messages = append(s.Messages, providers.Message{Role: providers.RoleUser, Content: "x"})
	b := Branch(s)
	if b.ID == s.ID {
		t.Error("branch must have new id")
	}
	if len(b.Messages) != 1 {
		t.Error("branch must copy messages")
	}
}

func TestBranchParentLink(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	parent := New("openrouter", "m")
	parent.Messages = []providers.Message{{Role: providers.RoleUser, Content: "hi"}}
	if err := Save(parent); err != nil {
		t.Fatal(err)
	}
	child := Branch(parent)
	if child.ParentID != parent.ID {
		t.Errorf("child.ParentID = %q, want %q", child.ParentID, parent.ID)
	}
	if child.ID == parent.ID {
		t.Error("branch must get a new id")
	}
	if err := Save(child); err != nil {
		t.Fatal(err)
	}
	// Roundtrip preserves the link.
	loaded, err := Load(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ParentID != parent.ID {
		t.Errorf("loaded ParentID = %q", loaded.ParentID)
	}
}

func TestTreeNavigation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	root := New("openrouter", "m")
	if err := Save(root); err != nil {
		t.Fatal(err)
	}
	b1 := Branch(root)
	if err := Save(b1); err != nil {
		t.Fatal(err)
	}
	b2 := Branch(root)
	if err := Save(b2); err != nil {
		t.Fatal(err)
	}
	g1 := Branch(b1) // grandchild
	if err := Save(g1); err != nil {
		t.Fatal(err)
	}

	kids, err := Children(root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(kids) != 2 {
		t.Errorf("children of root = %d, want 2", len(kids))
	}

	chain, err := Ancestors(g1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 2 || chain[0] != root.ID || chain[1] != b1.ID {
		t.Errorf("ancestors = %v, want [root b1]", chain)
	}

	if got := RootOf(g1.ID); got != root.ID {
		t.Errorf("RootOf = %q, want %q", got, root.ID)
	}
	if got := RootOf(root.ID); got != root.ID {
		t.Errorf("RootOf(root) = %q, want itself", got)
	}

	tree, err := BuildTree(root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Children) != 2 {
		t.Errorf("tree children = %d, want 2", len(tree.Children))
	}
	// Find b1's subtree and check the grandchild.
	var b1node *TreeNode
	for _, c := range tree.Children {
		if c.Meta.ID == b1.ID {
			b1node = c
		}
	}
	if b1node == nil {
		t.Fatal("b1 not in tree")
	}
	if len(b1node.Children) != 1 || b1node.Children[0].Meta.ID != g1.ID {
		t.Errorf("b1 children = %v, want [g1]", b1node.Children)
	}
}
