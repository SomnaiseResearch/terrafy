package terraform

import (
	"fmt"
	"sort"
	"strings"
)

// Module documentation in the layout terraform-docs writes between its
// markers, so a README that terraform-docs maintains stays compatible.
const (
	DocsBegin = "<!-- BEGIN_TF_DOCS -->"
	DocsEnd   = "<!-- END_TF_DOCS -->"
)

// ModuleDocs renders the reference of a module in Markdown: requirements,
// providers, module calls, resources, inputs and outputs, and the
// dependency diagram when one is given (Mermaid source).
func ModuleDocs(m *Module, diagram string) string {
	var b strings.Builder
	b.WriteString(DocsBegin + "\n")
	b.WriteString("## Requirements\n\n| Name | Version |\n|------|---------|\n")
	if m.RequiredVersion != "" {
		fmt.Fprintf(&b, "| terraform | %s |\n", cell(m.RequiredVersion))
	}
	var providers []string
	for name := range m.RequiredProviders {
		providers = append(providers, name)
	}
	sort.Strings(providers)
	for _, name := range providers {
		req := m.RequiredProviders[name]
		v := req.Version
		if v == "" {
			v = "any"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", name, cell(v))
	}
	if len(providers) > 0 {
		b.WriteString("\n## Providers\n\n| Name | Source |\n|------|--------|\n")
		for _, name := range providers {
			src := m.RequiredProviders[name].Source
			if src == "" {
				src = "hashicorp/" + name
			}
			fmt.Fprintf(&b, "| %s | %s |\n", name, cell(src))
		}
	}
	if len(m.ModuleCalls) > 0 {
		b.WriteString("\n## Modules\n\n| Name | Source | Version |\n|------|--------|---------|\n")
		calls := append([]ModuleCall(nil), m.ModuleCalls...)
		sort.Slice(calls, func(i, j int) bool { return calls[i].Name < calls[j].Name })
		for _, c := range calls {
			v := c.Version
			if v == "" {
				v = "n/a"
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", c.Name, cell(c.Source), cell(v))
		}
	}
	if len(m.Resources)+len(m.DataSources) > 0 {
		b.WriteString("\n## Resources\n\n| Name | Type |\n|------|------|\n")
		var rows []string
		for _, r := range m.Resources {
			rows = append(rows, fmt.Sprintf("| %s.%s | resource |", r.Type, r.Name))
		}
		for _, r := range m.DataSources {
			rows = append(rows, fmt.Sprintf("| %s.%s | data source |", r.Type, r.Name))
		}
		sort.Strings(rows)
		b.WriteString(strings.Join(rows, "\n") + "\n")
	}
	b.WriteString("\n## Inputs\n\n")
	if len(m.Variables) == 0 {
		b.WriteString("No inputs.\n")
	} else {
		b.WriteString("| Name | Description | Type | Default | Required |\n|------|-------------|------|---------|:--------:|\n")
		vars := append([]Variable(nil), m.Variables...)
		// Required inputs first, as terraform-docs sorts them.
		sort.SliceStable(vars, func(i, j int) bool {
			if vars[i].HasDefault != vars[j].HasDefault {
				return !vars[i].HasDefault
			}
			return vars[i].Name < vars[j].Name
		})
		for _, v := range vars {
			typ := v.Type
			if typ == "" {
				typ = "any"
			}
			def := "n/a"
			if v.HasDefault {
				def = "`" + compactCell(v.Default) + "`"
			}
			req := "yes"
			if v.HasDefault {
				req = "no"
			}
			desc := cell(v.Description)
			if v.Sensitive {
				desc = strings.TrimSpace(desc + " (sensitive)")
			}
			fmt.Fprintf(&b, "| %s | %s | `%s` | %s | %s |\n", v.Name, desc, compactCell(typ), def, req)
		}
	}
	b.WriteString("\n## Outputs\n\n")
	if len(m.Outputs) == 0 {
		b.WriteString("No outputs.\n")
	} else {
		b.WriteString("| Name | Description |\n|------|-------------|\n")
		outs := append([]OutputBlock(nil), m.Outputs...)
		sort.Slice(outs, func(i, j int) bool { return outs[i].Name < outs[j].Name })
		for _, o := range outs {
			desc := cell(o.Description)
			if o.Sensitive {
				desc = strings.TrimSpace(desc + " (sensitive)")
			}
			fmt.Fprintf(&b, "| %s | %s |\n", o.Name, desc)
		}
	}
	if diagram != "" {
		b.WriteString("\n## Diagram\n\n```mermaid\n" + strings.TrimRight(diagram, "\n") + "\n```\n")
	}
	b.WriteString(DocsEnd + "\n")
	return b.String()
}

// SpliceDocs puts docs into a README between the markers, replacing what
// was there; without markers it appends them, and without a README it
// starts one with a title.
func SpliceDocs(readme, docs, title string) string {
	if readme == "" {
		return "# " + title + "\n\n" + docs
	}
	start := strings.Index(readme, DocsBegin)
	end := strings.Index(readme, DocsEnd)
	if start >= 0 && end > start {
		end += len(DocsEnd)
		if end < len(readme) && readme[end] == '\n' {
			end++
		}
		return readme[:start] + docs + readme[end:]
	}
	return strings.TrimRight(readme, "\n") + "\n\n" + docs
}

// cell makes text safe for a Markdown table cell.
func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", "\\|")
}

// compactCell is cell for code, kept short.
func compactCell(s string) string {
	s = cell(s)
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return strings.ReplaceAll(s, "`", "'")
}
