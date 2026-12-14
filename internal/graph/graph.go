// Package graph renders the resources of a module as a dependency tree:
// what builds on what, grouped by provider. It reads the configuration
// statically, so it works without init, credentials or state.
package graph

import (
	"fmt"
	"image/color"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/SomnaiseResearch/terra/internal/policy"
	"github.com/SomnaiseResearch/terra/internal/ui"
)

// Node is one resource, data source or module call.
type Node struct {
	Address string
	Type    string
	Mode    string // managed, data or module
	Needs   []string
}

// Graph is a module's dependency graph.
type Graph struct {
	Nodes map[string]*Node
}

// Build reads the module in dir.
func Build(dir string) (*Graph, error) {
	in, err := policy.FromConfig(dir)
	if err != nil {
		return nil, err
	}
	g := &Graph{Nodes: map[string]*Node{}}
	for _, r := range in.Resources {
		g.Nodes[r.Address] = &Node{Address: r.Address, Type: r.Type, Mode: r.Mode}
	}
	for _, m := range in.Modules {
		g.Nodes["module."+m.Name] = &Node{Address: "module." + m.Name, Type: m.Source, Mode: "module"}
	}
	for _, r := range in.Resources {
		seen := map[string]bool{}
		for _, refs := range r.Refs {
			for _, ref := range refs {
				if ref == r.Address || seen[ref] || g.Nodes[ref] == nil {
					continue
				}
				seen[ref] = true
				g.Nodes[r.Address].Needs = append(g.Nodes[r.Address].Needs, ref)
			}
		}
		sort.Strings(g.Nodes[r.Address].Needs)
	}
	return g, nil
}

func provider(n *Node) string {
	if n.Mode == "module" {
		return "modules"
	}
	if i := strings.IndexByte(n.Type, '_'); i > 0 {
		return n.Type[:i]
	}
	return n.Type
}

func providerColor(p string) color.Color {
	t := ui.Current()
	switch p {
	case "aws":
		return lipgloss.Color("#FF9900")
	case "azurerm", "azuread", "azapi":
		return lipgloss.Color("#3B9BFF")
	case "google":
		return lipgloss.Color("#4ADE80")
	case "modules":
		return t.Accent
	}
	return t.Primary
}

// Render draws the graph as a tree per provider. Each node hangs below the
// first resource it needs; further needs are listed after it.
func Render(g *Graph, width int) string {
	t := ui.Current()
	if len(g.Nodes) == 0 {
		return t.Faint.Render("  No resources in this module.")
	}
	children := map[string][]string{}
	var roots []string
	for addr, n := range g.Nodes {
		if len(n.Needs) == 0 {
			roots = append(roots, addr)
			continue
		}
		children[n.Needs[0]] = append(children[n.Needs[0]], addr)
	}
	for k := range children {
		sort.Strings(children[k])
	}
	byProvider := map[string][]string{}
	for _, r := range roots {
		p := provider(g.Nodes[r])
		byProvider[p] = append(byProvider[p], r)
	}
	providers := make([]string, 0, len(byProvider))
	for p := range byProvider {
		providers = append(providers, p)
		sort.Strings(byProvider[p])
	}
	sort.Strings(providers)

	managed, data, modules := 0, 0, 0
	for _, n := range g.Nodes {
		switch n.Mode {
		case "data":
			data++
		case "module":
			modules++
		default:
			managed++
		}
	}
	var b strings.Builder
	plural := func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	head := plural(managed, "resource", "resources")
	if data > 0 {
		head += " · " + plural(data, "data source", "data sources")
	}
	if modules > 0 {
		head += " · " + plural(modules, "module", "modules")
	}
	b.WriteString(t.Title.Render("◈ Resource graph") + t.Faint.Render("  "+head) + "\n")

	label := func(addr string) string {
		n := g.Nodes[addr]
		c := providerColor(provider(n))
		var s string
		switch n.Mode {
		case "data":
			s = t.Faint.Render("data.") + t.Fg(c).Render(n.Type) + t.Faint.Render(strings.TrimPrefix(addr, "data."+n.Type))
		case "module":
			s = t.Fg(c).Bold(true).Render(addr) + t.Faint.Render("  "+n.Type)
		default:
			s = t.Fg(c).Render(n.Type) + lipgloss.NewStyle().Bold(true).Render(strings.TrimPrefix(addr, n.Type))
		}
		if len(n.Needs) > 1 {
			s += t.Faint.Render("  + " + strings.Join(n.Needs[1:], ", "))
		}
		return clip(s, width)
	}
	var walk func(addr, prefix string, last bool, depth int)
	walk = func(addr, prefix string, last bool, depth int) {
		branch, next := "├─ ", "│  "
		if last {
			branch, next = "└─ ", "   "
		}
		b.WriteString("  " + t.Fg(t.Subtle).Render(prefix+branch) + label(addr) + "\n")
		if depth > 12 {
			return
		}
		kids := children[addr]
		for i, k := range kids {
			walk(k, prefix+next, i == len(kids)-1, depth+1)
		}
	}
	for _, p := range providers {
		b.WriteString("  " + t.Fg(providerColor(p)).Bold(true).Render(p) + "\n")
		rs := byProvider[p]
		for i, r := range rs {
			walk(r, "", i == len(rs)-1, 0)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// clip shortens styled text to a visible width.
func clip(s string, w int) string {
	if w <= 0 || lipgloss.Width(s) <= w {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(w).Render(s)
}
