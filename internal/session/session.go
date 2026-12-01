// Package session implements Takumi's session persistence: conversations
// are saved to disk as JSON under ~/.takumi/sessions/, one file per session.
// Sessions can be listed, resumed, branched, and renamed.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"takumi/internal/providers"
)

// Session is one persisted conversation.
type Session struct {
	ID        string              `json:"id"`
	ParentID  string              `json:"parent_id,omitempty"`
	Name      string              `json:"name,omitempty"`
	CreatedAt time.Time           `json:"created_at"`
	UpdatedAt time.Time           `json:"updated_at"`
	Provider  string              `json:"provider"`
	Model     string              `json:"model"`
	Messages  []providers.Message `json:"messages"`
	TotalIn   int                 `json:"total_in"`
	TotalOut  int                 `json:"total_out"`
	Turns     int                 `json:"turns"`
	ToolCalls int                 `json:"tool_calls"`
	ToolUse   map[string]int      `json:"tool_use,omitempty"`
	VimMode   bool                `json:"vim_mode,omitempty"`
}

// Meta is a lightweight session listing entry.
type Meta struct {
	ID        string    `json:"id"`
	Name      string    `json:"name,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	Preview   string    `json:"preview"`
	Messages  int       `json:"messages"`
}

// Dir returns ~/.takumi/sessions, creating it on first use.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".takumi", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// NewID generates a short readable session id like "2026-10-15-1830-a3f9".
func NewID() string {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		b[0], b[1] = byte(time.Now().Unix()), byte(time.Now().Unix()>>8)
	}
	return time.Now().Format("2006-01-02-1504") + "-" + hex.EncodeToString(b[:])
}

// New creates a fresh session.
func New(provider, model string) *Session {
	now := time.Now()
	return &Session{
		ID:        NewID(),
		CreatedAt: now,
		UpdatedAt: now,
		Provider:  provider,
		Model:     model,
		Messages:  []providers.Message{},
	}
}

// path returns the file path for a session id.
func path(dir, id string) string {
	return filepath.Join(dir, id+".json")
}

// Save writes the session to disk (updates UpdatedAt first).
func Save(s *Session) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	s.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path(dir, s.ID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path(dir, s.ID))
}

// Load reads a session by full id or unique prefix.
func Load(idOrPrefix string) (*Session, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	// Exact match first.
	p := path(dir, idOrPrefix)
	if _, err := os.Stat(p); err == nil {
		return loadFile(p)
	}
	// Prefix match.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var matches []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".json") && strings.HasPrefix(strings.TrimSuffix(name, ".json"), idOrPrefix) {
			matches = append(matches, name)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no session matching %q", idOrPrefix)
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%q matches %d sessions, be more specific", idOrPrefix, len(matches))
	}
	return loadFile(filepath.Join(dir, matches[0]))
}

func loadFile(p string) (*Session, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("corrupt session file %s: %w", p, err)
	}
	if s.Messages == nil {
		s.Messages = []providers.Message{}
	}
	return &s, nil
}

// List returns session metadata, most recently updated first.
func List() ([]Meta, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Meta
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		s, err := loadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue // skip corrupt files
		}
		out = append(out, Meta{
			ID:        s.ID,
			Name:      s.Name,
			UpdatedAt: s.UpdatedAt,
			Preview:   preview(s),
			Messages:  len(s.Messages),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// Latest returns the most recently updated session, or nil if none exist.
func Latest() (*Session, error) {
	metas, err := List()
	if err != nil {
		return nil, err
	}
	if len(metas) == 0 {
		return nil, nil
	}
	return Load(metas[0].ID)
}

// preview returns the first user message, truncated.
func preview(s *Session) string {
	for _, m := range s.Messages {
		if m.Role == providers.RoleUser && strings.TrimSpace(m.Content) != "" {
			c := strings.ReplaceAll(strings.TrimSpace(m.Content), "\n", " ")
			if len(c) > 60 {
				c = c[:60] + "…"
			}
			return c
		}
	}
	return "(empty)"
}

// Branch duplicates the session under a new id, linked to the source via
// ParentID (Pi's parentId tree pattern).
func Branch(s *Session) *Session {
	msgs := make([]providers.Message, len(s.Messages))
	copy(msgs, s.Messages)
	now := time.Now()
	return &Session{
		ID:        NewID(),
		ParentID:  s.ID,
		Name:      s.Name,
		CreatedAt: now,
		UpdatedAt: now,
		Provider:  s.Provider,
		Model:     s.Model,
		Messages:  msgs,
		TotalIn:   s.TotalIn,
		TotalOut:  s.TotalOut,
		Turns:     s.Turns,
		ToolCalls: s.ToolCalls,
		ToolUse:   CopyToolUse(s.ToolUse),
		VimMode:   s.VimMode,
	}
}

// copyToolUse duplicates a per-tool call count map (nil-safe).
func CopyToolUse(m map[string]int) map[string]int {
	if m == nil {
		return nil
	}
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Children returns metadata for sessions whose ParentID is the given id,
// oldest first.
func Children(parentID string) ([]Meta, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Meta
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".tmp") {
			continue
		}
		s, err := loadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if s.ParentID == parentID {
			out = append(out, Meta{
				ID:        s.ID,
				Name:      s.Name,
				UpdatedAt: s.UpdatedAt,
				Preview:   preview(s),
				Messages:  len(s.Messages),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.Before(out[j].UpdatedAt) })
	return out, nil
}

// Ancestors walks the parent chain from the given session id back to the
// root, returning ids root-first. Stops on missing sessions or cycles.
func Ancestors(id string) ([]string, error) {
	var chain []string
	seen := map[string]bool{}
	cur := id
	for cur != "" {
		if seen[cur] {
			break // cycle guard
		}
		seen[cur] = true
		s, err := Load(cur)
		if err != nil {
			break // missing parent: stop
		}
		if s.ParentID == "" {
			break
		}
		chain = append([]string{s.ParentID}, chain...)
		cur = s.ParentID
	}
	return chain, nil
}

// TreeNode is one node in a session lineage tree.
type TreeNode struct {
	Meta     Meta
	Children []*TreeNode
}

// BuildTree builds the full descendant tree rooted at rootID.
func BuildTree(rootID string) (*TreeNode, error) {
	s, err := Load(rootID)
	if err != nil {
		return nil, err
	}
	node := &TreeNode{Meta: Meta{
		ID:        s.ID,
		Name:      s.Name,
		UpdatedAt: s.UpdatedAt,
		Preview:   preview(s),
		Messages:  len(s.Messages),
	}}
	kids, err := Children(rootID)
	if err != nil {
		return nil, err
	}
	for _, k := range kids {
		child, err := BuildTree(k.ID)
		if err != nil {
			continue
		}
		node.Children = append(node.Children, child)
	}
	return node, nil
}

// RootOf returns the oldest ancestor id of the given session (itself if none).
func RootOf(id string) string {
	chain, _ := Ancestors(id)
	if len(chain) == 0 {
		return id
	}
	return chain[0]
}
