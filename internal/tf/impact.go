package tf

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

type addresses struct {
	mode  map[string]string
	moves map[string]string
}

func (a addresses) collect(path string, src []byte) error {
	body, d := Parse(path, src)
	if d.HasErrors() {
		return fmt.Errorf("cannot compare addresses until %s parses", path)
	}
	prefix := filepath.Dir(path) + ":"
	for _, b := range body.Blocks {
		switch b.Type {
		case "resource", "module":
			mode := "single"
			for _, k := range []string{"count", "for_each"} {
				if b.Body.Attributes[k] != nil {
					mode = k
				}
			}
			a.mode[prefix+address(b)] = mode
		case "moved":
			from, to := moveRef(b, "from"), moveRef(b, "to")
			if from != "" && to != "" {
				a.moves[prefix+from] = prefix + to
			}
		}
	}
	return nil
}

func moveRef(b *hclsyntax.Block, key string) string {
	attr := b.Body.Attributes[key]
	if attr == nil {
		return ""
	}
	tr, d := hcl.AbsTraversalForExpr(attr.Expr)
	if d.HasErrors() {
		return ""
	}
	var parts []string
	for _, step := range tr {
		switch v := step.(type) {
		case hcl.TraverseRoot:
			parts = append(parts, v.Name)
		case hcl.TraverseAttr:
			parts = append(parts, v.Name)
		default:
			return "" // a move of one instance does not cover all instances
		}
	}
	return strings.Join(parts, ".")
}

// Impact compares declaration addresses across files within each module. This
// is a conservative static preview. Only a real plan can resolve instance keys.
func Impact(p *project.Project) (string, error) {
	before := addresses{map[string]string{}, map[string]string{}}
	after := addresses{map[string]string{}, map[string]string{}}
	paths, err := p.Files(true)
	if err != nil {
		return "", err
	}
	for _, path := range paths {
		if !strings.HasSuffix(path, ".tf") {
			continue
		}
		src, err := p.Read(path)
		if err != nil {
			return "", err
		}
		old := src
		if c, ok := p.Pending[path]; ok {
			old = c.Before
		}
		if err := before.collect(path, old); err != nil {
			return "", err
		}
		if err := after.collect(path, src); err != nil {
			return "", err
		}
	}
	var out strings.Builder
	for _, addr := range slices.Sorted(maps.Keys(before.mode)) {
		if mode, ok := after.mode[addr]; ok {
			if mode != before.mode[addr] {
				fmt.Fprintf(&out, "! %s changes instance addressing from %s to %s. Review per-instance moves.\n", addr, before.mode[addr], mode)
			}
			continue
		}
		seen := map[string]bool{}
		dest := addr
		for after.moves[dest] != "" && !seen[dest] {
			seen[dest] = true
			dest = after.moves[dest]
		}
		if _, ok := after.mode[dest]; ok && dest != addr {
			fmt.Fprintf(&out, "→ %s moved to %s. Confirm with a plan.\n", addr, dest)
		} else {
			fmt.Fprintf(&out, "! %s disappears without a resolved whole-address move. Check for deletion or replacement.\n", addr)
		}
	}
	for _, addr := range slices.Sorted(maps.Keys(before.moves)) {
		if after.moves[addr] != before.moves[addr] {
			fmt.Fprintf(&out, "! Migration history changed for %s. Check older upgrade paths.\n", addr)
		}
	}
	if out.Len() == 0 {
		return "No removed addresses or addressing-mode changes detected. Review instance keys and replacement risk in a plan.", nil
	}
	return out.String(), nil
}
