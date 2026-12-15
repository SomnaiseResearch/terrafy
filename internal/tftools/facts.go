package tftools

import (
	"context"
	"fmt"
	"github.com/SomnaiseResearch/terrafy/internal/terraform"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	defaultTagsRE = regexp.MustCompile(`(?s)default_tags\s*\{\s*tags\s*=\s*\{([^}]*)\}`)
	tagKeyRE      = regexp.MustCompile(`(?m)^\s*"?([A-Za-z][A-Za-z0-9_:\-./]*)"?\s*=`)
)

// ProjectFacts collects what /init needs to write a project guide: module
// layout, versions, backends, conventions and tooling, all read from the
// files so the model does not have to guess them.
func (e *Engine) ProjectFacts() string {
	ws := e.Workspace()
	var b strings.Builder
	rel := func(dir string) string {
		r, err := filepath.Rel(e.Root, dir)
		if err != nil || r == "" {
			return dir
		}
		return r
	}

	var roots, children []string
	providers := map[string]map[string]bool{}
	locked := map[string]map[string]bool{}
	tfVersions := map[string]bool{}
	backends := map[string]int{}
	files := map[string]int{}
	tests := 0
	resources, snake := 0, 0
	snakeRE := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	tagKeys := map[string]int{}
	for _, m := range ws.Modules {
		r := rel(m.Dir)
		if m.Root && len(m.UsedBy) == 0 {
			desc := r
			if m.Backend != "" {
				desc += " (backend " + m.Backend + ")"
			}
			roots = append(roots, desc)
		} else {
			children = append(children, fmt.Sprintf("%s (called by %s)", r, strings.Join(m.UsedBy, ", ")))
		}
		for name, req := range m.RequiredProviders {
			key := name
			if req.Source != "" {
				key = req.Source
			}
			if providers[key] == nil {
				providers[key] = map[string]bool{}
			}
			if req.Version != "" {
				providers[key][req.Version] = true
			}
		}
		for addr, v := range m.Locked {
			if locked[addr] == nil {
				locked[addr] = map[string]bool{}
			}
			locked[addr][v] = true
		}
		if m.RequiredVersion != "" {
			tfVersions[m.RequiredVersion] = true
		}
		if m.Backend != "" {
			backends[m.Backend]++
		}
		for _, f := range m.Files {
			files[f]++
			if data, err := os.ReadFile(filepath.Join(m.Dir, f)); err == nil {
				for _, mm := range defaultTagsRE.FindAllStringSubmatch(string(data), -1) {
					for _, k := range tagKeyRE.FindAllStringSubmatch(mm[1], -1) {
						tagKeys[k[1]]++
					}
				}
			}
		}
		tests += len(m.Tests)
		for _, r := range m.Resources {
			resources++
			if snakeRE.MatchString(r.Name) {
				snake++
			}
		}
	}
	sort.Strings(roots)
	sort.Strings(children)

	b.WriteString("## Facts Terrafy read from the files\n")
	fmt.Fprintf(&b, "- Modules: %d root module(s), %d child module(s), %d resources\n", len(roots), len(children), resources)
	list := func(title string, items []string, n int) {
		if len(items) == 0 {
			return
		}
		if len(items) > n {
			items = append(items[:n], fmt.Sprintf("and %d more", len(items)-n))
		}
		b.WriteString("- " + title + ": " + strings.Join(items, "; ") + "\n")
	}
	list("Root modules (one state each)", roots, 15)
	list("Child modules", children, 15)
	var provs []string
	for p, vs := range providers {
		s := p
		if len(vs) > 0 {
			s += " " + strings.Join(keys(vs), " | ")
		}
		provs = append(provs, s)
	}
	sort.Strings(provs)
	list("Provider constraints", provs, 12)
	var locks []string
	for a, vs := range locked {
		locks = append(locks, strings.TrimPrefix(a, "registry.terraform.io/")+" "+strings.Join(keys(vs), ", "))
	}
	sort.Strings(locks)
	list("Locked provider versions", locks, 12)
	list("Provider versions behind the latest major version", e.providerLag(locked), 12)
	list("required_version", keys(tfVersions), 5)
	var bk []string
	for k, n := range backends {
		bk = append(bk, fmt.Sprintf("%s (%d)", k, n))
	}
	sort.Strings(bk)
	list("Backends", bk, 6)
	var conv []string
	for _, f := range []string{"versions.tf", "providers.tf", "main.tf", "variables.tf", "outputs.tf", "locals.tf", "data.tf", "terraform.tf", "backend.tf"} {
		if files[f] > 0 {
			conv = append(conv, fmt.Sprintf("%s in %d module(s)", f, files[f]))
		}
	}
	list("File layout", conv, 9)
	if resources > 0 {
		fmt.Fprintf(&b, "- Resource names in snake_case: %d of %d\n", snake, resources)
	}
	if len(tagKeys) > 0 {
		var tk []string
		for k := range tagKeys {
			tk = append(tk, k)
		}
		sort.Strings(tk)
		list("Provider default_tags keys", tk, 12)
	}
	if tests > 0 {
		fmt.Fprintf(&b, "- terraform test files: %d\n", tests)
	}
	var tooling []string
	for _, f := range []struct{ path, label string }{
		{".tflint.hcl", "TFLint config"}, {".pre-commit-config.yaml", "pre-commit"}, {".terraform-version", "tfenv pin"},
		{".tool-versions", "asdf/mise pins"}, {".opentofu-version", "OpenTofu pin"}, {"terragrunt.hcl", "Terragrunt"},
		{"root.hcl", "Terragrunt root"}, {"Makefile", "Makefile"}, {"Taskfile.yml", "Taskfile"}, {".checkov.yaml", "Checkov config"},
		{".trivyignore", "Trivy ignores"}, {"atlantis.yaml", "Atlantis"}, {".spacelift", "Spacelift"}, {"policies", "policy directory"},
		{".terrafy/policies", "Terrafy policies"},
	} {
		if _, err := os.Stat(filepath.Join(e.Root, f.path)); err == nil {
			tooling = append(tooling, f.label+" ("+f.path+")")
		}
	}
	if entries, err := os.ReadDir(filepath.Join(e.Root, ".github", "workflows")); err == nil {
		for _, en := range entries {
			data, _ := os.ReadFile(filepath.Join(e.Root, ".github", "workflows", en.Name()))
			if strings.Contains(string(data), "terraform") || strings.Contains(string(data), "tofu") {
				tooling = append(tooling, "CI workflow .github/workflows/"+en.Name())
			}
		}
	}
	list("Tooling", tooling, 12)
	return b.String()
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// GuideFile picks the project guide to write: an existing TERRAFY.md, else
// AGENTS.md, which other coding agents read too.
func GuideFile(root string) string {
	if _, err := os.Stat(filepath.Join(root, "TERRAFY.md")); err == nil {
		return "TERRAFY.md"
	}
	return "AGENTS.md"
}

// InitPrompt asks the model to write the project guide. The facts are
// computed from the files; the model verifies and completes them.
func (e *Engine) InitPrompt(file string) string {
	return "Write " + file + ` in the project root: the guide that AI agents (Terrafy and others) read before they work on this Terraform code.
If the file exists, update it: keep what is still true, fix what is wrong, keep the team's own notes.

` + e.ProjectFacts() + `
Use the facts above, tf_map and the code itself. Read representative files of each module type and the CI files before you write. State only what you verified, mark open questions as such, and never include secrets, account numbers or IP addresses that look sensitive.

Use exactly these sections, as short bullet lists (60 to 120 lines in total):

# AGENTS.md
One line: what this infrastructure is and which clouds it targets.

## Layout
Root modules and what each deploys (one state each), child modules and who calls them, environments and how they differ (directories, workspaces or tfvars), where shared configuration lives.

## Toolchain
Terraform or OpenTofu version, providers with constraints and locked versions, and the other tools in use (linters, scanners, pre-commit, CI, Terragrunt).

## Commands
The exact commands to format, validate, lint, test and plan each root module, including -chdir, var files and backend settings. Mark which ones need credentials.

## Conventions
Naming (resources, variables, files), file layout of a module, tagging or labeling, variable and output style, module interfaces and versions, how secrets are handled.

## Change rules
What needs a moved, removed or import block; resources that must never be destroyed or replaced (stateful data, DNS, IAM boundaries, networking); what needs a human review; never apply or destroy without explicit approval, never edit state by hand.

## Gotchas
Non-obvious things an agent would get wrong here (provider quirks, ordering, ignored attributes, manual steps).

Keep it factual and specific to this repository; skip generic Terraform advice the agent already knows.`
}

// providerLag compares locked provider versions with the newest stable
// release in the registry and lists those a major version or more behind.
// Offline it lists nothing.
func (e *Engine) providerLag(locked map[string]map[string]bool) []string {
	if e.Registry == nil || len(locked) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out []string
	for addr, vs := range locked {
		ns, name := terraform.SplitSource(addr)
		versions, err := e.Registry.ProviderVersions(ctx, ns, name)
		if err != nil {
			continue
		}
		latest := ""
		for _, v := range versions {
			if !strings.Contains(v.Version, "-") {
				latest = v.Version
				break
			}
		}
		if latest == "" {
			continue
		}
		major := func(v string) int {
			n, _ := strconv.Atoi(strings.SplitN(v, ".", 2)[0])
			return n
		}
		for _, v := range keys(vs) {
			if behind := major(latest) - major(v); behind >= 1 {
				out = append(out, fmt.Sprintf("%s/%s %s (latest %s, %d major version(s) behind; a major upgrade is a migration, see the provider-upgrade skill)", ns, name, v, latest, behind))
			}
		}
	}
	sort.Strings(out)
	return out
}
