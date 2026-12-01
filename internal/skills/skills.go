// Package skills implements Takumi's skills system (ported from Pi's
// core/skills.ts): markdown files with frontmatter that teach the agent
// reusable workflows. Skills live in ~/.takumi/skills/<name>/SKILL.md
// (user) or <workdir>/.takumi/skills/<name>/SKILL.md (project).
package skills

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Skill is one loaded skill.
type Skill struct {
	Name        string
	Description string
	Body        string // markdown after frontmatter
	Source      string // file path
}

var nameRe = regexp.MustCompile(`^[a-z0-9-]+$`)

// Parse extracts frontmatter (name, description) and body from SKILL.md.
func Parse(path string, data []byte) (*Skill, error) {
	text := string(data)
	front := map[string]string{}
	body := text
	if strings.HasPrefix(text, "---") {
		end := strings.Index(text[4:], "---")
		if end >= 0 {
			fm := text[4 : 4+end]
			body = strings.TrimSpace(text[4+end+3:])
			for _, line := range strings.Split(fm, "\n") {
				if i := strings.Index(line, ":"); i > 0 {
					front[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
				}
			}
		}
	}
	name := front["name"]
	if name == "" {
		name = strings.ToLower(filepath.Base(filepath.Dir(path)))
	}
	if !nameRe.MatchString(name) {
		// Sanitize: keep it usable, don't fail the load.
		name = regexp.MustCompile(`[^a-z0-9-]`).ReplaceAllString(strings.ToLower(name), "-")
	}
	return &Skill{
		Name:        name,
		Description: front["description"],
		Body:        body,
		Source:      path,
	}, nil
}

// LoadDir reads all SKILL.md files under dir/<name>/SKILL.md.
func LoadDir(dir string) []*Skill {
	var out []*Skill
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name(), "SKILL.md")
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s, err := Parse(p, data)
		if err != nil {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Load gathers skills from user dir then project dir (project wins on name clash).
func Load(userDir, projectDir string) []*Skill {
	byName := map[string]*Skill{}
	for _, s := range LoadDir(userDir) {
		byName[s.Name] = s
	}
	for _, s := range LoadDir(projectDir) {
		byName[s.Name] = s
	}
	out := make([]*Skill, 0, len(byName))
	for _, s := range byName {
		out = append(out, s)
	}
	return out
}

// FormatForPrompt renders skills for the system prompt (Pi's formatSkillsForPrompt).
func FormatForPrompt(skills []*Skill) string {
	if len(skills) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\nAvailable skills (invoke with /skill:<name>):\n")
	for _, s := range skills {
		sb.WriteString("- " + s.Name)
		if s.Description != "" {
			sb.WriteString(": " + s.Description)
		}
		sb.WriteString("\n")
	}
	return sb.String()
}
