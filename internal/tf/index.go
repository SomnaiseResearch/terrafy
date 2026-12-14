// Package tf extracts evidence from native Terraform configurations.
package tf

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

func Parse(path string, src []byte) (*hclsyntax.Body, hcl.Diagnostics) {
	f, d := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
	if f == nil {
		return nil, d
	}
	return f.Body.(*hclsyntax.Body), d
}

func value(a *hclsyntax.Attribute) cty.Value {
	if a == nil {
		return cty.NilVal
	}
	v, d := a.Expr.Value(nil)
	if d.HasErrors() || !v.IsKnown() || v.IsNull() {
		return cty.NilVal
	}
	return v
}

func str(v cty.Value) string {
	if v != cty.NilVal && v.IsKnown() && !v.IsNull() && v.Type() == cty.String {
		return v.AsString()
	}
	return ""
}

func Locks(p *project.Project) (map[string]string, error) {
	name := ".terraform.lock.hcl"
	locks := map[string]string{}
	info, err := p.Root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return locks, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return nil, errors.New("unsafe or oversized provider lock file")
	}
	src, err := p.Root.ReadFile(name)
	if err != nil {
		return nil, err
	}
	body, d := Parse(name, src)
	if d.HasErrors() {
		return nil, errors.New("invalid provider lock file")
	}
	for _, b := range body.Blocks {
		if b.Type == "provider" && len(b.Labels) == 1 {
			locks[strings.TrimPrefix(b.Labels[0], "registry.terraform.io/")] = str(value(b.Body.Attributes["version"]))
		}
	}
	return locks, nil
}

func address(b *hclsyntax.Block) string {
	switch b.Type {
	case "resource":
		return strings.Join(b.Labels, ".")
	case "variable":
		return "var." + strings.Join(b.Labels, ".")
	}
	return strings.Join(append([]string{b.Type}, b.Labels...), ".")
}

func refs(b *hclsyntax.Body) string {
	set := map[string]bool{}
	hclsyntax.VisitAll(b, func(n hclsyntax.Node) hcl.Diagnostics {
		if a, ok := n.(*hclsyntax.Attribute); ok {
			for _, tr := range a.Expr.Variables() {
				if len(tr) < 2 {
					continue
				}
				name := tr.RootName()
				for i, step := range tr[1:] {
					if i >= 2 {
						break
					}
					if attr, ok := step.(hcl.TraverseAttr); ok {
						name += "." + attr.Name
					}
				}
				set[name] = true
			}
		}
		return nil
	})
	if len(set) == 0 {
		return ""
	}
	return " → " + strings.Join(slices.Sorted(maps.Keys(set)), ", ")
}

func describe(b *hclsyntax.Block) string {
	var s strings.Builder
	s.WriteString(address(b))
	attrs := b.Body.Attributes
	for _, key := range []string{"count", "for_each", "sensitive", "ephemeral"} {
		if attrs[key] != nil {
			s.WriteString(" [" + key + "]")
		}
	}
	switch b.Type {
	case "terraform":
		if v := str(value(attrs["required_version"])); v != "" {
			s.WriteString(" " + v)
		}
		for _, sub := range b.Body.Blocks {
			if sub.Type != "required_providers" {
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(sub.Body.Attributes)) {
				v := value(sub.Body.Attributes[k])
				if v != cty.NilVal && v.Type().IsObjectType() {
					m := v.AsValueMap()
					fmt.Fprintf(&s, "  %s=%s %s", k, str(m["source"]), str(m["version"]))
				}
			}
		}
	case "provider":
		if a := str(value(attrs["alias"])); a != "" {
			s.WriteString("." + a)
		}
	case "module":
		source := str(value(attrs["source"]))
		if !strings.ContainsAny(source, "?@") && !strings.Contains(source, "://") {
			s.WriteString(" " + source)
		}
		s.WriteString(" " + str(value(attrs["version"])))
	case "locals":
		s.WriteString(" " + strings.Join(slices.Sorted(maps.Keys(attrs)), ", "))
	}
	return strings.TrimSpace(s.String()) + refs(b.Body)
}

func Inspect(p *project.Project) (string, []Finding, error) {
	locks, err := Locks(p)
	if err != nil {
		return "", nil, err
	}
	var out strings.Builder
	for _, name := range slices.Sorted(maps.Keys(locks)) {
		fmt.Fprintf(&out, "locked %s %s\n", name, locks[name])
	}
	paths, err := p.Files(true)
	if err != nil {
		return "", nil, err
	}
	var findings []Finding
	total := 0
	seen := map[string]string{}
	for _, path := range paths {
		src, err := p.Read(path)
		if err != nil {
			return "", nil, err
		}
		total += len(src)
		if total > 24<<20 {
			return "", nil, errors.New("configuration exceeds 24 MiB, use -C to narrow the root")
		}
		body, d := Parse(path, src)
		findings = append(findings, analyze(path, src, body, d)...)
		fmt.Fprintln(&out, path)
		if d.HasErrors() {
			out.WriteString("  (parse errors)\n")
			continue
		}
		for _, b := range body.Blocks {
			fmt.Fprintf(&out, "  %d  %s\n", b.TypeRange.Start.Line, describe(b))
			switch b.Type {
			case "resource", "variable", "data", "module", "output":
				id := filepath.Dir(path) + ":" + address(b)
				if other, found := seen[id]; found {
					findings = append(findings, Finding{"TF002", "error", path, b.TypeRange.Start.Line, address(b), "Duplicate declaration in module. Also declared in " + other, "Choose a unique address."})
				}
				seen[id] = path
			}
		}
	}
	if len(paths) == 0 {
		out.WriteString("No native Terraform files in this directory.\n")
	}
	slices.SortFunc(findings, func(a, b Finding) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	return out.String(), findings, nil
}
