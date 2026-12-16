package split

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Analyze works out a split: what moves, what is copied, which values
// cross between the two root modules, what blocks it, and the files to
// write. Nothing is written.
func Analyze(o Options) (*Plan, error) {
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return nil, err
	}
	to, err := filepath.Abs(o.To)
	if err != nil {
		return nil, err
	}
	p := &Plan{Dir: dir, To: to, Files: map[string][]byte{}}
	if entries, err := os.ReadDir(to); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tf") {
				p.Problems = append(p.Problems, fmt.Sprintf("%s already has Terraform files; the new root module needs an empty or new directory", to))
				break
			}
		}
	}
	m, err := parseModule(dir)
	if err != nil {
		return nil, err
	}
	if len(o.Move) == 0 {
		return nil, fmt.Errorf("name what moves: resources or module calls, globs allowed")
	}
	moved := map[string]bool{}
	for _, it := range m.items {
		if (it.kind == "resource" || it.kind == "module") && matches(o.Move, it.addr) {
			moved[it.addr] = true
			p.Moved = append(p.Moved, it.addr)
		}
	}
	for _, pat := range o.Move {
		if !anyMatch(pat, p.Moved) {
			p.Problems = append(p.Problems, fmt.Sprintf("%q matches no resource or module call of %s", pat, filepath.Base(dir)))
		}
	}
	if len(p.Moved) == 0 {
		return p, nil
	}
	sort.Strings(p.Moved)

	// What the moved blocks need comes along: data sources, locals and
	// variables they use, directly or through each other.
	copied := map[string]bool{}
	var need func(it *item)
	need = func(it *item) {
		for _, r := range it.refs {
			dep := m.byKey[r.root]
			if dep == nil || copied[r.root] || moved[r.root] {
				continue
			}
			switch dep.kind {
			case "data", "local", "variable":
				copied[r.root] = true
				need(dep)
			}
		}
	}
	isObject := func(kind string) bool { return kind == "resource" || kind == "module" }
	// Outputs that only read moved objects move along, with what they use.
	movedOutputs := map[string]bool{}
	for _, it := range m.items {
		if it.kind != "output" {
			continue
		}
		readsMoved, readsOther := false, false
		for _, r := range it.refs {
			if dep := m.byKey[r.root]; dep != nil && isObject(dep.kind) {
				if moved[r.root] {
					readsMoved = true
				} else {
					readsOther = true
				}
			}
		}
		if readsMoved && !readsOther {
			movedOutputs[it.addr] = true
			p.MovedOutputs = append(p.MovedOutputs, it.addr)
		}
	}
	for addr := range moved {
		need(m.byKey[addr])
	}
	for addr := range movedOutputs {
		need(m.byKey[addr])
	}
	// The new root gets every provider block, so what they use comes too.
	// A provider configured from an object cannot follow it across states.
	for _, it := range m.items {
		switch it.kind {
		case "provider":
			need(it)
			for _, r := range it.refs {
				if dep := m.byKey[r.root]; dep != nil && isObject(dep.kind) {
					where := "stays, and the new root gets a copy of the provider"
					if moved[r.root] {
						where = "moves"
					}
					p.Problems = append(p.Problems, fmt.Sprintf("a %s provider block reads %s, which %s: providers are configured from variables, not from objects of another state", it.block.Labels[0], r.root, where))
				}
			}
		case "other":
			if it.block == nil {
				continue
			}
			switch it.block.Type {
			case "moved":
				for _, r := range it.refs {
					if moved[r.root] {
						p.Problems = append(p.Problems, fmt.Sprintf("a moved block in %s names %s: apply the pending moves before the split", it.file, r.root))
					}
				}
			case "import":
				for _, r := range it.refs {
					if moved[r.root] {
						p.movedImports = append(p.movedImports, it)
						break
					}
				}
			}
		}
	}
	for addr := range copied {
		p.Copied = append(p.Copied, addr)
	}
	sort.Strings(p.Copied)

	// Values that cross: a remaining block reading a moved object goes
	// through an output of the new root; a moved (or copied) block reading
	// a remaining object through an output of the old root.
	links := map[string]*Link{}
	addLink := func(toNew bool, r ref, by string) {
		key := fmt.Sprintf("%v|%s|%s", toNew, r.root, r.attr)
		l := links[key]
		if l == nil {
			l = &Link{ToNew: toNew, Ref: r.root + suffix(r.attr), Output: outputName(r.root, r.attr)}
			links[key] = l
		}
		if !contains(l.By, by) {
			l.By = append(l.By, by)
		}
	}
	for _, it := range m.items {
		switch {
		case movedOutputs[it.addr]:
			continue
		case moved[it.addr] || copied[it.addr]:
			for _, r := range it.refs {
				dep := m.byKey[r.root]
				if dep == nil || !isObject(dep.kind) || moved[r.root] {
					continue
				}
				if r.inDependsOn {
					p.Notes = append(p.Notes, fmt.Sprintf("%s depended on %s, which stays; the entry is dropped: between two states, the order is the order you apply them in", it.addr, r.root))
					continue
				}
				if r.inTrigger {
					p.Problems = append(p.Problems, fmt.Sprintf("%s is replaced when %s changes (replace_triggered_by), which stays; that only works within one state", it.addr, r.root))
					continue
				}
				if r.attr == "" {
					p.Problems = append(p.Problems, fmt.Sprintf("%s uses all of %s, which stays; only attributes cross between states (move %s too, or use its attributes)", it.addr, r.root, r.root))
					continue
				}
				addLink(false, r, it.addr)
			}
			continue
		}
		if it.kind == "provider" || it.kind == "terraform" || it.kind == "other" && it.block != nil && (it.block.Type == "moved" || it.block.Type == "removed" || it.block.Type == "import") {
			continue
		}
		for _, r := range it.refs {
			if !moved[r.root] {
				continue
			}
			if r.inDependsOn {
				p.Notes = append(p.Notes, fmt.Sprintf("%s depended on %s, which moves; the entry is dropped: between two states, the order is the order you apply them in", labelOf(it), r.root))
				continue
			}
			if r.inTrigger {
				p.Problems = append(p.Problems, fmt.Sprintf("%s is replaced when %s changes (replace_triggered_by), which moves; that only works within one state", labelOf(it), r.root))
				continue
			}
			if r.attr == "" {
				p.Problems = append(p.Problems, fmt.Sprintf("%s uses all of %s, which moves; only attributes cross between states (move %s too, or use its attributes)", labelOf(it), r.root, labelOf(it)))
				continue
			}
			addLink(true, r, labelOf(it))
		}
	}
	for _, l := range links {
		sort.Strings(l.By)
		p.Links = append(p.Links, *l)
	}
	sort.Slice(p.Links, func(i, j int) bool {
		if p.Links[i].ToNew != p.Links[j].ToNew {
			return p.Links[i].ToNew
		}
		return p.Links[i].Ref < p.Links[j].Ref
	})
	toNew, toOld := false, false
	for _, l := range p.Links {
		if l.ToNew {
			toNew = true
		} else {
			toOld = true
		}
	}
	if toNew && toOld {
		var a, b []string
		for _, l := range p.Links {
			if l.ToNew {
				a = append(a, l.Ref)
			} else {
				b = append(b, l.Ref)
			}
		}
		p.Problems = append(p.Problems, fmt.Sprintf("each state would read the other: what stays reads %s, and what moves reads %s. "+
			"Two states that read each other can never be applied one after the other; move more, or less, so the values cross one way",
			strings.Join(a, ", "), strings.Join(b, ", ")))
	}
	sort.Strings(p.MovedOutputs)
	backend, err := readBackend(m)
	if err != nil {
		p.Problems = append(p.Problems, err.Error())
	} else {
		keyField := map[string]string{"s3": "key", "azurerm": "key", "gcs": "prefix"}[backend.kind]
		if keyField != "" {
			oldKey := backend.fields[keyField]
			newKey := backend.newBackend(dir, to).fields[keyField]
			switch {
			case oldKey == "":
				p.Problems = append(p.Problems, fmt.Sprintf("the %s backend's %s is not in the configuration (partial configuration), so Terrafy cannot give the new root its own state: write the old root's %s into its backend block, or split with a local backend", backend.kind, keyField, keyField))
			case newKey == oldKey:
				p.Problems = append(p.Problems, fmt.Sprintf("the new root's state would be %s, the old root's own (both directories are named %s): choose a --to directory with another name", oldKey, filepath.Base(dir)))
			}
		}
	}
	if err := p.loadImports(o, m, moved); err != nil {
		p.Notes = append(p.Notes, err.Error())
	}
	if len(p.Problems) > 0 {
		return p, nil
	}
	if err := p.render(m, moved, copied, movedOutputs, backend); err != nil {
		return nil, err
	}
	return p, nil
}

func anyMatch(pattern string, addrs []string) bool {
	for _, a := range addrs {
		if matches([]string{pattern}, a) {
			return true
		}
	}
	return false
}

func suffix(attr string) string {
	if attr == "" {
		return ""
	}
	return "." + attr
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// labelOf names an item in messages.
func labelOf(it *item) string {
	if it.addr != "" {
		return it.addr
	}
	if it.block != nil {
		return it.block.Type + " block in " + it.file
	}
	return it.file
}
