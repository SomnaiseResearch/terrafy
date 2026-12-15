package terraform

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// Cause is one reason for some of a plan's changes, with those changes.
type Cause struct {
	// Why names the part of the change that causes them; empty means no
	// part of the change explains them.
	Why     string
	Changes []Change
}

// item is a block of the configuration (or one local value) with what it
// references and whether the change touched it.
type item struct {
	kind, name, file string
	start, end       int
	refs             map[string]bool // var.x, local.y
	changed          bool
}

// ExplainPlan attributes each change of a plan to the part of the change
// to the configuration that causes it: a resource block that changed, a
// variable or local value it uses (directly, through other locals, or set
// in a .tfvars file), the inputs of a module call, or a local module's
// source. Changes no part explains come first: drift, a new provider
// default or an upstream module version. dir is the root module; changed
// maps file paths relative to dir to the changed lines on the new side;
// changedCalls names the module calls whose local source changed (see
// ChangedModuleCalls).
func ExplainPlan(a *Analysis, dir string, changed map[string]map[int]bool, changedCalls map[string]bool) []Cause {
	items := configItems(dir)
	byKey := map[string]*item{}
	for _, it := range items {
		for f, lines := range changed {
			if f != it.file {
				continue
			}
			for l := it.start; l <= it.end; l++ {
				if lines[l] {
					it.changed = true
					break
				}
			}
		}
		byKey[it.kind+"."+it.name] = it
	}
	// Variables set in a changed line of a .tfvars file changed too.
	for f, lines := range changed {
		if !strings.HasSuffix(f, ".tfvars") {
			continue
		}
		for name, line := range tfvarsLines(filepath.Join(dir, f)) {
			if lines[line] {
				if v, ok := byKey["var."+name]; ok {
					v.changed = true
				}
			}
		}
	}
	// A local value changes when a variable or local it uses changed.
	for again := true; again; {
		again = false
		for _, it := range items {
			if it.kind != "local" || it.changed {
				continue
			}
			for r := range it.refs {
				if dep, ok := byKey[r]; ok && dep.changed {
					it.changed, again = true, true
					break
				}
			}
		}
	}
	groups := map[string]*Cause{}
	order := []string{""}
	groups[""] = &Cause{}
	put := func(why string, c Change) {
		g, ok := groups[why]
		if !ok {
			g = &Cause{Why: why}
			groups[why] = g
			order = append(order, why)
		}
		g.Changes = append(g.Changes, c)
	}
	for _, c := range a.Changes {
		if c.Action == "no-op" || c.Action == "read" {
			continue
		}
		put(causeOf(c, byKey, changedCalls), c)
	}
	// The unexplained changes first, then the causes by size.
	var explained []Cause
	for _, why := range order[1:] {
		explained = append(explained, *groups[why])
	}
	sort.SliceStable(explained, func(i, j int) bool { return len(explained[i].Changes) > len(explained[j].Changes) })
	var out []Cause
	if g := groups[""]; len(g.Changes) > 0 {
		out = append(out, *g)
	}
	return append(out, explained...)
}

var indexRE = regexp.MustCompile(`\[[^\]]*\]`)

// causeOf finds why one change happens.
func causeOf(c Change, byKey map[string]*item, changedCalls map[string]bool) string {
	if c.PreviousAddress != "" && c.PreviousAddress != c.Address {
		return "moved blocks"
	}
	parts := strings.Split(indexRE.ReplaceAllString(c.Address, ""), ".")
	if parts[0] == "module" && len(parts) > 2 {
		call, ok := byKey["module."+parts[1]]
		if !ok {
			return ""
		}
		if call.changed {
			return fmt.Sprintf("module `%s`: its call changed (%s:%d)", parts[1], call.file, call.start)
		}
		if dep := changedRef(call, byKey); dep != "" {
			return fmt.Sprintf("module `%s` through `%s`", parts[1], dep)
		}
		if changedCalls[call.name] {
			return fmt.Sprintf("module `%s`: its source changed", parts[1])
		}
		return ""
	}
	if len(parts) < 2 {
		return ""
	}
	res, ok := byKey["resource."+parts[0]+"."+parts[1]]
	if !ok {
		return ""
	}
	if res.changed {
		return fmt.Sprintf("`%s.%s` changed (%s:%d)", parts[0], parts[1], res.file, res.start)
	}
	if dep := changedRef(res, byKey); dep != "" {
		return fmt.Sprintf("`%s` changed", dep)
	}
	return ""
}

