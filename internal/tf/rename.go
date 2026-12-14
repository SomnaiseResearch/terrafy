package tf

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// RenameResource rewrites only the declaration and HCL traversal tokens.
// Existing moved blocks form migration history and are kept intact.
func RenameResource(p *project.Project, from, newName string) (string, error) {
	typ, old, ok := strings.Cut(from, ".")
	if !ok || !hclsyntax.ValidIdentifier(typ) || !hclsyntax.ValidIdentifier(old) || !hclsyntax.ValidIdentifier(newName) || old == newName {
		return "", errors.New("expected a root resource type.name and a distinct new name")
	}
	next := typ + "." + newName
	files, err := p.Files(true)
	if err != nil {
		return "", err
	}
	staged := *p
	staged.Pending = maps.Clone(p.Pending)
	declarations, references := 0, 0
	for _, path := range files {
		if filepath.Dir(path) != "." && !(filepath.Dir(path) == "tests" && strings.HasSuffix(path, ".tftest.hcl")) {
			continue
		}
		src, err := p.Read(path)
		if err != nil {
			return "", err
		}
		body, d := Parse(path, src)
		if d.HasErrors() {
			return "", fmt.Errorf("fix syntax in %s first", path)
		}
		ranges := map[int]hcl.Range{}
		addMove := false
		for _, b := range body.Blocks {
			if b.Type == "moved" {
				continue
			}
			if b.Type == "resource" && address(b) == next {
				return "", errors.New("target address is already declared")
			}
			if b.Type == "resource" && address(b) == from {
				declarations++
				r := b.LabelRanges[1]
				ranges[r.Start.Byte] = r
				addMove = true
			}
			hclsyntax.VisitAll(b.Body, func(node hclsyntax.Node) hcl.Diagnostics {
				a, ok := node.(*hclsyntax.Attribute)
				if !ok {
					return nil
				}
				for _, tr := range a.Expr.Variables() {
					if len(tr) < 2 || tr.RootName() != typ {
						continue
					}
					attr, ok := tr[1].(hcl.TraverseAttr)
					if !ok || attr.Name != old {
						continue
					}
					r := attr.SrcRange
					ranges[r.Start.Byte] = r
					references++
				}
				return nil
			})
		}
		if len(ranges) == 0 {
			continue
		}
		result := string(src)
		for _, start := range slices.Backward(slices.Sorted(maps.Keys(ranges))) {
			r := ranges[start]
			part := string(r.SliceBytes(src))
			updated := strconv.Quote(newName)
			if strings.HasPrefix(part, ".") {
				if !strings.HasSuffix(part, old) {
					return "", errors.New("unsupported traversal syntax")
				}
				updated = strings.TrimSuffix(part, old) + newName
			}
			result = result[:start] + updated + result[r.End.Byte:]
		}
		if addMove {
			result = strings.TrimRight(result, "\n") + fmt.Sprintf("\n\nmoved {\n  from = %s\n  to = %s\n}\n", from, next)
		}
		c, err := staged.Propose(path, string(src), result)
		if err != nil {
			return "", err
		}
		if _, d := Parse(path, c.After); d.HasErrors() {
			return "", fmt.Errorf("rename would break %s", path)
		}
		staged.Pending[path] = c
	}
	if declarations != 1 {
		return "", fmt.Errorf("expected one declaration of %s, found %d", from, declarations)
	}
	p.Pending = staged.Pending
	return fmt.Sprintf("Staged %s → %s with %d references and a moved block. Requires Terraform >= 1.1. Verify and review the plan.", from, next, references), nil
}
