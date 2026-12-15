// Package commands loads custom slash commands: Markdown prompt templates
// in ~/.terrafy/commands and, for trusted projects, .terrafy/commands (and
// .claude/commands, so commands written for other agents work too).
package commands

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/SomnaiseResearch/terrafy/internal/brand"
)

// Command is one custom slash command.
type Command struct {
	Name        string
	Description string
	ArgHint     string
	Body        string
	Source      string // user or project
	Path        string
}

type frontMatter struct {
	Description string `yaml:"description"`
	ArgHint     string `yaml:"argument-hint"`
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*(:[a-z0-9][a-z0-9_-]*)*$`)

// Load returns the custom commands. Project commands override user ones.
func Load(home, root string, trusted bool) ([]Command, []string) {
	var warnings []string
	byName := map[string]Command{}
	dirs := []struct{ dir, source string }{{filepath.Join(home, "commands"), "user"}}
	if trusted && root != "" {
		dirs = append(dirs,
			struct{ dir, source string }{filepath.Join(root, ".claude", "commands"), "project"},
			struct{ dir, source string }{filepath.Join(root, brand.ProjectDirName, "commands"), "project"})
	}
	for _, d := range dirs {
		_ = filepath.WalkDir(d.dir, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				return nil
			}
			rel, _ := filepath.Rel(d.dir, path)
			name := strings.ToLower(strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(rel), ".md"), "/", ":"))
			if !validName.MatchString(name) {
				warnings = append(warnings, path+": invalid command name "+strconv.Quote(name))
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			c := Command{Name: name, Source: d.source, Path: path}
			c.Body, c.Description, c.ArgHint = parse(string(data))
			if c.Description == "" {
				c.Description = firstLine(c.Body)
			}
			byName[name] = c
			return nil
		})
	}
	out := make([]Command, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, warnings
}

func parse(s string) (body, desc, hint string) {
	if !strings.HasPrefix(s, "---") {
		return strings.TrimSpace(s), "", ""
	}
	end := strings.Index(s[3:], "\n---")
	if end < 0 {
		return strings.TrimSpace(s), "", ""
	}
	var fm frontMatter
	_ = yaml.Unmarshal([]byte(s[3:3+end]), &fm)
	return strings.TrimSpace(s[3+end+4:]), fm.Description, fm.ArgHint
}

func firstLine(s string) string {
	s = strings.TrimSpace(strings.TrimLeft(s, "# "))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 70 {
		s = s[:70] + "…"
	}
	return s
}

var positional = regexp.MustCompile(`\$([1-9])`)

// Expand fills $ARGUMENTS and $1 to $9. Arguments are appended when the
// template uses neither.
func (c Command) Expand(args string) string {
	args = strings.TrimSpace(args)
	fields := strings.Fields(args)
	used := strings.Contains(c.Body, "$ARGUMENTS") || positional.MatchString(c.Body)
	out := strings.ReplaceAll(c.Body, "$ARGUMENTS", args)
	out = positional.ReplaceAllStringFunc(out, func(m string) string {
		i := int(m[1] - '1')
		if i < len(fields) {
			return fields[i]
		}
		return ""
	})
	if !used && args != "" {
		out += "\n\nArguments: " + args
	}
	return out
}

// Find returns the command with the given name.
func Find(list []Command, name string) (Command, bool) {
	for _, c := range list {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}