// changedRef returns the first changed variable or local an item uses.
func changedRef(it *item, byKey map[string]*item) string {
	var refs []string
	for r := range it.refs {
		refs = append(refs, r)
	}
	sort.Strings(refs)
	for _, r := range refs {
		if dep, ok := byKey[r]; ok && dep.changed {
			return r
		}
	}
	return ""
}

// configItems reads the resource, module, variable and local blocks of a
// module with their lines and references.
func configItems(dir string) []*item {
	entries, _ := os.ReadDir(dir)
	var out []*item
	parser := hclparse.NewParser()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tf") {
			continue
		}
		f, diags := parser.ParseHCLFile(filepath.Join(dir, e.Name()))
		if diags.HasErrors() || f == nil {
			continue
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, b := range body.Blocks {
			r := b.Range()
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				out = append(out, &item{kind: "resource", name: b.Labels[0] + "." + b.Labels[1], file: e.Name(), start: r.Start.Line, end: r.End.Line, refs: refsOf(b.Body)})
			case b.Type == "module" && len(b.Labels) == 1:
				out = append(out, &item{kind: "module", name: b.Labels[0], file: e.Name(), start: r.Start.Line, end: r.End.Line, refs: refsOf(b.Body)})
			case b.Type == "variable" && len(b.Labels) == 1:
				out = append(out, &item{kind: "var", name: b.Labels[0], file: e.Name(), start: r.Start.Line, end: r.End.Line})
			case b.Type == "locals":
				for name, attr := range b.Body.Attributes {
					ar := attr.SrcRange
					refs := map[string]bool{}
					addRefs(attr.Expr, refs)
					out = append(out, &item{kind: "local", name: name, file: e.Name(), start: ar.Start.Line, end: ar.End.Line, refs: refs})
				}
			}
		}
	}
	return out
}

// moduleSources maps the module calls of dir with a local source to their
// directory relative to dir.
func moduleSources(dir string) map[string]string {
	out := map[string]string{}
	m, err := ScanModule(dir)
	if err != nil {
		return out
	}
	for _, c := range m.ModuleCalls {
		if strings.HasPrefix(c.Source, "./") || strings.HasPrefix(c.Source, "../") {
			out[c.Name] = filepath.Clean(c.Source)
		}
	}
	return out
}

// ChangedModuleCalls names the module calls of dir whose local source
// directory (relative to dir) is among changedDirs.
func ChangedModuleCalls(dir string, changedDirs map[string]bool) map[string]bool {
	out := map[string]bool{}
	for name, src := range moduleSources(dir) {
		for d := range changedDirs {
			if d == src || strings.HasPrefix(d, src+string(filepath.Separator)) {
				out[name] = true
			}
		}
	}
	return out
}

func refsOf(body *hclsyntax.Body) map[string]bool {
	refs := map[string]bool{}
	var walk func(b *hclsyntax.Body)
	walk = func(b *hclsyntax.Body) {
		for _, attr := range b.Attributes {
			addRefs(attr.Expr, refs)
		}
		for _, nb := range b.Blocks {
			walk(nb.Body)
		}
	}
	walk(body)
	return refs
}

func addRefs(expr hclsyntax.Expression, refs map[string]bool) {
	for _, t := range expr.Variables() {
		root := t.RootName()
		if (root == "var" || root == "local") && len(t) > 1 {
			if a, ok := t[1].(hcl.TraverseAttr); ok {
				refs[root+"."+a.Name] = true
			}
		}
	}
}

// tfvarsLines maps the variables a .tfvars file sets to their lines.
func tfvarsLines(path string) map[string]int {
	out := map[string]int{}
	f, diags := hclparse.NewParser().ParseHCLFile(path)
	if diags.HasErrors() || f == nil {
		return out
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return out
	}
	for name, attr := range body.Attributes {
		out[name] = attr.SrcRange.Start.Line
	}
	return out
}
