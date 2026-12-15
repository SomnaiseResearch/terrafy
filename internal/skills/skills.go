// Package skills loads Agent Skills (SKILL.md files with name and
// description front matter, as in the open Agent Skills format). Built-in
// skills are embedded; users add their own in ~/.terrafy/skills and
// projects in .terrafy/skills. The system prompt lists only names and
// descriptions; the model loads a skill's body with the skill tool when a
// task matches (progressive disclosure).
package skills

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
)

//go:embed builtin
var builtinFS embed.FS

// Skill is one loaded skill.
type Skill struct {
	Name        string
	Description string
	Body        string
	// Dir holds bundled files (empty for built-in skills).
	Dir    string
	Source string // builtin, user or project
	Files  []string
}

type frontMatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Parse reads a SKILL.md document.
func Parse(data []byte) (frontMatter, string, error) {
	s := string(data)
	var fm frontMatter
	if !strings.HasPrefix(s, "---") {
		return fm, s, fmt.Errorf("missing front matter")
	}
	end := strings.Index(s[3:], "\n---")
	if end < 0 {
		return fm, s, fmt.Errorf("unterminated front matter")
	}
	if err := yaml.Unmarshal([]byte(s[3:3+end]), &fm); err != nil {
		return fm, s, err
	}
	body := strings.TrimSpace(s[3+end+4:])
	if fm.Name == "" || fm.Description == "" {
		return fm, body, fmt.Errorf("name and description are required")
	}
	return fm, body, nil
}

// Load returns every skill: built-in, user and project skills. Later
// sources override earlier ones with the same name.
func Load(home, root string, trusted bool) ([]Skill, []string) {
	var warnings []string
	byName := map[string]Skill{}
	_ = fs.WalkDir(builtinFS, "builtin", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "SKILL.md" {
			return nil
		}
		data, err := builtinFS.ReadFile(path)
		if err != nil {
			return nil
		}
		fm, body, err := Parse(data)
		if err != nil {
			warnings = append(warnings, path+": "+err.Error())
			return nil
		}
		byName[fm.Name] = Skill{Name: fm.Name, Description: fm.Description, Body: body, Source: "builtin"}
		return nil
	})
	dirs := []struct{ dir, source string }{{filepath.Join(home, "skills"), "user"}}
	if trusted {
		dirs = append(dirs, struct{ dir, source string }{filepath.Join(root, brand.ProjectDirName, "skills"), "project"})
		// Skills written for other agents work too.
		dirs = append(dirs, struct{ dir, source string }{filepath.Join(root, ".claude", "skills"), "project"})
	}
	for _, d := range dirs {
		entries, err := os.ReadDir(d.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sdir := filepath.Join(d.dir, e.Name())
			data, err := os.ReadFile(filepath.Join(sdir, "SKILL.md"))
			if err != nil {
				continue
			}
			fm, body, err := Parse(data)
			if err != nil {
				warnings = append(warnings, filepath.Join(sdir, "SKILL.md")+": "+err.Error())
				continue
			}
			sk := Skill{Name: fm.Name, Description: fm.Description, Body: body, Dir: sdir, Source: d.source}
			_ = filepath.WalkDir(sdir, func(p string, de fs.DirEntry, err error) error {
				if err == nil && !de.IsDir() && de.Name() != "SKILL.md" {
					rel, _ := filepath.Rel(sdir, p)
					sk.Files = append(sk.Files, rel)
				}
				return nil
			})
			byName[fm.Name] = sk
		}
	}
	out := make([]Skill, 0, len(byName))
	for _, s := range byName {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, warnings
}

// Index renders "name: description" lines for the system prompt.
func Index(list []Skill) []string {
	var out []string
	for _, s := range list {
		out = append(out, s.Name+": "+s.Description)
	}
	return out
}

// Tool lets the model load a skill.
type Tool struct{ Skills []Skill }

func (Tool) Name() string { return "skill" }
func (Tool) Description() string {
	return "Load a skill: verified guidance, checklists and templates for a specific Terraform task (see the Skills list in the " +
		"system prompt). Load it before starting work it covers; it returns the full instructions and the paths of bundled files."
}
func (Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"Skill name"}},"required":["name"],"additionalProperties":false}`)
}
func (Tool) Kind() tools.Kind   { return tools.KindMeta }
func (Tool) ParallelSafe() bool { return true }
func (t Tool) Describe(env *tools.Env, input json.RawMessage) (tools.Action, error) {
	var in struct {
		Name string `json:"name"`
	}
	_ = tools.Decode(input, &in)
	return tools.Action{Tool: "skill", Kind: tools.KindMeta, Risk: tools.RiskSafe, Summary: "Load skill " + in.Name}, nil
}

func (t Tool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) *tools.Result {
	var in struct {
		Name string `json:"name"`
	}
	if err := tools.Decode(input, &in); err != nil {
		return tools.Errorf("%v", err)
	}
	for _, s := range t.Skills {
		if s.Name == in.Name {
			content := "# Skill: " + s.Name + "\n\n" + s.Body
			if len(s.Files) > 0 {
				content += "\n\nBundled files (read them with the read tool when needed):\n"
				for _, f := range s.Files {
					content += "- " + filepath.Join(s.Dir, f) + "\n"
				}
			}
			return &tools.Result{Content: content, Summary: "loaded skill " + s.Name}
		}
	}
	var names []string
	for _, s := range t.Skills {
		names = append(names, s.Name)
	}
	return tools.Errorf("no skill %q; available: %s", in.Name, strings.Join(names, ", "))
}
