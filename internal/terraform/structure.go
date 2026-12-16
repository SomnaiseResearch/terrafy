package terraform

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// StructureIssue is a suggestion about how a module is organized. These
// never block: they make modules easier to reuse, review and upgrade.
type StructureIssue struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

var (
	snakeCase     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	interpOnly    = regexp.MustCompile(`=\s*"\$\{([^{}"]+)\}"\s*$`)
	registrySrc   = regexp.MustCompile(`^[a-zA-Z0-9-]+/[a-zA-Z0-9-_]+/[a-zA-Z0-9-_]+(//.*)?$`)
	gitSrc        = regexp.MustCompile(`^(git::|github\.com/|bitbucket\.org/)`)
	refQueryParam = regexp.MustCompile(`[?&]ref=`)
)

// CheckStructure reviews a module's organization. child reports whether
// other modules call this one (child modules must not configure providers).
func CheckStructure(m *Module, child bool) []StructureIssue {
	var out []StructureIssue
	add := func(file string, line int, rule, msg string) {
		out = append(out, StructureIssue{File: file, Line: line, Rule: rule, Message: msg})
	}
	terraformFile := firstFileWith(m, "terraform")

	// Version pins.
	used := map[string]bool{}
	for _, bs := range [][]Block{m.Resources, m.DataSources, m.Ephemeral} {
		for _, b := range bs {
			if i := strings.IndexByte(b.Type, '_'); i > 0 {
				used[b.Type[:i]] = true
			}
		}
	}
	// Built-in "terraform" resources (terraform_data) need no provider.
	delete(used, "terraform")
	var names []string
	for p := range used {
		names = append(names, p)
	}
	sort.Strings(names)
	where := terraformFile
	if where == "" && len(m.Files) > 0 {
		where = m.Files[0]
	}
	for _, p := range names {
		req, ok := m.RequiredProviders[p]
		switch {
		case !ok:
			add(where, 0, "provider-pin", fmt.Sprintf("provider %q is used but not declared in required_providers; declare its source and a version constraint", p))
		case req.Version == "" && !child:
			add(where, 0, "provider-pin", fmt.Sprintf("provider %q has no version constraint; pin it (for example \"~> 6.0\") so upgrades are deliberate", p))
		}
	}
	if !child && m.RequiredVersion == "" && len(used) > 0 {
		add(where, 0, "terraform-version", "no required_version: set the Terraform versions this configuration supports (for example \">= 1.6\")")
	}

	// Module sources.
	for _, c := range m.ModuleCalls {
		src := c.Source
		switch {
		case registrySrc.MatchString(src) && c.Version == "":
			add(c.File, c.Line, "module-pin", fmt.Sprintf("module %q comes from the registry without a version; the lock file does not lock modules, so pin one", c.Name))
		case gitSrc.MatchString(src) && !refQueryParam.MatchString(src):
			add(c.File, c.Line, "module-pin", fmt.Sprintf("module %q comes from git without ?ref=; pin a tag or commit", c.Name))
		case !child && gitSrc.MatchString(src):
			if _, ref, ok := gitSource(src); ok && !shaRE.MatchString(ref) {
				add(c.File, c.Line, "module-pin", fmt.Sprintf("module %q follows git ref %s, which can move to other code; pin the commit (terrafy pin)", c.Name, ref))
			}
		}
	}

	// Interface: typed, documented variables and documented outputs.
	for _, v := range m.Variables {
		var missing []string
		if v.Type == "" {
			missing = append(missing, "type")
		}
		if v.Description == "" {
			missing = append(missing, "description")
		}
		if len(missing) > 0 {
			add(v.File, v.Line, "variable-interface", fmt.Sprintf("variable %q has no %s", v.Name, strings.Join(missing, " or ")))
		}
		if !snakeCase.MatchString(v.Name) {
			add(v.File, v.Line, "naming", fmt.Sprintf("variable %q is not snake_case", v.Name))
		}
	}
	for _, o := range m.Outputs {
		if o.Description == "" {
			add(o.File, o.Line, "output-interface", fmt.Sprintf("output %q has no description", o.Name))
		}
	}

	// Child modules receive providers from their caller.
	if child && len(m.ProviderConfigs) > 0 {
		add(where, 0, "provider-in-module", "this module is called by other modules but configures providers ("+strings.Join(m.ProviderConfigs, ", ")+
			"); pass providers from the root module instead, provider blocks in modules break count, for_each and removal")
	}

	// Names.
	for _, bs := range [][]Block{m.Resources, m.DataSources} {
		for _, b := range bs {
			if !snakeCase.MatchString(b.Name) {
				add(b.File, b.Line, "naming", fmt.Sprintf("%s is not snake_case", b.Address()))
			}
		}
	}

	// Interpolation-only expressions ("${var.x}") are legacy syntax.
	for _, f := range m.Files {
		if !strings.HasSuffix(f, ".tf") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.Dir, f))
		if err != nil {
			continue
		}
		n := 0
		for i, line := range strings.Split(string(data), "\n") {
			if mm := interpOnly.FindStringSubmatch(line); mm != nil && !strings.Contains(mm[1], "${") {
				if n == 0 {
					add(f, i+1, "legacy-interpolation", fmt.Sprintf("write %s instead of \"${%s}\"", mm[1], mm[1]))
				}
				n++
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// firstFileWith returns the first file that contains a top-level block of
// the given type.
func firstFileWith(m *Module, blockType string) string {
	for _, f := range m.Files {
		data, err := os.ReadFile(filepath.Join(m.Dir, f))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), blockType+" {") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				return f
			}
		}
	}
	return ""
}
